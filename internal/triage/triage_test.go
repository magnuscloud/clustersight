package triage

import "testing"

func TestEnv(t *testing.T) {
	cases := []struct {
		ns     string
		labels map[string]string
		ctx    string
		want   string
	}{
		{"payments-prod", nil, "", Prod},
		{"payments", map[string]string{"environment": "production"}, "dev-cluster", Prod},
		{"payments-prod", map[string]string{"env": "dev"}, "", NonProd}, // the label wins
		{"orders-dev", nil, "helios-prod-001", NonProd},                 // the namespace wins over the cluster
		{"orders", nil, "arn:aws:eks:ap-south-1:1:cluster/helios-prod-001", Prod},
		{"orders", nil, "helios-nonprod", NonProd},
		{"orders-preprod", nil, "", NonProd},
		{"application-dev", nil, "", NonProd},
		{"orders", nil, "minikube", Unknown},
		{"orders", nil, "kind-lab", NonProd},
		{"products", nil, "", Unknown}, // "products" is not "prod"
		{"live-chat", nil, "", Prod},
	}
	for _, c := range cases {
		if got := Env(c.ns, c.labels, c.ctx); got != c.want {
			t.Errorf("Env(%q, %v, %q) = %q, want %q", c.ns, c.labels, c.ctx, got, c.want)
		}
	}
}

func TestScoreRanksImpact(t *testing.T) {
	pvcProd := Score(2, Prod, Data, 1, false)     // a Pending claim in production
	svcDev := Score(3, NonProd, Broken, 1, false) // a Service with no pods in dev
	lowProd := Score(1, Prod, Hygiene, 1, false)  // hardening in production
	oldJob := Score(3, Prod, Risk, 1, true)       // a months-old failed Job
	many := Score(3, NonProd, Broken, 40, false)  // the same problem on 40 objects
	if pvcProd <= svcDev {
		t.Errorf("prod Pending claim %d should outrank dev Service %d", pvcProd, svcDev)
	}
	if lowProd >= svcDev || oldJob >= svcDev {
		t.Errorf("low prod %d and stale job %d should rank under a broken dev Service %d", lowProd, oldJob, svcDev)
	}
	if many <= svcDev || many > 100 {
		t.Errorf("a shared problem %d should rank above one object %d, at most 100", many, svcDev)
	}
}
