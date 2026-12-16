package setupapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/wayfinder"
)

const wfList = `workload-dev  (client helios-001, 111111111111, eu-central-1, dev)
  EKS
    dev-eks                  cluster dev-eks, ssm-forward

workload-prod  (client helios-001, 222222222222, eu-central-1, PROD)
  EKS
    prod-eks                 cluster prod-eks, ssm-forward
`

const localCluster = `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://localhost:1"}
contexts:
- name: c
  context: {cluster: c, user: u}
users:
- name: u
  user: {token: t}
`

type stillOpen struct{}

func (stillOpen) Exited() bool { return false }

func TestOpenTunnelThroughWayfinder(t *testing.T) {
	t.Setenv(kube.FolderEnv, "")
	s := newService(t)
	user := t.TempDir()
	wfHome := filepath.Join(user, ".wayfinder")
	folder := filepath.Join(wfHome, "kubeconfigs")
	_ = os.MkdirAll(filepath.Join(wfHome, "clients"), 0o700)
	_ = os.MkdirAll(folder, 0o700)
	for _, f := range []string{"helios-001--workload-dev-dev-eks.yaml", "helios-001--workload-prod-prod-eks.yaml", "mine.yaml"} {
		if err := os.WriteFile(filepath.Join(folder, f), []byte(localCluster), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(user, "wayfinder.cjs")
	_ = os.WriteFile(script, []byte("//"), 0o600)
	s.WayfinderEnv = &wayfinder.Env{
		Getenv:   func(string) string { return "" },
		UserHome: func() (string, error) { return user, nil },
		LookPath: func(string) (string, error) { return "node", nil },
		Cmdline:  func(int) ([]string, error) { return nil, errors.New("none") },
	}
	var mu sync.Mutex
	var launched [][]string
	s.Tunnels = &wayfinder.Opener{
		Run:   func(context.Context, string, []string) (string, error) { return wfList, nil },
		Reach: func(string) (int, bool) { return 0, false },
		Poll:  10 * time.Millisecond, Timeout: time.Minute,
		Launch: func(node string, args []string) (wayfinder.Proc, error) {
			mu.Lock()
			launched = append(launched, args)
			mu.Unlock()
			return stillOpen{}, nil
		},
	}
	h := s.Handler()
	body, _ := json.Marshal(map[string]string{"folder": folder})
	if rec := request(h, http.MethodPost, Prefix+"kubeconfig-folder", string(body), jsonHdr); rec.Code != http.StatusOK {
		t.Fatalf("folder: %d %s", rec.Code, rec.Body)
	}

	// Wayfinder not found yet.
	rec := request(h, http.MethodPost, Prefix+"wayfinder/tunnel", `{"context":"helios-001--workload-dev-dev-eks"}`, jsonHdr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "could not find Wayfinder") {
		t.Fatalf("not found: %d %s", rec.Code, rec.Body)
	}
	// Save its path on the page.
	pb, _ := json.Marshal(map[string]string{"script": script})
	rec = request(h, http.MethodPost, Prefix+"wayfinder/program", string(pb), jsonHdr)
	var ws WayfinderStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &ws) != nil || ws.Program == nil || ws.Program.Home != wfHome {
		t.Fatalf("program: %d %s", rec.Code, rec.Body)
	}

	// A cluster that is not Wayfinder's.
	rec = request(h, http.MethodPost, Prefix+"wayfinder/tunnel", `{"context":"mine"}`, jsonHdr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not one of Wayfinder's clusters") {
		t.Fatalf("mine: %d %s", rec.Code, rec.Body)
	}
	// Production without a reason: asked for one, nothing started.
	rec = request(h, http.MethodPost, Prefix+"wayfinder/tunnel", `{"context":"helios-001--workload-prod-prod-eks"}`, jsonHdr)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"needsReason":true`) {
		t.Fatalf("prod: %d %s", rec.Code, rec.Body)
	}
	// Non-production opens at once; production with its reason.
	rec = request(h, http.MethodPost, Prefix+"wayfinder/tunnel", `{"context":"helios-001--workload-dev-dev-eks"}`, jsonHdr)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"opening"`) {
		t.Fatalf("dev: %d %s", rec.Code, rec.Body)
	}
	rec = request(h, http.MethodPost, Prefix+"wayfinder/tunnel", `{"context":"helios-001--workload-prod-prod-eks","reason":"CHG-42"}`, jsonHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("prod with reason: %d %s", rec.Code, rec.Body)
	}
	mu.Lock()
	if len(launched) != 2 || strings.Join(launched[0][3:], " ") != "kube workload-dev dev-eks --pause" ||
		strings.Join(launched[1][3:], " ") != "kube workload-prod prod-eks --pause --reason CHG-42" || launched[1][2] != wfHome {
		t.Fatalf("launched %q", launched)
	}
	mu.Unlock()

	// The folder page shows the job and that the cluster is behind a local tunnel.
	rec = request(h, http.MethodGet, Prefix+"kubeconfig-folder", "", nil)
	var st FolderStatus
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	c := st.Clusters["helios-001--workload-dev-dev-eks"]
	if !c.Local || c.Tunnel == nil || c.Tunnel.State != "opening" {
		t.Fatalf("folder cluster: %+v", c)
	}
	rec = request(h, http.MethodGet, Prefix+"wayfinder/tunnel?context=helios-001--workload-dev-dev-eks", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"account":"workload-dev"`) {
		t.Fatalf("job: %d %s", rec.Code, rec.Body)
	}
}
