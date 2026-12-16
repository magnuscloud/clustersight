package setupapi

import (
	"context"
	"errors"
	"time"

	"github.com/magnuscloud/k-vista/internal/azsignin"
)

// Azure sign-in states.
const (
	AzureSignedOut = "signedOut"
	AzurePending   = "pending"
	AzureSignedIn  = "signedIn"
	AzureError     = "error"
)

// AzureStatus is K-Vista's own Azure sign-in as the UI shows it. It never
// holds a token.
type AzureStatus struct {
	State         string                  `json:"state"`
	Device        *azsignin.DeviceCode    `json:"device,omitempty"`
	Error         string                  `json:"error,omitempty"`
	Tenant        string                  `json:"tenant,omitempty"`
	Subscriptions []azsignin.Subscription `json:"subscriptions"`
	Clusters      []azsignin.Cluster      `json:"clusters"`
}

// azureState is the sign-in in progress or done, guarded by Service.azMu.
type azureState struct {
	status AzureStatus
	sess   *azsignin.Session
	cancel context.CancelFunc
}

func (s *Service) azureAPI() *azsignin.Client {
	if s.Azure == nil {
		s.Azure = azsignin.New()
	}
	return s.Azure
}

// AzureStatus reports the Azure sign-in.
func (s *Service) AzureStatus() AzureStatus {
	s.azMu.Lock()
	defer s.azMu.Unlock()
	out := s.az.status
	out.Subscriptions = append([]azsignin.Subscription{}, out.Subscriptions...)
	out.Clusters = s.Conn.AzureClusters()
	if out.Clusters == nil {
		out.Clusters = []azsignin.Cluster{}
	}
	if out.State == "" {
		out.State = AzureSignedOut
	}
	return out
}

// StartAzureLogin starts the device code sign-in. The user opens the page it
// names and approves; the sign-in finishes in the background and the status
// shows the subscriptions and AKS clusters it found. tenant may be "".
func (s *Service) StartAzureLogin(tenant string) (AzureStatus, error) {
	api := s.azureAPI()
	ctx, cancel := context.WithTimeout(s.BaseCtx, 20*time.Minute)
	d, err := api.StartDevice(ctx, tenant)
	if err != nil {
		cancel()
		return AzureStatus{}, err
	}
	s.azMu.Lock()
	if s.az.cancel != nil {
		s.az.cancel()
	}
	s.az.cancel = cancel
	s.az.status = AzureStatus{State: AzurePending, Device: d, Tenant: tenant, Subscriptions: []azsignin.Subscription{}}
	s.azMu.Unlock()

	go func() {
		defer cancel()
		sess, err := api.WaitDevice(ctx, d)
		if err == nil {
			err = s.adoptAzure(ctx, api, sess, tenant)
		}
		if err == nil {
			return
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return // cancelled or signed out; the status already says so
		}
		s.azMu.Lock()
		s.az.status = AzureStatus{State: AzureError, Error: err.Error(), Tenant: tenant, Subscriptions: []azsignin.Subscription{}}
		s.azMu.Unlock()
		s.Log.Info("Azure sign-in did not finish", "err", err)
	}()
	return s.AzureStatus(), nil
}

// adoptAzure lists the subscriptions and AKS clusters the new session can
// read, and makes them the sign-in K-Vista connects with.
func (s *Service) adoptAzure(ctx context.Context, api *azsignin.Client, sess *azsignin.Session, tenant string) error {
	subs, clusters, err := listAzure(ctx, api, sess)
	if err != nil {
		return err
	}
	s.Conn.SetAzure(api, sess, clusters)
	s.azMu.Lock()
	s.az.sess = sess
	s.az.status = AzureStatus{State: AzureSignedIn, Tenant: tenant, Subscriptions: subs}
	s.azMu.Unlock()
	return nil
}

func listAzure(ctx context.Context, api *azsignin.Client, sess *azsignin.Session) ([]azsignin.Subscription, []azsignin.Cluster, error) {
	subs, err := api.Subscriptions(ctx, sess)
	if err != nil {
		return nil, nil, err
	}
	clusters, err := api.Clusters(ctx, sess, subs)
	if err != nil {
		return nil, nil, err
	}
	return subs, clusters, nil
}

// RefreshAzure lists the subscriptions and AKS clusters again. A sign-in that
// ran out is reported as signed out.
func (s *Service) RefreshAzure() (AzureStatus, error) {
	s.azMu.Lock()
	sess := s.az.sess
	s.azMu.Unlock()
	if sess == nil {
		return s.AzureStatus(), azsignin.ErrSignedOut
	}
	ctx, cancel := context.WithTimeout(s.BaseCtx, 2*time.Minute)
	defer cancel()
	subs, clusters, err := listAzure(ctx, s.azureAPI(), sess)
	if errors.Is(err, azsignin.ErrSessionExpired) {
		s.SignOutAzure()
		return s.AzureStatus(), err
	}
	if err != nil {
		return s.AzureStatus(), err
	}
	s.Conn.SetAzure(s.azureAPI(), sess, clusters)
	s.azMu.Lock()
	s.az.status.Subscriptions = subs
	s.azMu.Unlock()
	return s.AzureStatus(), nil
}

// SignOutAzure forgets the Azure sign-in and closes the connections to its
// clusters. Nothing was written to disk, so nothing else is removed.
func (s *Service) SignOutAzure() AzureStatus {
	s.azMu.Lock()
	if s.az.cancel != nil {
		s.az.cancel()
	}
	s.az = azureState{status: AzureStatus{State: AzureSignedOut, Subscriptions: []azsignin.Subscription{}}}
	s.azMu.Unlock()
	s.Conn.SetAzure(nil, nil, nil)
	return s.AzureStatus()
}

// CancelAzureLogin stops a sign-in waiting for approval.
func (s *Service) CancelAzureLogin() AzureStatus {
	s.azMu.Lock()
	if s.az.cancel != nil {
		s.az.cancel()
		s.az.cancel = nil
	}
	if s.az.status.State == AzurePending {
		s.az.status = AzureStatus{State: AzureSignedOut, Subscriptions: []azsignin.Subscription{}}
	}
	s.azMu.Unlock()
	return s.AzureStatus()
}
