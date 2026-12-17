package azsignin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAzure serves Entra ID and Resource Manager for one test.
type fakeAzure struct {
	mu        sync.Mutex
	pending   int  // device-code polls that answer authorization_pending first
	declined  bool // the user declines instead
	refreshOK bool // refresh grants work; otherwise invalid_grant
	tokenHits map[string]int
	srv       *httptest.Server
	seenAuth  []string
	// activityFilter is the last Activity Log $filter asked for.
	activityFilter string
}

func newFakeAzure(t *testing.T, f *fakeAzure) *Client {
	t.Helper()
	f.tokenHits = map[string]int{}
	f.refreshOK = true
	mux := http.NewServeMux()
	mux.HandleFunc("/tenant1/oauth2/v2.0/devicecode", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_id") != DefaultClientID {
			http.Error(w, "wrong client", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"user_code": "ABCD-EFGH", "device_code": "dev-123", "verification_uri": "https://microsoft.com/devicelogin", "message": "open the page", "expires_in": 900, "interval": 1})
	})
	mux.HandleFunc("/tenant1/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Form.Get("grant_type") {
		case "urn:ietf:params:oauth:grant-type:device_code":
			if f.declined {
				writeStatus(w, http.StatusBadRequest, map[string]string{"error": "authorization_declined", "error_description": "declined"})
				return
			}
			if f.pending > 0 {
				f.pending--
				writeStatus(w, http.StatusBadRequest, map[string]string{"error": "authorization_pending"})
				return
			}
			writeJSON(w, map[string]any{"access_token": "arm-1", "refresh_token": "rt-1", "expires_in": 3600})
		case "refresh_token":
			scope := ""
			if fs := strings.Fields(r.Form.Get("scope")); len(fs) > 0 {
				scope = fs[0]
			}
			f.tokenHits[scope]++
			if !f.refreshOK || r.Form.Get("refresh_token") == "" {
				writeStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "AADSTS700082: the refresh token expired.\r\nTrace: x"})
				return
			}
			tok := "tok-" + strings.SplitN(scope, "/", 2)[0]
			writeJSON(w, map[string]any{"access_token": tok, "refresh_token": "rt-2", "expires_in": 3600})
		default:
			http.Error(w, "unsupported", http.StatusBadRequest)
		}
	})
	mux.HandleFunc("/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, map[string]any{
			"value":    []map[string]string{{"subscriptionId": "sub-a", "displayName": "Team A", "state": "Enabled"}},
			"nextLink": f.srv.URL + "/subscriptions-page2",
		})
	})
	mux.HandleFunc("/subscriptions-page2", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, map[string]any{"value": []map[string]string{{"subscriptionId": "sub-b", "displayName": "Team B", "state": "Enabled"}}})
	})
	mux.HandleFunc("/subscriptions/sub-a/providers/Microsoft.ContainerService/managedClusters", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, map[string]any{
			"value": []any{
				map[string]any{
					"id":       "/subscriptions/sub-a/resourceGroups/rg-one/providers/Microsoft.ContainerService/managedClusters/aks-one",
					"name":     "aks-one",
					"location": "eastus",
					"properties": map[string]any{
						"fqdn":                   "aks-one-dns.hcp.eastus.azmk8s.io",
						"kubernetesVersion":      "1.30.5",
						"aadProfile":             map[string]any{"managed": true},
						"powerState":             map[string]any{"code": "Running"},
						"apiServerAccessProfile": map[string]any{"enablePrivateCluster": false},
					},
				},
			},
			"nextLink": f.srv.URL + "/subscriptions/sub-a/providers/Microsoft.ContainerService/managedClusters-page2",
		})
	})
	mux.HandleFunc("/subscriptions/sub-a/providers/Microsoft.ContainerService/managedClusters-page2", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, map[string]any{"value": []any{
			map[string]any{
				"id":   "/subscriptions/sub-a/resourceGroups/rg-two/providers/Microsoft.ContainerService/managedClusters/aks-private",
				"name": "aks-private", "location": "westeurope",
				"properties": map[string]any{
					"privateFQDN":            "aks-private.privatelink.westeurope.azmk8s.io",
					"powerState":             map[string]any{"code": "Stopped"},
					"apiServerAccessProfile": map[string]any{"enablePrivateCluster": true},
				},
			},
		}})
	})
	mux.HandleFunc("/subscriptions/sub-b/providers/Microsoft.ContainerService/managedClusters", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, map[string]any{"value": []any{}})
	})
	mux.HandleFunc("/subscriptions/sub-a/providers/Microsoft.Insights/eventtypes/management/values", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		if q := r.URL.Query().Get("$filter"); q != "" {
			f.activityFilter = q
		}
		f.mu.Unlock()
		if r.URL.Query().Get("page") == "2" {
			writeJSON(w, map[string]any{"value": []any{
				map[string]any{"eventTimestamp": "2026-12-16T09:00:00Z", "operationName": map[string]string{"value": "Microsoft.ContainerService/managedClusters/write", "localizedValue": "Create or Update Managed Cluster"},
					"status": map[string]string{"value": "Failed"}, "category": map[string]string{"value": "Administrative"}, "caller": "bob@example.com", "resourceId": "/x"},
			}})
			return
		}
		writeJSON(w, map[string]any{"value": []any{
			map[string]any{"eventTimestamp": "2026-12-16T10:00:05Z", "operationName": map[string]string{"value": "Microsoft.ContainerService/managedClusters/agentPools/write", "localizedValue": "Create or Update Agent Pool"},
				"status": map[string]string{"value": "Succeeded"}, "category": map[string]string{"value": "Administrative"}, "caller": "alice@example.com", "resourceId": "/x/agentPools/np1"},
			map[string]any{"eventTimestamp": "2026-12-16T10:00:00Z", "operationName": map[string]string{"value": "Microsoft.ContainerService/managedClusters/agentPools/write"},
				"status": map[string]string{"value": "Started"}, "category": map[string]string{"value": "Administrative"}},
			map[string]any{"eventTimestamp": "2026-12-16T09:30:00Z", "operationName": map[string]string{"value": "Microsoft.ContainerService/managedClusters/listClusterUserCredential/action"},
				"status": map[string]string{"value": "Succeeded"}, "category": map[string]string{"value": "Administrative"}},
		}, "nextLink": f.srv.URL + r.URL.Path + "?page=2"})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	return &Client{
		HTTP:      f.srv.Client(),
		Authority: f.srv.URL,
		ARM:       f.srv.URL,
		ClientID:  DefaultClientID,
		Now:       func() time.Time { return now },
		Sleep:     func(context.Context, time.Duration) error { return nil },
	}
}

func (f *fakeAzure) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seenAuth = append(f.seenAuth, r.Header.Get("Authorization"))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func signIn(t *testing.T, c *Client) *Session {
	t.Helper()
	d, err := c.StartDevice(context.Background(), "tenant1")
	if err != nil {
		t.Fatalf("StartDevice: %v", err)
	}
	if d.UserCode != "ABCD-EFGH" || d.VerificationURI == "" {
		t.Fatalf("device code = %+v", d)
	}
	s, err := c.WaitDevice(context.Background(), d)
	if err != nil {
		t.Fatalf("WaitDevice: %v", err)
	}
	return s
}

func TestDeviceSignInWaitsForApproval(t *testing.T) {
	f := &fakeAzure{pending: 2}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	if s.Tenant() != "tenant1" {
		t.Fatalf("tenant = %q", s.Tenant())
	}
	tok, err := s.Token(context.Background(), ARMScope)
	if err != nil || tok != "arm-1" {
		t.Fatalf("ARM token = %q, %v; want the one from sign-in", tok, err)
	}
	if f.pending != 0 {
		t.Fatalf("pending polls left = %d, want all polled", f.pending)
	}
}

func TestDeviceSignInDeclined(t *testing.T) {
	f := &fakeAzure{declined: true}
	c := newFakeAzure(t, f)
	d, err := c.StartDevice(context.Background(), "tenant1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitDevice(context.Background(), d); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("WaitDevice = %v, want declined", err)
	}
}

func TestDeviceCodeExpiresWithoutApproval(t *testing.T) {
	f := &fakeAzure{pending: 1000}
	c := newFakeAzure(t, f)
	d, err := c.StartDevice(context.Background(), "tenant1")
	if err != nil {
		t.Fatal(err)
	}
	// Move the clock past the code's lifetime after the first poll.
	c.Sleep = func(context.Context, time.Duration) error {
		now := d.ExpiresAt.Add(time.Second)
		c.Now = func() time.Time { return now }
		return nil
	}
	if _, err := c.WaitDevice(context.Background(), d); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("WaitDevice = %v, want expired", err)
	}
}

func TestListsSubscriptionsAndClustersAcrossPages(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	ctx := context.Background()
	subs, err := c.Subscriptions(ctx, s)
	if err != nil {
		t.Fatalf("Subscriptions: %v", err)
	}
	if len(subs) != 2 || subs[0].ID != "sub-a" || subs[1].Name != "Team B" {
		t.Fatalf("subscriptions = %+v", subs)
	}
	cls, err := c.Clusters(ctx, s, subs)
	if err != nil {
		t.Fatalf("Clusters: %v", err)
	}
	if len(cls) != 2 {
		t.Fatalf("clusters = %+v, want 2 across pages", cls)
	}
	one := cls[0]
	if one.Name != "aks-one" || one.ResourceGroup != "rg-one" || one.Server != "https://aks-one-dns.hcp.eastus.azmk8s.io:443" || !one.EntraAuth || !one.Running || one.Private {
		t.Fatalf("public cluster = %+v", one)
	}
	if one.Context() != "azure:sub-a/rg-one/aks-one" {
		t.Fatalf("context = %q", one.Context())
	}
	priv := cls[1]
	if !priv.Private || priv.Running || priv.Server != "https://aks-private.privatelink.westeurope.azmk8s.io:443" || priv.EntraAuth {
		t.Fatalf("private stopped cluster = %+v", priv)
	}
	if priv.ResourceGroup != "rg-two" {
		t.Fatalf("resource group = %q", priv.ResourceGroup)
	}
}

func TestClusterRequestsCarryOnlyTheArmToken(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	if _, err := c.Subscriptions(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.seenAuth {
		if a != "Bearer arm-1" {
			t.Fatalf("Authorization = %q, want the ARM token", a)
		}
	}
}

func TestRestConfigSendsAKSTokenPerRequest(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	cl := Cluster{Name: "aks-one", Server: "https://aks.example:443", EntraAuth: true}
	cfg, err := c.RestConfig(s, cl)
	if err != nil {
		t.Fatalf("RestConfig: %v", err)
	}
	if cfg.Host != cl.Server {
		t.Fatalf("host = %q", cfg.Host)
	}
	// Stand in for the API server: the transport must add the AKS token.
	var got string
	stub := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		got = r.Header.Get("Authorization")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: r}, nil
	})
	rt := cfg.WrapTransport(stub)
	req, _ := http.NewRequest(http.MethodGet, cl.Server+"/api/v1/namespaces", nil)
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	resp.Body.Close()
	if got != "Bearer tok-6dae42f8-4368-4678-94ff-3960e28e3630" {
		t.Fatalf("Authorization = %q", got)
	}
	if req.Header.Get("Authorization") != "" {
		t.Fatal("the original request was changed; it must be cloned")
	}
}

func TestRestConfigRefusesClustersWithoutEntraSignIn(t *testing.T) {
	c := New()
	s := &Session{client: c}
	if _, err := c.RestConfig(s, Cluster{Name: "old", Server: "https://x:443", EntraAuth: false}); err == nil || !strings.Contains(err.Error(), "kubeconfig") {
		t.Fatalf("RestConfig = %v, want refusal that points at the kubeconfig folder", err)
	}
	if _, err := c.RestConfig(s, Cluster{Name: "nofqdn", EntraAuth: true}); err == nil {
		t.Fatal("RestConfig without a server should fail")
	}
}

func TestExpiredRefreshIsSessionExpired(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	// Lapse the cached ARM token so the next call must refresh, and refuse refreshes.
	s.access = map[string]cachedToken{}
	f.refreshOK = false
	_, err := s.Token(context.Background(), AKSScope)
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("Token = %v, want ErrSessionExpired", err)
	}
	if _, err := s.Token(context.Background(), ARMScope); !errors.Is(err, ErrSignedOut) && !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("after expiry, Token = %v", err)
	}
}

func TestTokenCachedUntilNearExpiry(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	ctx := context.Background()
	for range 3 {
		if _, err := s.Token(ctx, AKSScope); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.tokenHits[AKSScope]; n != 1 {
		t.Fatalf("refresh requests for AKS scope = %d, want 1 (cached)", n)
	}
}

func TestCleanTenantRejectsPathTricks(t *testing.T) {
	cases := map[string]string{
		"":                                     "organizations",
		"contoso.onmicrosoft.com":              "contoso.onmicrosoft.com",
		"11111111-2222-3333-4444-555555555555": "11111111-2222-3333-4444-555555555555",
		"../evil":                              "organizations",
		"a/b":                                  "organizations",
		"a?x=1":                                "organizations",
	}
	for in, want := range cases {
		if got := cleanTenant(in); got != want {
			t.Errorf("cleanTenant(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOAuthErrorKeepsFirstLineOnly(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	f.refreshOK = false
	_ = signIn(t, c)
	err := c.postForm(context.Background(), c.authURL("tenant1", "token"), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {""}}, &struct{}{})
	var oe *oauthError
	if !errors.As(err, &oe) || oe.Code != "invalid_grant" || strings.Contains(oe.Description, "Trace") {
		t.Fatalf("err = %#v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestActivityLogKeepsOutcomesOfChanges(t *testing.T) {
	f := &fakeAzure{}
	c := newFakeAzure(t, f)
	s := signIn(t, c)
	from := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	evs, err := c.ActivityLog(context.Background(), s, "sub-a", "/subscriptions/sub-a/resourceGroups/rg-one/providers/Microsoft.ContainerService/managedClusters/aks-one", "", from, from.Add(7*24*time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || evs[0].Name != "Create or Update Agent Pool" || evs[0].Caller != "alice@example.com" || evs[1].Status != "Failed" {
		t.Fatalf("events = %+v", evs)
	}
	f.mu.Lock()
	got := f.activityFilter
	f.mu.Unlock()
	if !strings.Contains(got, "resourceUri eq '/subscriptions/sub-a/resourceGroups/rg-one/") || !strings.Contains(f.activityFilter, "eventTimestamp ge '2026-12-09T12:00:00Z'") {
		t.Fatalf("filter = %q", got)
	}
	if _, err := c.ActivityLog(context.Background(), s, "sub-a", "", "MC_rg_o'brien", from, from, 5); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(f.activityFilter, "resourceGroupName eq 'MC_rg_o''brien'") {
		t.Fatalf("filter = %q", f.activityFilter)
	}
}
