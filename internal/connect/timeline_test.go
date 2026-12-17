package connect

import "testing"

func TestInstanceID(t *testing.T) {
	cases := map[string]string{
		"aws:///eu-west-1a/i-0abc123": "i-0abc123",
		"aws:///eu-west-1a/fargate-x": "",
		"azure:///subscriptions/x":    "",
		"":                            "",
	}
	for in, want := range cases {
		if got := instanceID(in); got != want {
			t.Errorf("instanceID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShortResource(t *testing.T) {
	if got := shortResource("/subscriptions/s/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/aks/agentPools/np1"); got != "agentPools/np1" {
		t.Fatalf("got %q", got)
	}
}
