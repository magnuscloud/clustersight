package setupapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/magnuscloud/k-vista/internal/kube"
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
