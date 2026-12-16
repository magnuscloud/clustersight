// Package triage ranks K-Vista's findings by real impact, so the few
// problems that matter most come first.
//
// It decides three things for a finding:
//
//   - Env: whether its namespace looks like production, non-production or
//     can't be told (see Env for the rule).
//   - System: whether it sits in a platform namespace (kube-*, *-system),
//     which the UI hides by default.
//   - Impact: a score from 0 to 100 that combines severity, environment,
//     what kind of problem it is, how many objects share it, and whether
//     it is stale (an old failure nobody depends on any more).
//
// Everything here is pure and deterministic; nothing reads the cluster.
package triage

import (
	"math"
	"strings"
)

// Environments a namespace can be in.
const (
	Prod    = "prod"
	NonProd = "nonprod"
	Unknown = ""
)

// EnvRule says in words how Env decides, for the UI and reports.
const EnvRule = "Production is told from the namespace first: an env, environment or app.kubernetes.io/environment label, " +
	"then words in the namespace name (prod, production, prd, live count as production; dev, test, qa, uat, stage, staging, " +
	"sandbox, preprod, nonprod as non-production). When the namespace says nothing, the cluster's context name is read the same way. " +
	"Anything still unclear counts between the two."

// envLabels are the namespace labels read for the environment, in order.
var envLabels = []string{"environment", "env", "app.kubernetes.io/environment", "stage"}

var (
	prodWords    = map[string]bool{"prod": true, "production": true, "prd": true, "live": true, "prod1": true, "prod2": true}
	nonProdWords = map[string]bool{
		"dev": true, "develop": true, "development": true, "test": true, "testing": true, "tst": true, "qa": true,
		"uat": true, "stage": true, "staging": true, "stg": true, "sandbox": true, "sbx": true, "preprod": true,
		"nonprod": true, "np": true, "demo": true, "perf": true, "int": true, "sit": true, "lab": true, "poc": true,
	}
	// nonProdPhrases contain "prod" but mean the opposite.
	nonProdPhrases = []string{"nonprod", "non-prod", "non_prod", "preprod", "pre-prod", "pre_prod", "notprod"}
)

// classify reads one name or label value.
func classify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return Unknown
	}
	for _, p := range nonProdPhrases {
		if strings.Contains(s, p) {
			return NonProd
		}
	}
	found := Unknown
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '@' }) {
		switch {
		case prodWords[w] || (strings.HasPrefix(w, "prod") && len(w) <= 6):
			return Prod // production anywhere in the name wins
		case nonProdWords[w]:
			found = NonProd
		}
	}
	return found
}

// Env is the environment of a namespace on a cluster: its labels first,
// then its name, then the cluster's context name. Unknown when none says.
func Env(namespace string, nsLabels map[string]string, cluster string) string {
	for _, k := range envLabels {
		if v, ok := nsLabels[k]; ok {
			if e := classify(v); e != Unknown {
				return e
			}
		}
	}
	if e := classify(namespace); e != Unknown {
		return e
	}
	return classify(cluster)
}

// System reports whether a namespace belongs to the platform rather than
// to applications.
func System(ns string) bool {
	return strings.HasPrefix(ns, "kube-") || strings.HasSuffix(ns, "-system") || ns == "tigera-operator" ||
		ns == "calico-system" || ns == "amazon-cloudwatch" || ns == "cert-manager"
}

// Level is a finding's severity on a common scale: 3 for High or
// Critical, 2 for Medium or Warning, 1 for Low or Unknown.
type Level int

// Weight is what kind of problem a finding is.
type Weight int

const (
	// Hygiene is a best practice not followed (requests, tags, hardening).
	Hygiene Weight = -10
	// Risk is an exposure that has not broken anything (privileges, RBAC).
	Risk Weight = 0
	// Broken is something not working now (a Service with no endpoints,
	// a failing workload).
	Broken Weight = 8
	// Data is lost or unreachable data or capacity (lost or pending
	// volume claims, NotReady nodes).
	Data Weight = 12
)

// Score is a finding's (or a group's) impact from 0 to 100.
func Score(level Level, env string, w Weight, count int, stale bool) int {
	base := map[Level]float64{3: 60, 2: 35, 1: 15}[level]
	switch env {
	case Prod:
		base += 25
	case Unknown:
		base += 10
	}
	base += float64(w)
	if count > 1 {
		base += math.Min(10, 3*math.Log2(float64(count)))
	}
	if stale {
		base /= 3
	}
	return int(math.Round(math.Max(0, math.Min(100, base))))
}

// EnvRank orders environments for picking a group's: prod over unknown
// over nonprod.
func EnvRank(e string) int {
	switch e {
	case Prod:
		return 2
	case Unknown:
		return 1
	}
	return 0
}
