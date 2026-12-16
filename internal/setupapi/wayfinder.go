package setupapi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/wayfinder"
)

// The kubeconfig folder page can ask Wayfinder to open the SSM tunnel of a
// cluster whose kubeconfig points at a local port that nothing answers on.
// Wayfinder does the work in a window of its own (see package wayfinder);
// K-Vista only runs its kube command for the one cluster picked.

func (s *Service) tunnels() *wayfinder.Opener {
	s.tunnelMu.Lock()
	defer s.tunnelMu.Unlock()
	if s.Tunnels == nil {
		s.Tunnels = wayfinder.NewOpener()
	}
	return s.Tunnels
}

func (s *Service) wayfinderEnv() wayfinder.Env {
	if s.WayfinderEnv != nil {
		return *s.WayfinderEnv
	}
	return wayfinder.DefaultEnv()
}

// WayfinderStatus is what the folder page shows about running Wayfinder.
type WayfinderStatus struct {
	Program *wayfinder.Program `json:"program,omitempty"`
	Error   string             `json:"error,omitempty"`
	// Saved is the wayfinder.cjs path saved on the folder page, if any.
	Saved string `json:"saved,omitempty"`
}

// Wayfinder says whether K-Vista can run Wayfinder here, and how.
func (s *Service) Wayfinder() *WayfinderStatus {
	dir, _ := s.Conn.Folder()
	out := &WayfinderStatus{Saved: wayfinder.LoadSetting(s.Paths.Home)}
	p, err := wayfinder.Find(s.Paths.Home, dir, s.wayfinderEnv())
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Program = p
	return out
}

// SetWayfinderProgram saves the path of wayfinder.cjs ("" forgets it).
func (s *Service) SetWayfinderProgram(script string) (*WayfinderStatus, error) {
	if _, err := wayfinder.SaveSetting(s.Paths.Home, script); err != nil {
		return nil, err
	}
	return s.Wayfinder(), nil
}

// ErrNeedsReason means the cluster is in a production account in Wayfinder,
// which needs a reason for every connection.
type ErrNeedsReason struct{ Account string }

func (e *ErrNeedsReason) Error() string {
	return fmt.Sprintf("%s is a production account in Wayfinder, which needs a reason or ticket for every connection", e.Account)
}

// OpenTunnel asks Wayfinder to open the tunnel of one folder cluster (by its
// name in K-Vista). reason is passed to Wayfinder for production accounts,
// which need one. The tunnel opens in the background: watch the job.
func (s *Service) OpenTunnel(ctx context.Context, name, reason string) (*wayfinder.Job, error) {
	opts := s.Conn.KubeOptions()
	if opts.Folder == "" {
		return nil, errors.New("no kubeconfig folder is in use")
	}
	if !opts.FolderOnly() {
		return nil, errors.New("K-Vista was started with --kubeconfig, so it does not use the folder this run")
	}
	f, err := kube.ReadFolder(opts)
	if err != nil {
		return nil, err
	}
	file, ok := f.Origin[name]
	if !ok {
		return nil, fmt.Errorf("no cluster named %s in the kubeconfig folder", name)
	}
	p, err := wayfinder.Find(s.Paths.Home, f.Dir, s.wayfinderEnv())
	if err != nil {
		return nil, err
	}
	o := s.tunnels()
	targets, err := o.Targets(ctx, p)
	if err != nil {
		return nil, err
	}
	t := wayfinder.Match(targets, file)
	if t == nil {
		return nil, fmt.Errorf("%s is not one of Wayfinder's clusters (its file %s does not match a cluster in Wayfinder's client files at %s), so K-Vista cannot ask Wayfinder to open its tunnel", name, file, p.Home)
	}
	reason = wayfinder.CleanReason(reason)
	if t.Prod && reason == "" {
		return nil, &ErrNeedsReason{Account: t.Account}
	}
	j, err := o.Start(p, *t, name, filepath.Join(f.Dir, file), reason)
	if err == nil {
		s.Log.Info("asked Wayfinder to open a tunnel", "context", name, "account", t.Account, "resource", t.Resource, "production", t.Prod)
	}
	return j, err
}
