package setupapi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/magnuscloud/k-vista/internal/connect"
	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/signin"
	"github.com/magnuscloud/k-vista/internal/wayfinder"
)

// FolderStatus is the kubeconfig folder setting and what K-Vista found in it.
type FolderStatus struct {
	Folder string `json:"folder"`
	// Source is where the folder was set: flag (--kubeconfig-dir), env
	// ($KVISTA_KUBECONFIG_DIR), saved (in the UI) or "" when none is.
	Source string `json:"source"`
	// Editable is false when a flag or variable set it for this run.
	Editable bool              `json:"editable"`
	Error    string            `json:"error,omitempty"`
	Files    []kube.FolderFile `json:"files"`
	// Wayfinder is Wayfinder's kubeconfig folder, when it is on this machine.
	Wayfinder string `json:"wayfinder,omitempty"`
	// Overridden is the kubeconfig file given with --kubeconfig for this
	// run, which K-Vista uses instead of the folder; "" otherwise.
	Overridden string `json:"overridden,omitempty"`
	// Clusters says, for each cluster in the folder (by its name in
	// K-Vista), whether it is signed in and until when.
	Clusters map[string]FolderCluster `json:"clusters,omitempty"`
}

// FolderCluster is what K-Vista knows about signing in to one folder cluster.
type FolderCluster struct {
	// Active is true while K-Vista is connected to this cluster.
	Active bool `json:"active,omitempty"`
	// Check is the last background connection check, nil before the first.
	Check *connect.ClusterCheck `json:"check,omitempty"`
	// Signin is how the cluster signs in, read from its kubeconfig user and,
	// for AWS SSO, the AWS CLI's SSO cache. No token is ever included.
	Signin signin.Info `json:"signin"`
	// Local is true when the cluster's API server is on this machine, as
	// behind Wayfinder's SSM tunnel: it answers only while that tunnel is
	// open.
	Local bool `json:"local,omitempty"`
	// Tunnel is K-Vista's last request to Wayfinder to open this cluster's
	// tunnel, if any.
	Tunnel *wayfinder.Job `json:"tunnel,omitempty"`
}

// KubeconfigFolder reports the folder in use and the files in it.
func (s *Service) KubeconfigFolder() *FolderStatus {
	dir, source := s.Conn.Folder()
	out := &FolderStatus{Folder: dir, Source: source, Editable: source == "" || source == "saved",
		Files: []kube.FolderFile{}, Wayfinder: kube.WayfinderKubeconfigs()}
	if dir == "" {
		return out
	}
	opts := s.Conn.KubeOptions()
	if !opts.FolderOnly() {
		out.Overridden = opts.Kubeconfig
	}
	f, err := kube.ReadFolder(opts)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Files = f.Files
	if len(f.Config.Contexts) == 0 {
		out.Error = "no kubeconfig files with contexts in this folder"
		return out
	}
	env := signin.Default()
	if s.SigninEnv != nil {
		env = *s.SigninEnv
	}
	checks := s.Conn.Checks()
	active := s.Conn.ContextName()
	out.Clusters = make(map[string]FolderCluster, len(f.Config.Contexts))
	jobs := s.tunnels().Jobs()
	for name, c := range f.Config.Contexts {
		fc := FolderCluster{Signin: signin.Describe(f.Config.AuthInfos[c.AuthInfo], env)}
		if cl := f.Config.Clusters[c.Cluster]; cl != nil {
			fc.Local = kube.IsLoopback(cl.Server)
		}
		if j, ok := jobs[name]; ok {
			j := j
			fc.Tunnel = &j
		}
		if out.Overridden == "" {
			// The checks and connection are about the folder's clusters
			// only while the folder is in use.
			fc.Active = name == active
			if ck, ok := checks[name]; ok {
				fc.Check = &ck
			}
		}
		out.Clusters[name] = fc
	}
	return out
}

// checkFolderClusters starts background checks of the folder's clusters that
// have none yet, or whose check failed over a minute ago, so the folder page
// can show which are signed in. Checks only read.
// It returns whether any check was started.
func (s *Service) checkFolderClusters(st *FolderStatus) bool {
	if st == nil || st.Overridden != "" || len(st.Clusters) == 0 {
		return false
	}
	var due []string
	for name, c := range st.Clusters {
		if c.Active {
			continue
		}
		// A tunnel that opened since the last failed check is checked
		// again at once, so the page shows it signed in.
		reopened := c.Check != nil && c.Tunnel != nil && c.Tunnel.State == "ready" && c.Check.CheckedAt.Before(c.Tunnel.ReadyAt)
		if c.Check == nil || (c.Check.State == "failed" && (reopened || time.Since(c.Check.CheckedAt) > time.Minute)) {
			due = append(due, name)
		}
	}
	sort.Strings(due)
	s.Conn.CheckClusters(due)
	return len(due) > 0
}

// SetKubeconfigFolder saves the folder ("" forgets it) and starts using it:
// while one is set, its clusters are the only ones K-Vista lists. The
// connection is reopened on the folder's first cluster (or, when the folder
// is forgotten, the kubeconfig's current context). Only K-Vista's own
// setting file is written; the kubeconfig files are only read.
func (s *Service) SetKubeconfigFolder(dir string) (*FolderStatus, error) {
	if _, source := s.Conn.Folder(); source == "flag" || source == "env" {
		what := "--kubeconfig-dir"
		if source == "env" {
			what = "$" + kube.FolderEnv
		}
		return nil, fmt.Errorf("the kubeconfig folder is set by %s for this run; start K-Vista without it to choose one here", what)
	}
	dir = kube.ExpandPath(dir)
	if dir != "" {
		abs, err := filepath.Abs(dir)
		if err == nil {
			dir = abs
		}
		fi, err := os.Stat(dir)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("folder %s does not exist", dir)
		case err != nil:
			return nil, fmt.Errorf("cannot open %s: %w", dir, err)
		case !fi.IsDir():
			return nil, fmt.Errorf("%s is a file; pick the folder that holds your kubeconfig files", dir)
		}
	}
	if err := kube.SaveFolderSetting(s.Paths.Home, dir); err != nil {
		return nil, fmt.Errorf("saving the setting: %w", err)
	}
	source := "saved"
	before, _ := s.Conn.Folder()
	s.Conn.SetFolder(dir, source)
	changed := before != dir && s.Conn.KubeOptions().Kubeconfig == ""
	if changed || (dir != "" && s.Conn.ContextName() == "" && s.Conn.Connecting() == "") {
		// The cluster list changed (or nothing is connected yet): connect to
		// the first cluster there is.
		go func() {
			if err := s.Conn.Use(s.BaseCtx, ""); err != nil {
				s.Log.Info("could not connect after changing the kubeconfig folder", "err", err)
			}
		}()
	}
	return s.KubeconfigFolder(), nil
}
