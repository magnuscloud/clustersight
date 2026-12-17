// Package azsignin is K-Vista's own Azure sign-in. It uses the OAuth device
// code flow against Microsoft Entra ID (the same public client the Azure CLI
// uses), lists AKS clusters through Azure Resource Manager (read-only) and
// connects to each cluster's API server with a Microsoft Entra token. It
// needs neither az nor kubelogin, and it never touches the Azure CLI's token
// cache.
//
// Tokens live only in memory: closing K-Vista ends the sign-in. Nothing is
// written to disk, and no token is ever returned to the UI or logged.
package azsignin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/rest"
)

const (
	// DefaultClientID is the Azure CLI's public client. Device code sign-in
	// works with it without an app registration.
	DefaultClientID = "04b07795-8ddb-461a-bbee-02f9e1bf7b46"
	// DefaultAuthority is the Entra ID sign-in host.
	DefaultAuthority = "https://login.microsoftonline.com"
	// DefaultARM is Azure Resource Manager.
	DefaultARM = "https://management.azure.com"

	// ARMScope is the token for Resource Manager (listing subscriptions and clusters).
	ARMScope = "https://management.core.windows.net//.default"
	// AKSScope is the token the API servers of AKS clusters that use Microsoft
	// Entra ID accept (the AKS AAD server application).
	AKSScope = "6dae42f8-4368-4678-94ff-3960e28e3630/.default"

	subscriptionsAPI   = "2022-12-01"
	managedClustersAPI = "2024-02-01"
	maxPages           = 50
)

// ErrSignedOut means there is no Azure sign-in: sign in first.
var ErrSignedOut = errors.New("not signed in to Azure: choose Sign in to Azure")

// ErrSessionExpired means the Azure sign-in ran out or was revoked.
var ErrSessionExpired = errors.New("your Azure sign-in has expired: sign in to Azure again")

// Client talks to Entra ID and Azure Resource Manager. The zero value is not
// usable: call New.
type Client struct {
	HTTP      *http.Client
	Authority string
	ARM       string
	ClientID  string
	Now       func() time.Time
	Sleep     func(context.Context, time.Duration) error
}

// New returns a client for the public Azure cloud.
func New() *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		Authority: DefaultAuthority,
		ARM:       DefaultARM,
		ClientID:  DefaultClientID,
	}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// DeviceCode is a sign-in in progress: the user opens VerificationURI, types
// UserCode and approves.
type DeviceCode struct {
	UserCode        string    `json:"userCode"`
	VerificationURI string    `json:"verificationUri"`
	Message         string    `json:"message"`
	ExpiresAt       time.Time `json:"expiresAt"`

	deviceCode string
	interval   time.Duration
	tenant     string
}

// Session is a signed-in Azure account, held in memory only.
type Session struct {
	tenant  string
	mu      sync.Mutex
	refresh string
	access  map[string]cachedToken // by scope
	client  *Client
}

type cachedToken struct {
	token   string
	expires time.Time
}

// Subscription is an Azure subscription the account can read.
type Subscription struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state,omitempty"`
}

// Cluster is one AKS cluster found through Resource Manager.
type Cluster struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Subscription  string `json:"subscription"`
	ResourceGroup string `json:"resourceGroup"`
	// NodeResourceGroup is the group AKS keeps the cluster's nodes, disks
	// and load balancers in (MC_...).
	NodeResourceGroup string `json:"nodeResourceGroup,omitempty"`
	Location          string `json:"location,omitempty"`
	Version           string `json:"version,omitempty"`
	// Server is the API server URL, from the public or, for a private
	// cluster, the private FQDN. Empty when Azure reports neither.
	Server string `json:"server,omitempty"`
	// Private is true when the API server has no public address: it answers
	// only from the cluster's network (a VPN or peered network).
	Private bool `json:"private,omitempty"`
	// Running is false for a stopped cluster.
	Running bool `json:"running"`
	// EntraAuth is true when the cluster accepts Microsoft Entra tokens. Only
	// such clusters are connected by this sign-in.
	EntraAuth bool `json:"entraAuth"`
}

// ContextPrefix starts the name K-Vista uses for an AKS cluster in its lists.
const ContextPrefix = "azure:"

// Context is the name K-Vista uses for an AKS cluster in its lists.
func (c Cluster) Context() string {
	return ContextPrefix + c.Subscription + "/" + c.ResourceGroup + "/" + c.Name
}

// StartDevice asks Entra ID for a device code. tenant may be "" (any tenant
// the account belongs to: "organizations") or a tenant ID or domain.
func (c *Client) StartDevice(ctx context.Context, tenant string) (*DeviceCode, error) {
	tenant = cleanTenant(tenant)
	form := url.Values{"client_id": {c.ClientID}, "scope": {ARMScope + " offline_access"}}
	var out struct {
		UserCode        string `json:"user_code"`
		DeviceCode      string `json:"device_code"`
		VerificationURI string `json:"verification_uri"`
		Message         string `json:"message"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := c.postForm(ctx, c.authURL(tenant, "devicecode"), form, &out); err != nil {
		return nil, fmt.Errorf("starting Azure sign-in: %w", err)
	}
	if out.DeviceCode == "" || out.UserCode == "" {
		return nil, errors.New("starting Azure sign-in: Microsoft returned no code")
	}
	interval := time.Duration(out.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	return &DeviceCode{
		UserCode:        out.UserCode,
		VerificationURI: out.VerificationURI,
		Message:         out.Message,
		ExpiresAt:       c.now().Add(time.Duration(out.ExpiresIn) * time.Second),
		deviceCode:      out.DeviceCode,
		interval:        interval,
		tenant:          tenant,
	}, nil
}

// WaitDevice polls until the user approves, declines, or the code expires.
// It returns the signed-in session.
func (c *Client) WaitDevice(ctx context.Context, d *DeviceCode) (*Session, error) {
	interval := d.interval
	for {
		if !d.ExpiresAt.IsZero() && !c.now().Before(d.ExpiresAt) {
			return nil, errors.New("the Azure sign-in code expired: start the sign-in again")
		}
		if err := c.sleep(ctx, interval); err != nil {
			return nil, err
		}
		var tok struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresIn    int    `json:"expires_in"`
		}
		form := url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"client_id":   {c.ClientID},
			"device_code": {d.deviceCode},
		}
		err := c.postForm(ctx, c.authURL(d.tenant, "token"), form, &tok)
		if err == nil {
			if tok.RefreshToken == "" {
				return nil, errors.New("Azure sign-in gave no refresh token")
			}
			s := &Session{tenant: d.tenant, refresh: tok.RefreshToken, access: map[string]cachedToken{}, client: c}
			s.access[ARMScope] = cachedToken{token: tok.AccessToken, expires: c.now().Add(time.Duration(tok.ExpiresIn) * time.Second)}
			return s, nil
		}
		var oe *oauthError
		if !errors.As(err, &oe) {
			return nil, fmt.Errorf("Azure sign-in: %w", err)
		}
		switch oe.Code {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "authorization_declined":
			return nil, errors.New("the Azure sign-in was declined")
		case "expired_token", "bad_verification_code":
			return nil, errors.New("the Azure sign-in code expired: start the sign-in again")
		default:
			return nil, fmt.Errorf("Azure sign-in: %s", oe.Description)
		}
	}
}

// Token returns an access token for scope, refreshing it when it is close to
// expiry. It returns ErrSessionExpired when Entra ID refuses the refresh.
func (s *Session) Token(ctx context.Context, scope string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.client
	if t, ok := s.access[scope]; ok && t.expires.After(c.now().Add(time.Minute)) {
		return t.token, nil
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {c.ClientID},
		"refresh_token": {s.refresh},
		"scope":         {scope + " offline_access"},
	}
	if err := c.postForm(ctx, c.authURL(s.tenant, "token"), form, &out); err != nil {
		var oe *oauthError
		if errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "interaction_required") {
			s.refresh = ""
			s.access = map[string]cachedToken{}
			return "", ErrSessionExpired
		}
		return "", fmt.Errorf("Azure token for %s: %w", scope, err)
	}
	if out.RefreshToken != "" {
		s.refresh = out.RefreshToken
	}
	s.access[scope] = cachedToken{token: out.AccessToken, expires: c.now().Add(time.Duration(out.ExpiresIn) * time.Second)}
	return out.AccessToken, nil
}

// Subscriptions lists the subscriptions the account can read.
func (c *Client) Subscriptions(ctx context.Context, s *Session) ([]Subscription, error) {
	var out []Subscription
	next := c.ARM + "/subscriptions?api-version=" + subscriptionsAPI
	for range maxPages {
		var page struct {
			Value []struct {
				SubscriptionID string `json:"subscriptionId"`
				DisplayName    string `json:"displayName"`
				State          string `json:"state"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := c.armGet(ctx, s, next, &page); err != nil {
			return nil, err
		}
		for _, v := range page.Value {
			out = append(out, Subscription{ID: v.SubscriptionID, Name: v.DisplayName, State: v.State})
		}
		if page.NextLink == "" {
			break
		}
		next = page.NextLink
	}
	return out, nil
}

// Clusters lists the AKS clusters in each subscription. Only reads.
func (c *Client) Clusters(ctx context.Context, s *Session, subs []Subscription) ([]Cluster, error) {
	var out []Cluster
	for _, sub := range subs {
		next := c.ARM + "/subscriptions/" + url.PathEscape(sub.ID) + "/providers/Microsoft.ContainerService/managedClusters?api-version=" + managedClustersAPI
		for range maxPages {
			var page struct {
				Value []managedCluster `json:"value"`
				// NextLink is the next page of this subscription's list.
				NextLink string `json:"nextLink"`
			}
			if err := c.armGet(ctx, s, next, &page); err != nil {
				return nil, fmt.Errorf("listing AKS clusters in %s: %w", sub.Name, err)
			}
			for _, mc := range page.Value {
				out = append(out, mc.cluster(sub.ID))
			}
			if page.NextLink == "" {
				break
			}
			next = page.NextLink
		}
	}
	return out, nil
}

type managedCluster struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Props    struct {
		FQDN              string `json:"fqdn"`
		PrivateFQDN       string `json:"privateFQDN"`
		NodeResourceGroup string `json:"nodeResourceGroup"`
		KubernetesVersion string `json:"kubernetesVersion"`
		AADProfile        *struct {
			Managed bool `json:"managed"`
		} `json:"aadProfile"`
		DisableLocalAccounts bool `json:"disableLocalAccounts"`
		APIServerAccess      struct {
			EnablePrivate bool `json:"enablePrivateCluster"`
		} `json:"apiServerAccessProfile"`
		PowerState struct {
			Code string `json:"code"`
		} `json:"powerState"`
	} `json:"properties"`
}

func (mc managedCluster) cluster(sub string) Cluster {
	c := Cluster{
		ID:                mc.ID,
		Name:              mc.Name,
		Subscription:      sub,
		Location:          mc.Location,
		Version:           mc.Props.KubernetesVersion,
		NodeResourceGroup: mc.Props.NodeResourceGroup,
		Running:           !strings.EqualFold(mc.Props.PowerState.Code, "Stopped"),
		// Entra tokens are accepted when AAD integration is on. Local accounts
		// are not used by this sign-in.
		EntraAuth: mc.Props.AADProfile != nil,
		Private:   mc.Props.APIServerAccess.EnablePrivate || (mc.Props.FQDN == "" && mc.Props.PrivateFQDN != ""),
	}
	switch {
	case mc.Props.FQDN != "":
		c.Server = "https://" + mc.Props.FQDN + ":443"
	case mc.Props.PrivateFQDN != "":
		c.Server = "https://" + mc.Props.PrivateFQDN + ":443"
	}
	// The resource group sits in the ARM id: /subscriptions/<s>/resourceGroups/<rg>/...
	parts := strings.Split(strings.Trim(mc.ID, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		if strings.EqualFold(parts[i], "resourceGroups") {
			c.ResourceGroup = parts[i+1]
			break
		}
	}
	return c
}

// RestConfig returns the client configuration for a cluster: its API server,
// the system's certificate authorities and a Microsoft Entra token per
// request. Nothing in it is written to disk.
func (c *Client) RestConfig(s *Session, cl Cluster) (*rest.Config, error) {
	if cl.Server == "" {
		return nil, fmt.Errorf("%s has no API server address in Azure", cl.Name)
	}
	if !cl.EntraAuth {
		return nil, fmt.Errorf("%s does not use Microsoft Entra sign-in, so K-Vista cannot sign in to it; use its kubeconfig in the kubeconfig folder instead", cl.Name)
	}
	cfg := &rest.Config{Host: cl.Server}
	cfg.WrapTransport = func(rt http.RoundTripper) http.RoundTripper {
		return bearer{rt: rt, s: s}
	}
	return cfg, nil
}

// bearer adds a fresh Entra token to each request.
type bearer struct {
	rt http.RoundTripper
	s  *Session
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := b.s.Token(r.Context(), AKSScope)
	if err != nil {
		return nil, err
	}
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+tok)
	return b.rt.RoundTrip(r2)
}

// Tenant returns the tenant the session was started in ("" when any).
func (s *Session) Tenant() string { return s.tenant }

func (c *Client) authURL(tenant, path string) string {
	return strings.TrimRight(c.Authority, "/") + "/" + tenant + "/oauth2/v2.0/" + path
}

func (c *Client) armGet(ctx context.Context, s *Session, u string, v any) error {
	tok, err := s.Token(ctx, ARMScope)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrSessionExpired
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Azure returned %s: %s", resp.Status, apiMessage(body))
	}
	return json.Unmarshal(body, v)
}

// oauthError is an error answer from Entra ID.
type oauthError struct {
	Code        string
	Description string
}

func (e *oauthError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func (c *Client) postForm(ctx context.Context, u string, form url.Values, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			// The description can echo request details; keep only the first line.
			desc, _, _ := strings.Cut(e.Description, "\r\n")
			return &oauthError{Code: e.Error, Description: desc}
		}
		return fmt.Errorf("%s", resp.Status)
	}
	return json.Unmarshal(body, v)
}

func apiMessage(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	return "no detail"
}

func cleanTenant(t string) string {
	t = strings.TrimSpace(t)
	if t == "" {
		return "organizations"
	}
	// Tenant IDs and domain names only: nothing that could change the URL path.
	for _, r := range t {
		if !(r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "organizations"
		}
	}
	return t
}
