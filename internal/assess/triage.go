package assess

import (
	"fmt"
	"sort"

	"github.com/magnuscloud/k-vista/internal/triage"
)

// Group is findings of one check in one namespace (or, for objects
// outside namespaces, across the cluster): one issue to fix the same way.
type Group struct {
	// Key is stable across runs, for acknowledging or suppressing.
	Key      string   `json:"key"`
	Check    string   `json:"check"`
	Area     Area     `json:"area"`
	Title    string   `json:"title"`
	Severity Severity `json:"severity"`
	// Namespace is "" for cluster-scoped objects.
	Namespace string `json:"namespace,omitempty"`
	Env       string `json:"env,omitempty"`
	Impact    int    `json:"impact"`
	Count     int    `json:"count"`
	// Kinds counts the objects by kind ("Service": 12).
	Kinds map[string]int `json:"kinds"`
	// Members are indexes into Report.Findings.
	Members []int `json:"members"`
}

// weightOf says what kind of problem a check finds.
func weightOf(id string) triage.Weight {
	switch id {
	case "NET-01", "NET-02", "NET-03", "NET-04", "NET-06", "NET-08", "NET-09", "NET-10", "NET-11", "NET-12", "NET-17", "CFG-06":
		return triage.Broken
	case "SEC-07", "NET-07", "NET-14", "NET-16", "CFG-01", "CFG-02", "CFG-03", "CFG-04", "CFG-05", "CFG-07":
		return triage.Hygiene
	}
	return triage.Risk
}

func level(s Severity) triage.Level { return triage.Level(s.rank()) }

// rate sets each finding's environment and impact.
func (a *run) rate() {
	nsLabels := map[string]map[string]string{}
	for _, n := range a.s.namespaces {
		nsLabels[n.Name] = n.Labels
	}
	for i := range a.r.Findings {
		f := &a.r.Findings[i]
		ns := f.Resource.Namespace
		if f.Resource.Kind == "Namespace" {
			ns = f.Resource.Name
		}
		if ns != "" {
			f.Env = triage.Env(ns, nsLabels[ns], a.r.Context)
		} else {
			f.Env = triage.Env("", nil, a.r.Context)
		}
		f.Impact = triage.Score(level(f.Severity), f.Env, weightOf(f.Check), 1, false)
	}
}

// group builds the report's groups from its sorted findings, highest
// impact first.
func (r *Report) group() {
	r.Groups = []Group{}
	at := map[string]int{}
	for i, f := range r.Findings {
		ns := f.Resource.Namespace
		if f.Resource.Kind == "Namespace" {
			ns = f.Resource.Name
		}
		k := f.Check + "|" + ns
		gi, ok := at[k]
		if !ok {
			gi = len(r.Groups)
			at[k] = gi
			r.Groups = append(r.Groups, Group{Key: "assess|" + k, Check: f.Check, Area: f.Area, Title: f.Title, Namespace: ns,
				Severity: f.Severity, Env: f.Env, Kinds: map[string]int{}})
		}
		g := &r.Groups[gi]
		g.Members = append(g.Members, i)
		g.Count++
		g.Kinds[f.Resource.Kind]++
		if f.Severity.rank() > g.Severity.rank() {
			g.Severity = f.Severity
		}
		if triage.EnvRank(f.Env) > triage.EnvRank(g.Env) {
			g.Env = f.Env
		}
	}
	for i := range r.Groups {
		g := &r.Groups[i]
		g.Impact = triage.Score(level(g.Severity), g.Env, weightOf(g.Check), g.Count, false)
	}
	sort.SliceStable(r.Groups, func(i, j int) bool {
		a, b := r.Groups[i], r.Groups[j]
		if a.Impact != b.Impact {
			return a.Impact > b.Impact
		}
		if a.Severity != b.Severity {
			return a.Severity.rank() > b.Severity.rank()
		}
		return a.Key < b.Key
	})
}

// Describe says what a group covers in words: "12 Services in payments".
func (g Group) Describe() string {
	what := ""
	if len(g.Kinds) == 1 {
		for k, n := range g.Kinds {
			what = plural(n, k, kindPlural(k))
		}
	} else {
		what = plural(g.Count, "object", "objects")
	}
	if g.Namespace == "" {
		return what
	}
	return fmt.Sprintf("%s in %s", what, g.Namespace)
}

func kindPlural(k string) string {
	switch {
	case len(k) > 1 && k[len(k)-1] == 's':
		return k + "es"
	case len(k) > 1 && k[len(k)-1] == 'y':
		return k[:len(k)-1] + "ies"
	}
	return k + "s"
}
