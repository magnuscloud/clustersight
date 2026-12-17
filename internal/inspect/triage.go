package inspect

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/magnuscloud/k-vista/internal/triage"
)

// FindingGroup is findings that share one root cause (a missing
// StorageClass, an image that cannot be pulled, a missing Secret) or, when
// none is known, a single finding. Fixing the cause fixes the group.
type FindingGroup struct {
	// Key is stable across refreshes, for acknowledging or suppressing.
	Key string `json:"key"`
	// Title is the shared cause in words, or the one object.
	Title    string `json:"title"`
	Severity Status `json:"severity"`
	Impact   int    `json:"impact"`
	Env      string `json:"env,omitempty"`
	Count    int    `json:"count"`
	// Shared says the members share a root cause.
	Shared     bool     `json:"shared,omitempty"`
	Namespaces []string `json:"namespaces,omitempty"`
	// Members are indexes into ClusterHealth.Findings.
	Members []int `json:"members"`
	// System says every member is in a system namespace.
	System bool `json:"system,omitempty"`
	// Stale says every member is an old failure (see Finding.Stale).
	Stale bool `json:"stale,omitempty"`
	// Since is when the oldest member's problem began (Finding.Since), and
	// SinceAtLeast that it may be older still.
	Since        *time.Time `json:"since,omitempty"`
	SinceAtLeast bool       `json:"sinceAtLeast,omitempty"`
}

// cause is a root cause several findings can share.
type cause struct{ key, text string }

// triageNotes are what Health learned about each finding while building
// it, keyed by kind/name.
type triageNotes struct {
	cause map[string]cause
}

func (t *triageNotes) set(kind, name string, c cause) {
	if c.key != "" {
		t.cause[kind+"/"+name] = c
	}
}

func (t *triageNotes) get(kind, name string) cause { return t.cause[kind+"/"+name] }

// clusterMeta is what triage reads besides the health lists: namespace
// labels (for the environment) and StorageClasses (to say one is
// missing). Both are optional; they are read at most once a minute.
type clusterMeta struct {
	at      time.Time
	labels  map[string]map[string]string
	classes map[string]bool // nil: StorageClasses could not be read
	def     bool            // a default StorageClass exists
}

type metaCache struct {
	mu sync.Mutex
	m  *clusterMeta
}

func (in *Inspector) clusterMeta(ctx context.Context) *clusterMeta {
	c := in.meta
	if c == nil {
		c = &metaCache{} // not kept: read every time
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m != nil && in.now().Sub(c.m.at) < time.Minute && in.now().After(c.m.at.Add(-time.Second)) {
		return c.m
	}
	m := &clusterMeta{at: in.now(), labels: map[string]map[string]string{}}
	opts := metav1.ListOptions{ResourceVersion: "0"}
	if l, err := in.cs.CoreV1().Namespaces().List(ctx, opts); err == nil {
		for _, n := range l.Items {
			m.labels[n.Name] = n.Labels
		}
	}
	if l, err := in.cs.StorageV1().StorageClasses().List(ctx, opts); err == nil {
		m.classes = map[string]bool{}
		for _, sc := range l.Items {
			m.classes[sc.Name] = true
			if sc.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" || sc.Annotations["storageclass.beta.kubernetes.io/is-default-class"] == "true" {
				m.def = true
			}
		}
	}
	c.m = m
	return m
}

// claimCause is the shared cause of a Pending claim.
func claimCause(c *corev1.PersistentVolumeClaim, m *clusterMeta) cause {
	sc := ""
	if c.Spec.StorageClassName != nil {
		sc = *c.Spec.StorageClassName
	}
	switch {
	case sc == "" && m.classes != nil && !m.def:
		return cause{"storageclass|", "volume claims have no StorageClass and the cluster has no default"}
	case sc == "":
		return cause{}
	case m.classes != nil && !m.classes[sc]:
		return cause{"storageclass|" + sc, fmt.Sprintf("StorageClass %s does not exist", sc)}
	}
	return cause{"storageclass|" + sc, fmt.Sprintf("StorageClass %s is not provisioning volumes", sc)}
}

var (
	missingRef   = regexp.MustCompile(`(?i)\b(secret|configmap)s? "([^"]+)" not found`)
	insufficient = regexp.MustCompile(`Insufficient ([a-zA-Z0-9./-]+)`)
	pullReasons  = map[string]bool{"ErrImagePull": true, "ImagePullBackOff": true, "InvalidImageName": true, "ErrImageNeverPull": true}
	// jobSeries strips a date or timestamp suffix: backup-20250911 → backup.
	jobSeries = regexp.MustCompile(`^(.+?)-\d{6,}(-\d+)?$`)
)

// podCause is the shared cause of a failing pod, if it has one.
func podCause(p *corev1.Pod, msg string) cause {
	for _, s := range append(append([]corev1.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
		if w := s.State.Waiting; w != nil && pullReasons[w.Reason] {
			img := s.Image
			if img == "" {
				for _, c := range append(append([]corev1.Container{}, p.Spec.InitContainers...), p.Spec.Containers...) {
					if c.Name == s.Name {
						img = c.Image
					}
				}
			}
			if img != "" {
				return cause{"image|" + img, "image " + img + " cannot be pulled"}
			}
		}
	}
	if m := missingRef.FindStringSubmatch(msg); m != nil {
		kind := "Secret"
		if strings.EqualFold(m[1], "configmap") {
			kind = "ConfigMap"
		}
		return cause{"missing|" + p.Namespace + "|" + kind + "|" + m[2], fmt.Sprintf("%s %s is missing in %s", kind, m[2], p.Namespace)}
	}
	if m := insufficient.FindStringSubmatch(msg); m != nil {
		r := strings.TrimRight(m[1], ".,;")
		return cause{"capacity|" + r, "no node has enough free " + r}
	}
	return cause{}
}

// jobCause groups the failed runs of a Job created by a scheduler other
// than a CronJob (names ending in a date or timestamp).
func jobCause(ns, name string) cause {
	if m := jobSeries.FindStringSubmatch(name); m != nil {
		return cause{"jobs|" + ns + "|" + m[1], fmt.Sprintf("runs of Job %s-… in %s failed", m[1], ns)}
	}
	return cause{}
}

func levelOf(s Status) triage.Level {
	switch s {
	case StatusCritical:
		return 3
	case StatusWarning:
		return 2
	}
	return 1
}

func weightOf(f *Finding) triage.Weight {
	switch f.Kind {
	case "Node":
		if f.Reason == "NotReady" {
			return triage.Data
		}
		return triage.Risk
	case "Cluster", "PersistentVolumeClaim":
		return triage.Data
	case "Permissions":
		return triage.Hygiene
	case "Job", "CronJob":
		return triage.Risk
	}
	return triage.Broken
}

// rate fills each finding's namespace, environment and impact, sorts the
// findings by impact and groups them by shared cause.
//
// The cluster's status is the worst finding that is not stale; a problem
// in a system namespace raises it to Warning at most, since the platform's
// own add-ons often carry long-known noise.
func (h *ClusterHealth) rate(notes *triageNotes, m *clusterMeta) {
	for i := range h.Findings {
		f := &h.Findings[i]
		if ns, _, ok := strings.Cut(f.Name, "/"); ok {
			f.Namespace = ns
		}
		f.Env = triage.Env(f.Namespace, m.labels[f.Namespace], h.Context)
		f.System = f.Namespace != "" && triage.System(f.Namespace)
		f.Impact = triage.Score(levelOf(f.Severity), f.Env, weightOf(f), 1, f.Stale)
		if f.Stale {
			continue
		}
		s := f.Severity
		if f.System && s == StatusCritical {
			s = StatusWarning
		}
		h.Status = worse(h.Status, s)
	}
	causes := make([]cause, len(h.Findings))
	for i := range h.Findings {
		causes[i] = notes.get(h.Findings[i].Kind, h.Findings[i].Name)
	}
	order := make([]int, len(h.Findings))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := h.Findings[order[a]], h.Findings[order[b]]
		if x.Impact != y.Impact {
			return x.Impact > y.Impact
		}
		return severityRank(x.Severity) > severityRank(y.Severity)
	})
	sorted := make([]Finding, len(order))
	sortedCauses := make([]cause, len(order))
	for i, o := range order {
		sorted[i], sortedCauses[i] = h.Findings[o], causes[o]
	}
	h.Findings = sorted

	h.Groups = []FindingGroup{}
	at := map[string]int{}
	weights := map[string]triage.Weight{}
	for i := range h.Findings {
		f := &h.Findings[i]
		c := sortedCauses[i]
		key, title := c.key, c.text
		if key == "" {
			key, title = "one|"+f.Kind+"|"+f.Name, strings.TrimSpace(f.Kind+" "+f.Name)
		}
		f.Group = "health|" + key
		gi, ok := at[key]
		if !ok {
			gi = len(h.Groups)
			at[key] = gi
			h.Groups = append(h.Groups, FindingGroup{Key: f.Group, Title: upperFirst(title), Severity: f.Severity, Env: f.Env,
				Shared: c.key != "", System: f.System, Stale: f.Stale})
		}
		g := &h.Groups[gi]
		g.Members = append(g.Members, i)
		g.Count++
		g.Severity = worse(g.Severity, f.Severity)
		if triage.EnvRank(f.Env) > triage.EnvRank(g.Env) {
			g.Env = f.Env
		}
		g.System = g.System && f.System
		g.Stale = g.Stale && f.Stale
		if f.Namespace != "" && !contains(g.Namespaces, f.Namespace) {
			g.Namespaces = append(g.Namespaces, f.Namespace)
		}
		if f.Since != nil && (g.Since == nil || f.Since.Before(*g.Since)) {
			t := *f.Since
			g.Since, g.SinceAtLeast = &t, f.SinceAtLeast
		}
		if w := weightOf(f); w > weights[key] || !ok {
			weights[key] = w
		}
	}
	for i := range h.Groups {
		g := &h.Groups[i]
		sort.Strings(g.Namespaces)
		k := strings.TrimPrefix(g.Key, "health|")
		g.Impact = triage.Score(levelOf(g.Severity), g.Env, weights[k], g.Count, g.Stale)
	}
	sort.SliceStable(h.Groups, func(i, j int) bool {
		if h.Groups[i].Impact != h.Groups[j].Impact {
			return h.Groups[i].Impact > h.Groups[j].Impact
		}
		return severityRank(h.Groups[i].Severity) > severityRank(h.Groups[j].Severity)
	})
	h.EnvRule = triage.EnvRule
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
