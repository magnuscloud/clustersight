package setupapi

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/magnuscloud/k-vista/internal/kube"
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
	}
	return out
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
