package inspect

import (
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
)

// Issue age. Every "since" here comes from a timestamp the API server keeps
// on the object itself (a condition's lastTransitionTime, a container's
// start or finish, the object's creation) or, failing that, from an event's
// first time. Nothing is remembered between runs: K-Vista keeps no history
// of its own, so the age is the same on any machine that asks.

// Since is when a problem began and which timestamp says so.
type Since struct {
	At time.Time
	// From names the timestamp in words: "Ready condition went False".
	From string
	// AtLeast says the time only bounds the problem from below: it comes
	// from events (which the API server keeps for about an hour by default)
	// or from the oldest object still kept, so the problem may be older.
	AtLeast bool
}

// IsZero says no timestamp was found.
func (s Since) IsZero() bool { return s.At.IsZero() }

// set fills a finding's age.
func (s Since) set(f *Finding) {
	if s.IsZero() {
		return
	}
	t := s.At.UTC()
	f.Since, f.SinceFrom, f.SinceAtLeast = &t, s.From, s.AtLeast
}

// earlier returns the earlier of two known times (a zero one loses).
func earlier(a, b Since) Since {
	switch {
	case a.IsZero():
		return b
	case b.IsZero():
		return a
	case b.At.Before(a.At):
		return b
	}
	return a
}

func podCondition(p *corev1.Pod, t corev1.PodConditionType) *corev1.PodCondition {
	for i := range p.Status.Conditions {
		if p.Status.Conditions[i].Type == t {
			return &p.Status.Conditions[i]
		}
	}
	return nil
}

// PodSince is when a pod's problem began.
//
//   - Not schedulable: the PodScheduled condition's transition to False.
//   - Failed: when its last container finished.
//   - Not ready (crash loops, failing probes, image pulls): the Ready
//     condition's transition to False. A container that crashes before it
//     ever turns ready keeps Ready False since the pod started.
//   - Ready but restarting: restart counts run from the pod's start, so the
//     pod's start time, as a lower bound.
func PodSince(p *corev1.Pod) Since {
	if c := podCondition(p, corev1.PodScheduled); c != nil && c.Status == corev1.ConditionFalse && !c.LastTransitionTime.IsZero() {
		return Since{At: c.LastTransitionTime.Time, From: "could not be scheduled since then (PodScheduled condition)"}
	}
	if p.Status.Phase == corev1.PodFailed {
		var last time.Time
		for _, cs := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
			if t := cs.State.Terminated; t != nil && t.FinishedAt.After(last) {
				last = t.FinishedAt.Time
			}
		}
		if !last.IsZero() {
			return Since{At: last, From: "the pod failed then (its container finished)"}
		}
		if p.Status.StartTime != nil {
			return Since{At: p.Status.StartTime.Time, From: "the failed pod started then", AtLeast: true}
		}
	}
	if c := podCondition(p, corev1.PodReady); c != nil && c.Status != corev1.ConditionTrue && !c.LastTransitionTime.IsZero() {
		return Since{At: c.LastTransitionTime.Time, From: "not ready since then (Ready condition)"}
	}
	if p.Status.StartTime != nil {
		return Since{At: p.Status.StartTime.Time, From: "restarts are counted from the pod's start", AtLeast: true}
	}
	if !p.CreationTimestamp.IsZero() {
		return Since{At: p.CreationTimestamp.Time, From: "the pod was created then", AtLeast: true}
	}
	return Since{}
}

// DeploymentSince is when a Deployment's problem began: its Available
// condition's transition to False, or a stuck rollout's Progressing
// condition. A Deployment that is only short of replicas has neither, and
// takes its failing pods' age instead (see Health).
func DeploymentSince(d *appsv1.Deployment) Since {
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentAvailable && c.Status == corev1.ConditionFalse && !c.LastTransitionTime.IsZero() {
			return Since{At: c.LastTransitionTime.Time, From: "unavailable since then (Available condition)"}
		}
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse && !c.LastTransitionTime.IsZero() {
			return Since{At: c.LastTransitionTime.Time, From: "the rollout stopped progressing then (Progressing condition)"}
		}
	}
	return Since{}
}

// NodeSince is when a node condition last changed: Ready for a NotReady
// node, or the pressure condition.
func NodeSince(n *corev1.Node, t corev1.NodeConditionType) Since {
	for _, c := range n.Status.Conditions {
		if c.Type == t && !c.LastTransitionTime.IsZero() {
			from := string(t) + " since then (condition changed)"
			if t == corev1.NodeReady {
				from = "NotReady since then (Ready condition)"
			}
			return Since{At: c.LastTransitionTime.Time, From: from}
		}
	}
	return Since{}
}

// claimSince is when a claim's problem began. A Pending claim has waited
// since it was created; a Lost claim records no time, so its oldest event,
// if any, bounds it.
func claimSince(c *corev1.PersistentVolumeClaim) Since {
	if c.Status.Phase == corev1.ClaimPending && !c.CreationTimestamp.IsZero() {
		return Since{At: c.CreationTimestamp.Time, From: "pending since the claim was created"}
	}
	return Since{}
}

// JobSince is when a Job's problem began: its Failed condition, or, while
// it is still retrying, the first failed pod's finish (else its start).
func JobSince(j *batchv1.Job, failedPods []corev1.Pod) Since {
	for _, c := range j.Status.Conditions {
		if c.Type == batchv1.JobFailed && c.Status == corev1.ConditionTrue && !c.LastTransitionTime.IsZero() {
			return Since{At: c.LastTransitionTime.Time, From: "the Job failed then (Failed condition)"}
		}
	}
	var first time.Time
	for i := range failedPods {
		for _, cs := range failedPods[i].Status.ContainerStatuses {
			if t := cs.State.Terminated; t != nil && !t.FinishedAt.IsZero() && (first.IsZero() || t.FinishedAt.Time.Before(first)) {
				first = t.FinishedAt.Time
			}
		}
	}
	if !first.IsZero() {
		return Since{At: first, From: "its first failed pod finished then"}
	}
	if j.Status.StartTime != nil {
		return Since{At: j.Status.StartTime.Time, From: "retrying since the Job started", AtLeast: true}
	}
	return Since{}
}

// CronSince is when a CronJob started failing: the first failed run after
// its last success. Runs older than the job history limit are deleted, so
// with no success on record the oldest kept failure is only a lower bound.
func CronSince(c *batchv1.CronJob, jobs []*batchv1.Job) Since {
	var lastOK time.Time
	if c != nil && c.Status.LastSuccessfulTime != nil {
		lastOK = c.Status.LastSuccessfulTime.Time
	}
	var first time.Time
	for _, j := range jobs {
		failed := false
		for _, cd := range j.Status.Conditions {
			if cd.Type == batchv1.JobFailed && cd.Status == corev1.ConditionTrue {
				failed = true
			}
		}
		if !failed {
			continue
		}
		at := jobFailedAt(j)
		if at.After(lastOK) && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	if first.IsZero() {
		return Since{}
	}
	if lastOK.IsZero() {
		return Since{At: first, From: "the oldest failed run still kept failed then; no success on record", AtLeast: true}
	}
	return Since{At: first, From: "the first run after the last success failed then"}
}

// eventSince is the oldest first time of an object's events, a lower bound
// since the API server drops events after about an hour by default.
func eventSince(evs []EventInfo) Since {
	var first time.Time
	for _, e := range evs {
		if t := e.FirstSeen; !t.IsZero() && (first.IsZero() || t.Before(first)) {
			first = t
		}
	}
	if first.IsZero() {
		return Since{}
	}
	return Since{At: first, From: "its oldest event still kept was first seen then", AtLeast: true}
}
