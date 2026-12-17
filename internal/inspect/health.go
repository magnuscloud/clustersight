package inspect

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Health builds the cluster-wide health summary.
//
// Every finding says what is wrong in words (exit code, image, scheduling
// reason, memory limit, ...) and carries the object's recent Warning
// events as evidence, so the cause is visible without a second command.
// Anything K-Vista may not read (RBAC) is listed in Unreadable and the rest
// of the assessment still runs.
func (in *Inspector) Health(ctx context.Context) (*ClusterHealth, error) {
	h := &ClusterHealth{
		Context:     in.context,
		Server:      in.server,
		Status:      StatusHealthy,
		GeneratedAt: in.now().UTC(),
		Findings:    []Finding{},
	}
	h.Version = in.serverVersion()

	var denied []error
	// read runs one list; a permission error is noted and skipped, any
	// other error fails the whole assessment.
	read := func(what string, f func() error) error {
		err := f()
		if err != nil && (apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err)) {
			h.Unreadable = append(h.Unreadable, what)
			denied = append(denied, err)
			return nil
		}
		return err
	}

	var (
		nodes    []NodeInfo
		rawPods  []corev1.Pod
		deps     []DeploymentInfo
		warnings []EventInfo
		jobs     []batchv1.Job
		crons    []batchv1.CronJob
		pvcs     []corev1.PersistentVolumeClaim
	)
	steps := []struct {
		what string
		f    func() error
	}{
		{"nodes", func() (err error) { nodes, err = in.Nodes(ctx); return }},
		{"pods", func() (err error) { rawPods, err = in.listPods(ctx, ""); return }},
		{"deployments", func() (err error) { deps, err = in.Deployments(ctx, ""); return }},
		{"events", func() (err error) { warnings, err = in.Events(ctx, EventFilter{WarningOnly: true}); return }},
		{"jobs", func() (err error) { jobs, err = in.listJobs(ctx); return }},
		{"cronjobs", func() (err error) { crons, err = in.listCronJobs(ctx); return }},
		{"persistentvolumeclaims", func() (err error) { pvcs, err = in.listPVCs(ctx); return }},
	}
	for _, s := range steps {
		if err := read(s.what, s.f); err != nil {
			return nil, fmt.Errorf("listing %s: %w", s.what, err)
		}
	}
	if len(denied) == len(steps) {
		return nil, fmt.Errorf("no permission to read the cluster: %w", denied[0])
	}
	if len(h.Unreadable) > 0 {
		h.add(Finding{Severity: StatusUnknown, Kind: "Permissions", Reason: "Forbidden",
			Message: "K-Vista may not read " + strings.Join(h.Unreadable, ", ") + " with these credentials, so they are not assessed; grant get/list/watch on them (for example the built-in view ClusterRole plus nodes) for a full assessment"})
	}
	h.WarningEvents = len(warnings)
	ev := indexEvents(warnings)
	meta := in.clusterMeta(ctx)
	notes := &triageNotes{cause: map[string]cause{}}

	// Nodes.
	nodeReadable := !contains(h.Unreadable, "nodes")
	h.Nodes.Total = len(nodes)
	for _, n := range nodes {
		if n.Ready {
			h.Nodes.Ready++
		} else {
			h.Nodes.NotReady++
			h.addSince(Finding{Severity: StatusCritical, Kind: "Node", Name: n.Name, Reason: "NotReady", Message: "Node is NotReady", Evidence: ev.of("", "Node", n.Name)},
				earlier(n.since[string(corev1.NodeReady)], Since{}), ev.list("", "Node", n.Name))
			notes.set("Node", n.Name, cause{"nodes|NotReady", "nodes are NotReady"})
		}
		if len(n.Conditions) > 0 {
			h.Nodes.Pressure++
			h.addSince(Finding{Severity: StatusWarning, Kind: "Node", Name: n.Name, Reason: n.Conditions[0], Message: "Node reports " + strings.Join(n.Conditions, ", "), Evidence: ev.of("", "Node", n.Name)},
				n.since[n.Conditions[0]], ev.list("", "Node", n.Name))
		}
		if n.Unschedulable {
			h.Nodes.Cordoned++
		}
	}
	if h.Nodes.Total == 0 && nodeReadable {
		h.add(Finding{Severity: StatusCritical, Kind: "Cluster", Reason: "NoNodes", Message: "No nodes registered"})
	}

	// Namespaces are rolled up from pods, deployments, jobs and volumes.
	ns := map[string]*NamespaceHealth{}
	nsFor := func(name string) *NamespaceHealth {
		if n, ok := ns[name]; ok {
			return n
		}
		n := &NamespaceHealth{Name: name, Status: StatusHealthy}
		ns[name] = n
		return n
	}

	// Volumes first, so pods can say which claim they wait for.
	pvcState := map[string]corev1.PersistentVolumeClaimPhase{}
	pvcWhy := map[string]string{}
	pvcCause := map[string]cause{}
	for i := range pvcs {
		c := &pvcs[i]
		key := c.Namespace + "/" + c.Name
		pvcState[key] = c.Status.Phase
		h.Volumes.Total++
		evidence := ev.of(c.Namespace, "PersistentVolumeClaim", c.Name)
		switch c.Status.Phase {
		case corev1.ClaimBound:
			h.Volumes.Bound++
		case corev1.ClaimLost:
			h.Volumes.Lost++
			nsFor(c.Namespace).Status = worse(nsFor(c.Namespace).Status, StatusCritical)
			h.addSince(Finding{Severity: StatusCritical, Kind: "PersistentVolumeClaim", Name: key, Reason: "Lost",
				Message: "the claim lost its PersistentVolume " + c.Spec.VolumeName + "; pods using it cannot start", Evidence: evidence},
				claimSince(c), ev.list(c.Namespace, "PersistentVolumeClaim", c.Name))
		case corev1.ClaimPending:
			h.Volumes.Pending++
			why := "no volume has been provisioned or bound yet"
			if len(evidence) > 0 {
				why = firstMessage(evidence[0])
			}
			if sc := c.Spec.StorageClassName; sc != nil && *sc != "" {
				why += " (storage class " + *sc + ")"
			}
			pvcWhy[key] = why
			pvcCause[key] = claimCause(c, meta)
			age := in.now().Sub(c.CreationTimestamp.Time)
			// WaitForFirstConsumer claims are Pending until a pod uses
			// them: only flag claims with warnings or that wait long.
			if len(evidence) > 0 || age > 5*time.Minute {
				sev := StatusWarning
				if len(evidence) > 0 {
					sev = StatusCritical
				}
				nsFor(c.Namespace).Status = worse(nsFor(c.Namespace).Status, sev)
				h.addSince(Finding{Severity: sev, Kind: "PersistentVolumeClaim", Name: key, Reason: firstReason(evidence, "Pending"),
					Message: "claim is Pending: " + why, Evidence: evidence}, claimSince(c), ev.list(c.Namespace, "PersistentVolumeClaim", c.Name))
				notes.set("PersistentVolumeClaim", key, pvcCause[key])
			}
		}
	}

	// Jobs and CronJobs. Failed Job pods roll up into one Job finding.
	jobOf := map[string]*JobInfo{} // namespace/name
	latestOfCron := map[string]*JobInfo{}
	h.Jobs.Total = len(jobs)
	jobInfos := make([]JobInfo, 0, len(jobs))
	for i := range jobs {
		jobInfos = append(jobInfos, jobInfo(&jobs[i]))
	}
	for i := range jobInfos {
		j := &jobInfos[i]
		jobOf[j.Namespace+"/"+j.Name] = j
		switch {
		case j.Complete:
			h.Jobs.Succeeded++
		case j.Status == StatusCritical:
			h.Jobs.Failed++
		case j.Active > 0:
			h.Jobs.Active++
		}
		if j.CronJob != "" {
			k := j.Namespace + "/" + j.CronJob
			if l := latestOfCron[k]; l == nil || j.CreatedAt.After(l.CreatedAt) {
				latestOfCron[k] = j
			}
		}
	}
	// The exit code and reason of a failed Job's pods, for its message.
	podFailure := map[string]string{}
	failedPods := map[string][]corev1.Pod{}
	for i := range rawPods {
		p := &rawPods[i]
		if p.Status.Phase != corev1.PodFailed {
			continue
		}
		if owner := ownerOf(p, "Job"); owner != "" {
			failedPods[p.Namespace+"/"+owner] = append(failedPods[p.Namespace+"/"+owner], *p)
			if m := podInfo(p).Message; m != "" {
				podFailure[p.Namespace+"/"+owner] = m
			}
		}
	}
	jobsOfCron := map[string][]*batchv1.Job{}
	for i := range jobs {
		if c := jobInfos[i].CronJob; c != "" {
			jobsOfCron[jobs[i].Namespace+"/"+c] = append(jobsOfCron[jobs[i].Namespace+"/"+c], &jobs[i])
		}
	}
	cronOf := map[string]*batchv1.CronJob{}
	for i := range crons {
		cronOf[crons[i].Namespace+"/"+crons[i].Name] = &crons[i]
	}
	now := in.now()
	for i := range jobInfos {
		j := &jobInfos[i]
		if j.Status != StatusCritical && !(j.Failed > 0 && j.Active > 0) {
			continue
		}
		key := j.Namespace + "/" + j.Name
		if j.CronJob != "" && latestOfCron[j.Namespace+"/"+j.CronJob] != j {
			continue // an older run of a CronJob; only the latest counts
		}
		failedAt := jobFailedAt(&jobs[i])
		cj := cronOf[j.Namespace+"/"+j.CronJob]
		if cj != nil && cj.Status.LastSuccessfulTime != nil && cj.Status.LastSuccessfulTime.After(failedAt) {
			continue // a later run succeeded and its Job was cleaned up
		}
		sev, msg := StatusCritical, "Job failed"
		if j.Status != StatusCritical {
			sev, msg = StatusWarning, "Job is retrying"
		}
		if j.Reason != "" {
			msg += ": " + j.Reason
		}
		msg += fmt.Sprintf(" (%d failed pod", j.Failed)
		if j.Failed != 1 {
			msg += "s"
		}
		msg += ")"
		if f := podFailure[key]; f != "" {
			msg += "; last failure: " + f
		}
		// Old failures decay: a day old is a warning, a week old is stale
		// history that nothing waits on.
		stale := false
		if j.Status == StatusCritical && !failedAt.IsZero() {
			age := now.Sub(failedAt)
			msg += "; failed " + since(age) + " ago"
			switch {
			case age > staleAfter:
				sev, stale = StatusWarning, true
			case age > 24*time.Hour:
				sev = StatusWarning
			}
		}
		kind, name := "Job", key
		age := JobSince(&jobs[i], failedPods[key])
		if j.CronJob != "" {
			if a := CronSince(cj, jobsOfCron[j.Namespace+"/"+j.CronJob]); !a.IsZero() {
				age = a
			}
			kind, name = "CronJob", j.Namespace+"/"+j.CronJob
			msg = "latest run " + j.Name + ": " + msg
			if cj != nil {
				state, suspended := cronState(cj, now)
				msg += ". Now: " + state
				if suspended {
					stale = true
					if sev == StatusCritical {
						sev = StatusWarning
					}
				}
			}
		} else {
			notes.set(kind, name, jobCause(j.Namespace, j.Name))
		}
		nsFor(j.Namespace).Status = worse(nsFor(j.Namespace).Status, sev)
		h.addSince(Finding{Severity: sev, Kind: kind, Name: name, Reason: firstNonEmpty(j.Reason, "BackoffLimitExceeded"), Message: msg,
			Evidence: ev.of(j.Namespace, "Job", j.Name), Stale: stale}, age, ev.list(j.Namespace, "Job", j.Name))
	}
	h.Jobs.CronJobs = len(crons)
	for i := range crons {
		c := &crons[i]
		if c.Spec.Suspend != nil && *c.Spec.Suspend {
			h.Jobs.SuspendedCronJobs++
		}
		if evs := ev.of(c.Namespace, "CronJob", c.Name); len(evs) > 0 {
			h.addSince(Finding{Severity: StatusWarning, Kind: "CronJob", Name: c.Namespace + "/" + c.Name, Reason: firstReason(evs, "Warning"),
				Message: "the CronJob controller reports a problem: " + firstMessage(evs[0]), Evidence: evs}, Since{}, ev.list(c.Namespace, "CronJob", c.Name))
		}
	}

	// Pods. A failing pod of an unavailable or degraded Deployment is
	// reported once, inside the Deployment's finding, not twice.
	depUnhealthy := map[string]bool{}
	for _, d := range deps {
		depUnhealthy[d.Namespace+"/"+d.Name] = d.Status == StatusCritical || d.Status == StatusWarning
	}
	type failingPod struct {
		f     Finding
		why   cause
		more  int
		since Since // the oldest failing pod's
	}
	failing := map[string]*failingPod{} // namespace/deployment
	h.Pods.Total = len(rawPods)
	for i := range rawPods {
		raw := &rawPods[i]
		p := podInfo(raw)
		n := nsFor(p.Namespace)
		n.Pods++
		h.Pods.Restarts += p.Restarts
		switch corev1.PodPhase(p.Phase) {
		case corev1.PodRunning:
			h.Pods.Running++
		case corev1.PodPending:
			h.Pods.Pending++
		case corev1.PodSucceeded:
			h.Pods.Succeeded++
		case corev1.PodFailed:
			h.Pods.Failed++
		}
		if p.Status != StatusCritical && p.Status != StatusWarning {
			continue
		}
		// A failed pod of a Job is covered by the Job's finding.
		if owner := ownerOf(raw, "Job"); owner != "" && p.Phase == string(corev1.PodFailed) {
			if _, ok := jobOf[p.Namespace+"/"+owner]; ok {
				continue
			}
		}
		h.Pods.Unhealthy++
		n.UnhealthyPods++
		n.Status = worse(n.Status, p.Status)
		evidence := ev.of(p.Namespace, "Pod", p.Name)
		reason := firstNonEmpty(p.Reason, p.Phase)
		msg := p.Message
		var why cause
		// Name the claim an unschedulable pod waits for, and why.
		for _, v := range raw.Spec.Volumes {
			if v.PersistentVolumeClaim == nil {
				continue
			}
			key := p.Namespace + "/" + v.PersistentVolumeClaim.ClaimName
			if st, ok := pvcState[key]; ok && st != corev1.ClaimBound {
				msg = "waiting for PersistentVolumeClaim " + v.PersistentVolumeClaim.ClaimName + ", which is " + string(st)
				if w := pvcWhy[key]; w != "" {
					msg += ": " + w
				}
				why = pvcCause[key]
			}
		}
		// A readiness failure is clearer with the probe's own words.
		if p.Reason == "NotReady" {
			if probe := ev.matching(p.Namespace, "Pod", p.Name, "Unhealthy", "Readiness probe failed"); probe != "" {
				msg = "readiness probe failing: " + probe
			}
		}
		if msg == "" && len(evidence) > 0 {
			msg = firstMessage(evidence[0])
		}
		text := reason
		if msg != "" {
			text += ": " + msg
		} else if p.Restarts > 0 {
			text += fmt.Sprintf(" (%d restarts)", p.Restarts)
		}
		f := Finding{Severity: p.Status, Kind: "Pod", Name: p.Namespace + "/" + p.Name, Reason: reason, Message: text, Evidence: evidence}
		age := PodSince(raw)
		if age.IsZero() {
			age = eventSince(ev.list(p.Namespace, "Pod", p.Name))
		}
		age.set(&f)
		if why.key == "" {
			why = podCause(raw, text+" "+strings.Join(evidence, " "))
		}
		if dep := deploymentOf(raw); dep != "" && depUnhealthy[p.Namespace+"/"+dep] {
			k := p.Namespace + "/" + dep
			if c := failing[k]; c == nil {
				failing[k] = &failingPod{f: f, why: why, since: age}
			} else {
				c.more++
				c.since = earlier(c.since, age)
			}
			continue
		}
		h.add(f)
		notes.set("Pod", f.Name, why)
	}

	// Deployments.
	h.Deployments.Total = len(deps)
	for _, d := range deps {
		n := nsFor(d.Namespace)
		n.Deployments++
		evidence := ev.of(d.Namespace, "Deployment", d.Name)
		msg := fmt.Sprintf("%d/%d replicas available", d.Available, d.Desired)
		reason := ""
		age := d.since
		c := failing[d.Namespace+"/"+d.Name]
		if age.IsZero() && c != nil {
			age = c.since
			if !age.IsZero() {
				age.From = "its oldest failing pod: " + age.From
			}
		}
		if c != nil {
			notes.set("Deployment", d.Namespace+"/"+d.Name, c.why)
			_, pod, _ := strings.Cut(c.f.Name, "/")
			msg += "; pod " + pod + " " + c.f.Message
			if c.more > 0 {
				msg += fmt.Sprintf(" (and %d more failing pods)", c.more)
			}
			reason = c.f.Reason
			evidence = append(c.f.Evidence, evidence...)
		} else if d.Message != "" && !strings.Contains(d.Message, "minimum availability") {
			msg += ": " + d.Message
		}
		switch d.Status {
		case StatusHealthy:
			h.Deployments.Available++
		case StatusWarning:
			h.Deployments.Degraded++
			n.Status = worse(n.Status, StatusWarning)
			h.addSince(Finding{Severity: StatusWarning, Kind: "Deployment", Name: d.Namespace + "/" + d.Name, Reason: firstNonEmpty(reason, "Degraded"), Message: msg, Evidence: evidence},
				age, ev.list(d.Namespace, "Deployment", d.Name))
		case StatusCritical:
			h.Deployments.Unavailable++
			n.UnavailableDeploys++
			n.Status = worse(n.Status, StatusCritical)
			h.addSince(Finding{Severity: StatusCritical, Kind: "Deployment", Name: d.Namespace + "/" + d.Name, Reason: firstNonEmpty(reason, "Unavailable"), Message: msg, Evidence: evidence},
				age, ev.list(d.Namespace, "Deployment", d.Name))
		}
	}

	h.Namespaces = make([]NamespaceHealth, 0, len(ns))
	for _, n := range ns {
		h.Namespaces = append(h.Namespaces, *n)
	}
	sort.Slice(h.Namespaces, func(i, j int) bool { return h.Namespaces[i].Name < h.Namespaces[j].Name })
	h.rate(notes, meta)
	return h, nil
}

// addSince adds a finding with its age: s when the object records one,
// else the oldest of its events (a lower bound).
func (h *ClusterHealth) addSince(f Finding, s Since, evs []EventInfo) {
	if s.IsZero() {
		s = eventSince(evs)
	}
	s.set(&f)
	h.add(f)
}

// staleAfter is when a failure becomes history: a Job that failed longer
// ago than this and was never retried is not something anyone waits on.
const staleAfter = 7 * 24 * time.Hour

// jobFailedAt is when a Job failed: its Failed condition's transition
// time, else when it started or was created.
func jobFailedAt(j *batchv1.Job) time.Time {
	for _, c := range j.Status.Conditions {
		if c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue && !c.LastTransitionTime.IsZero() {
			return c.LastTransitionTime.Time
		}
	}
	if j.Status.StartTime != nil {
		return j.Status.StartTime.Time
	}
	return j.CreationTimestamp.Time
}

// cronState is a CronJob's current state in words, and whether it is
// suspended (so it will not run again until someone resumes it).
func cronState(c *batchv1.CronJob, now time.Time) (string, bool) {
	var parts []string
	suspended := c.Spec.Suspend != nil && *c.Spec.Suspend
	if suspended {
		parts = append(parts, "suspended")
	} else if c.Spec.Schedule != "" {
		parts = append(parts, "runs on schedule "+c.Spec.Schedule)
	}
	if n := len(c.Status.Active); n > 0 {
		parts = append(parts, fmt.Sprintf("%d run%s active", n, map[bool]string{true: "", false: "s"}[n == 1]))
	}
	if t := c.Status.LastScheduleTime; t != nil {
		parts = append(parts, "last scheduled "+since(now.Sub(t.Time))+" ago")
	}
	if t := c.Status.LastSuccessfulTime; t != nil {
		parts = append(parts, "last success "+since(now.Sub(t.Time))+" ago")
	} else {
		parts = append(parts, "no successful run on record")
	}
	return strings.Join(parts, ", "), suspended
}

// since is a rough duration: "40m", "5h", "3 days", "2 months".
func since(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(int(d.Minutes()), 1))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	case d < 730*24*time.Hour:
		return fmt.Sprintf("%d months", int(d.Hours()/24/30))
	}
	return fmt.Sprintf("%d years", int(d.Hours()/24/365))
}

func jobInfo(j *batchv1.Job) JobInfo {
	ji := JobInfo{Namespace: j.Namespace, Name: j.Name, Status: StatusHealthy, Active: j.Status.Active,
		Succeeded: j.Status.Succeeded, Failed: j.Status.Failed, CreatedAt: j.CreationTimestamp.Time,
		Suspended: j.Spec.Suspend != nil && *j.Spec.Suspend}
	for _, o := range j.OwnerReferences {
		if o.Kind == "CronJob" {
			ji.CronJob = o.Name
		}
	}
	for _, c := range j.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			ji.Complete = true
		case batchv1.JobFailed:
			ji.Status, ji.Reason, ji.Message = StatusCritical, c.Reason, c.Message
		}
	}
	if !ji.Complete && ji.Status != StatusCritical && ji.Failed > 0 {
		ji.Status = StatusWarning
	}
	return ji
}

// deploymentOf is the Deployment behind a pod's ReplicaSet
// (<deployment>-<pod-template-hash>), or "".
func deploymentOf(p *corev1.Pod) string {
	rs := ownerOf(p, "ReplicaSet")
	if i := strings.LastIndex(rs, "-"); i > 0 {
		return rs[:i]
	}
	return ""
}

func ownerOf(p *corev1.Pod, kind string) string {
	for _, o := range p.OwnerReferences {
		if o.Kind == kind {
			return o.Name
		}
	}
	return ""
}

// eventIndex groups Warning events by the object they are about.
type eventIndex map[string][]EventInfo // namespace/Kind/name, newest first

func indexEvents(evs []EventInfo) eventIndex {
	ix := eventIndex{}
	for _, e := range evs { // Events() returns them newest first
		k := e.Namespace + "/" + e.Object
		ix[k] = append(ix[k], e)
	}
	return ix
}

// list returns an object's Warning events, newest first.
func (ix eventIndex) list(namespace, kind, name string) []EventInfo {
	return ix[namespace+"/"+kind+"/"+name]
}

// of returns up to three distinct recent warnings for an object.
func (ix eventIndex) of(namespace, kind, name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range ix[namespace+"/"+kind+"/"+name] {
		if seen[e.Reason] {
			continue
		}
		seen[e.Reason] = true
		line := e.Reason
		if e.Count > 1 {
			line += fmt.Sprintf(" (×%d)", e.Count)
		}
		if e.Message != "" {
			line += ": " + e.Message
		}
		out = append(out, line)
		if len(out) == 3 {
			break
		}
	}
	return out
}

// matching returns the newest message of a reason that contains text.
func (ix eventIndex) matching(namespace, kind, name, reason, text string) string {
	for _, e := range ix[namespace+"/"+kind+"/"+name] {
		if e.Reason == reason && strings.Contains(e.Message, text) {
			return strings.TrimSpace(strings.TrimPrefix(e.Message, text+":"))
		}
	}
	return ""
}

// firstMessage strips the "Reason (×n): " prefix of an evidence line.
func firstMessage(line string) string {
	if _, m, ok := strings.Cut(line, ": "); ok {
		return m
	}
	return line
}

func firstReason(evidence []string, fallback string) string {
	if len(evidence) == 0 {
		return fallback
	}
	r, _, _ := strings.Cut(evidence[0], ":")
	r, _, _ = strings.Cut(r, " (×")
	return r
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
