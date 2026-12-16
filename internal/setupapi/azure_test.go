package setupapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/magnuscloud/k-vista/internal/azsignin"
)

// fakeEntra answers the device code, token and Resource Manager calls the
// Azure sign-in makes: one subscription with one public AKS cluster.
func fakeEntra(t *testing.T) *azsignin.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/organizations/oauth2/v2.0/devicecode", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{"user_code": "ZZZZ-1111", "device_code": "dev", "verification_uri": "https://microsoft.com/devicelogin", "expires_in": 900, "interval": 1})
	})
	mux.HandleFunc("/organizations/oauth2/v2.0/token", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{"access_token": "secret-arm-token", "refresh_token": "secret-refresh", "expires_in": 3600})
	})
	mux.HandleFunc("/subscriptions", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{"value": []map[string]string{{"subscriptionId": "sub-1", "displayName": "Dev", "state": "Enabled"}}})
	})
	mux.HandleFunc("/subscriptions/sub-1/providers/Microsoft.ContainerService/managedClusters", func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{"value": []any{map[string]any{
			"id":   "/subscriptions/sub-1/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/aks-dev",
			"name": "aks-dev", "location": "eastus",
			"properties": map[string]any{"fqdn": "aks-dev.hcp.eastus.azmk8s.io", "aadProfile": map[string]any{"managed": true}},
		}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &azsignin.Client{HTTP: srv.Client(), Authority: srv.URL, ARM: srv.URL, ClientID: azsignin.DefaultClientID,
		Now: time.Now, Sleep: func(context.Context, time.Duration) error { return nil }}
}

func writeTestJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestAzureSignInListsClustersAndSignsOut(t *testing.T) {
	s := newService(t)
	s.Azure = fakeEntra(t)
	h := s.Handler()

	rec := request(h, http.MethodGet, Prefix+"azure/status", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"signedOut"`) {
		t.Fatalf("status before sign-in = %d %s", rec.Code, rec.Body.String())
	}

	rec = request(h, http.MethodPost, Prefix+"azure/login", `{"tenant":""}`, jsonHdr)
	if rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ZZZZ-1111") || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("login reply must show the code and no token: %s", rec.Body.String())
	}

	// The sign-in finishes in the background.
	deadline := time.Now().Add(5 * time.Second)
	var body string
	for time.Now().Before(deadline) {
		body = request(h, http.MethodGet, Prefix+"azure/status", "", nil).Body.String()
		if strings.Contains(body, `"state":"signedIn"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(body, `"state":"signedIn"`) {
		t.Fatalf("sign-in did not finish: %s", body)
	}
	if !strings.Contains(body, "aks-dev") || !strings.Contains(body, `"entraAuth":true`) {
		t.Fatalf("status lacks the AKS cluster: %s", body)
	}
	if strings.Contains(body, "secret") {
		t.Fatalf("status leaked a token: %s", body)
	}
	if got := s.Conn.AzureClusters(); len(got) != 1 || got[0].Context() != "azure:sub-1/rg/aks-dev" {
		t.Fatalf("connection manager clusters = %+v", got)
	}

	rec = request(h, http.MethodPost, Prefix+"azure/logout", "", jsonHdr)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"signedOut"`) {
		t.Fatalf("logout = %d %s", rec.Code, rec.Body.String())
	}
	if got := s.Conn.AzureClusters(); got != nil {
		t.Fatalf("clusters after sign-out = %+v, want none", got)
	}
}

func TestAzureRefreshWithoutSignInIsRefused(t *testing.T) {
	s := newService(t)
	s.Azure = fakeEntra(t)
	rec := request(s.Handler(), http.MethodPost, Prefix+"azure/refresh", "", jsonHdr)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "azure_not_signed_in") {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body.String())
	}
}
