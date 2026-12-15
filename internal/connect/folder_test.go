package connect

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/onboard"
)

// closedPort is a local port nothing listens on, like a Wayfinder tunnel
// whose window was closed.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestKubeconfigFolderAtRuntime(t *testing.T) {
	srv := fakeAPIServer(t)
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", filepath.Join(dir, "none"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	folder := filepath.Join(dir, "kubeconfigs")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	// Two clients' files with the same context name, as Wayfinder writes them.
	writeKubeconfig(t, filepath.Join(folder, "acme--prod-eks.yaml"), map[string]string{"prod-eks": srv.URL}, "prod-eks")
	writeKubeconfig(t, filepath.Join(folder, "globex--prod-eks.yaml"), map[string]string{"prod-eks": "https://" + closedPort(t)}, "prod-eks")

	m := New(kube.Options{}, onboard.PathsIn(filepath.Join(dir, "kvista")), nil)
	defer m.Close()
	if list, err := m.Contexts(); err == nil && len(list) != 0 {
		t.Fatalf("before a folder is set: %+v", list)
	}

	m.SetFolder(folder, "saved")
	if d, s := m.Folder(); d != folder || s != "saved" {
		t.Fatalf("Folder() = %q %q", d, s)
	}
	list, err := m.Contexts()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ContextInfo{}
	for _, c := range list {
		got[c.Name] = c
	}
	if c := got["acme--prod-eks"]; c.Source != "folder" || c.File != "acme--prod-eks.yaml" {
		t.Fatalf("acme = %+v (all %+v)", c, list)
	}
	if c := got["globex--prod-eks"]; c.Source != "folder" || c.File != "globex--prod-eks.yaml" {
		t.Fatalf("globex = %+v", c)
	}

	// "" connects to the folder's first cluster.
	if err := m.Use(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if m.ContextName() != "acme--prod-eks" {
		t.Fatalf("connected to %q", m.ContextName())
	}

	// A closed tunnel says what to do.
	err = m.Use(context.Background(), "globex--prod-eks")
	if err == nil || !strings.Contains(err.Error(), "local tunnel") || !strings.Contains(err.Error(), "Wayfinder") || !strings.Contains(err.Error(), "globex--prod-eks.yaml") {
		t.Fatalf("closed tunnel: %v", err)
	}
	if m.ContextName() != "acme--prod-eks" {
		t.Fatalf("failed switch dropped the connection: %q", m.ContextName())
	}

	// The fleet view shows which file each cluster came from.
	ov, err := m.Fleet(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range ov.Clusters {
		if c.Source != "folder" || !strings.HasSuffix(c.File, ".yaml") {
			t.Errorf("fleet cluster %+v", c)
		}
	}

	m.SetFolder("", "saved")
	if d, s := m.Folder(); d != "" || s != "" {
		t.Fatalf("cleared: %q %q", d, s)
	}
}

func TestExplainFolder(t *testing.T) {
	c := kube.Context{Name: "acme--prod-eks", File: "acme--prod-eks.yaml", Server: "https://localhost:6443"}
	tunnel := explainFolder(c, errors.New("Get \"https://localhost:6443/version\": dial tcp [::1]:6443: connectex: No connection could be made because the target machine actively refused it."))
	if !strings.Contains(tunnel, "localhost:6443") || !strings.Contains(tunnel, "node wayfinder.cjs kube") {
		t.Errorf("tunnel: %s", tunnel)
	}
	c.Server = "https://ABC.gr7.eu-west-1.eks.amazonaws.com"
	if s := explainFolder(c, errors.New("dial tcp: connection refused")); s != "" {
		t.Errorf("not a local tunnel, got %s", s)
	}
	signin := explainFolder(c, errors.New("getting credentials: exec: executable aws failed with exit code 255"))
	if !strings.Contains(signin, "Sign in to that cloud again") {
		t.Errorf("exec: %s", signin)
	}
}
