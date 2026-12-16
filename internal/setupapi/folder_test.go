package setupapi

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/signin"
)

const oneCluster = `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://127.0.0.1:1"}
contexts:
- name: c
  context: {cluster: c, user: u}
users:
- name: u
  user: {token: t}
`

func TestKubeconfigFolderEndpoints(t *testing.T) {
	t.Setenv(kube.FolderEnv, "")
	s := newService(t)
	h := s.Handler()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "acme--prod-eks.yaml"), []byte(oneCluster), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("hello: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := request(h, http.MethodGet, Prefix+"kubeconfig-folder", "", nil)
	var st FolderStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil || st.Folder != "" || !st.Editable {
		t.Fatalf("initial: %d %s", rec.Code, rec.Body)
	}

	// A path that does not exist is refused and nothing is saved.
	rec = request(h, http.MethodPost, Prefix+"kubeconfig-folder", `{"folder":"`+filepath.ToSlash(filepath.Join(folder, "nope"))+`"}`, jsonHdr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not exist") {
		t.Fatalf("missing folder: %d %s", rec.Code, rec.Body)
	}

	body, _ := json.Marshal(map[string]string{"folder": `"` + folder + `"`}) // quotes from "Copy as path"
	rec = request(h, http.MethodPost, Prefix+"kubeconfig-folder", string(body), jsonHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	st = FolderStatus{}
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.Folder != folder || st.Source != "saved" || len(st.Files) != 2 {
		t.Fatalf("saved status: %+v", st)
	}
	for _, f := range st.Files {
		switch f.Name {
		case "acme--prod-eks.yaml":
			if len(f.Contexts) != 1 || f.Contexts[0] != "acme--prod-eks" {
				t.Errorf("%+v", f)
			}
		case "notes.txt":
			if f.Skipped == "" {
				t.Errorf("notes.txt not skipped: %+v", f)
			}
		}
	}
	// Kept for the next start, and the contexts list has the cluster.
	if got := kube.LoadFolderSetting(s.Paths.Home); got != folder {
		t.Fatalf("setting = %q", got)
	}
	rec = request(h, http.MethodGet, Prefix+"contexts", "", nil)
	if !strings.Contains(rec.Body.String(), `"acme--prod-eks"`) || !strings.Contains(rec.Body.String(), `"source":"folder"`) {
		t.Fatalf("contexts: %s", rec.Body)
	}

	// Only the folder's clusters: AWS setup's saved list is left out.
	rec = request(h, http.MethodGet, Prefix+"aws/clusters", "", nil)
	var cl ClusterList
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &cl) != nil || cl.Folder != folder || len(cl.Saved) != 0 {
		t.Fatalf("aws clusters with a folder: %d %s", rec.Code, rec.Body)
	}

	// Clearing forgets it.
	rec = request(h, http.MethodPost, Prefix+"kubeconfig-folder", `{"folder":""}`, jsonHdr)
	if rec.Code != http.StatusOK || kube.LoadFolderSetting(s.Paths.Home) != "" {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}

	// Set by flag: shown, not editable.
	s.Conn.SetFolder(folder, "flag")
	rec = request(h, http.MethodPost, Prefix+"kubeconfig-folder", `{"folder":""}`, jsonHdr)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "--kubeconfig-dir") {
		t.Fatalf("flag: %d %s", rec.Code, rec.Body)
	}
}

// A folder of two AWS clusters (one SSO sign-in still valid, one with no
// sign-in saved) and one with a fixed token: the folder page says how each
// signs in and, for SSO, until when, and starts background checks.
func TestKubeconfigFolderSignin(t *testing.T) {
	t.Setenv(kube.FolderEnv, "")
	s := newService(t)
	home := t.TempDir()
	s.SigninEnv = &signin.Env{Home: home, Getenv: func(string) string { return "" }}
	write := func(p, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".aws", "config"), "[profile acme]\nsso_session = acme\n[sso-session acme]\nsso_start_url = https://acme.awsapps.com/start\n[profile beta]\nsso_session = beta\n[sso-session beta]\nsso_start_url = https://beta.awsapps.com/start\n")
	sum := sha1.Sum([]byte("acme"))
	write(filepath.Join(home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json"),
		`{"startUrl":"https://acme.awsapps.com/start","accessToken":"SECRET-TOKEN","expiresAt":"2030-01-02T03:04:05Z"}`)
	eks := func(profile string) string {
		return `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://127.0.0.1:1"}
contexts:
- name: c
  context: {cluster: c, user: u}
users:
- name: u
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: aws
      args: [eks, get-token, --cluster-name, c]
      env:
      - {name: AWS_PROFILE, value: ` + profile + `}
`
	}
	folder := t.TempDir()
	write(filepath.Join(folder, "acme--prod.yaml"), eks("acme"))
	write(filepath.Join(folder, "beta--dev.yaml"), eks("beta"))
	write(filepath.Join(folder, "lab.yaml"), oneCluster)
	s.Conn.SetFolder(folder, "saved")

	rec := request(s.Handler(), http.MethodGet, Prefix+"kubeconfig-folder", "", nil)
	if strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatalf("a token leaked: %s", rec.Body)
	}
	var st FolderStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	acme, beta, lab := st.Clusters["acme--prod"], st.Clusters["beta--dev"], st.Clusters["lab"]
	if acme.Signin.Method != signin.AWSSSO || acme.Signin.Profile != "acme" || acme.Signin.ValidUntil == nil ||
		!acme.Signin.ValidUntil.Equal(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("acme: %+v", acme.Signin)
	}
	if beta.Signin.Method != signin.AWSSSO || !beta.Signin.NotSignedIn || beta.Signin.ValidUntil != nil {
		t.Errorf("beta: %+v", beta.Signin)
	}
	if lab.Signin.Method != signin.Token {
		t.Errorf("lab: %+v", lab.Signin)
	}
	// Each cluster without a result is checked in the background, and the
	// reply already shows the checks running.
	for name, c := range st.Clusters {
		if c.Check == nil {
			t.Errorf("%s: no check started", name)
		}
	}
}
