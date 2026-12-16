package kube

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// A kubeconfig folder is a folder of kubeconfig files, one or more clusters
// per file, such as the one Wayfinder writes (~/.wayfinder/kubeconfigs).
// While one is set, K-Vista uses only the clusters in it: every file is
// merged in memory, and the person's own kubeconfig is left out. The files
// are only ever read.

// FolderEnv names a kubeconfig folder, like the --kubeconfig-dir flag.
const FolderEnv = "KVISTA_KUBECONFIG_DIR"

// folderSettingFile is where the UI keeps the chosen folder, in K-Vista's
// home folder.
const folderSettingFile = "kubeconfig-folder.json"

// maxKubeconfigSize skips anything too big to be a kubeconfig.
const maxKubeconfigSize = 4 << 20

// FolderFile is one file found in a kubeconfig folder.
type FolderFile struct {
	Name string `json:"name"`
	// Contexts are the names K-Vista gives the file's contexts.
	Contexts []string `json:"contexts,omitempty"`
	// Skipped says why the file is not used ("" when it is).
	Skipped string `json:"skipped,omitempty"`
}

// Folder is a kubeconfig folder after loading.
type Folder struct {
	Dir    string       `json:"dir"`
	Files  []FolderFile `json:"files"`
	Config *clientcmdapi.Config
	// Origin maps each context name K-Vista uses to its file name.
	Origin map[string]string `json:"-"`
	// Original maps each context name K-Vista uses to the name it has in
	// its file.
	Original map[string]string `json:"-"`
}

// LoadFolder reads every kubeconfig file directly in dir (not in its
// subfolders). Context, cluster and user names are made unique: a file with
// one context gives it the file's name (acme--prod-eks.yaml gives
// "acme--prod-eks"), a file with several gives "file/context". taken holds
// names already in use, which are never reused (nil for none). Files that are not kubeconfigs are skipped with a reason.
func LoadFolder(dir string, taken map[string]bool) (*Folder, error) {
	dir = ExpandPath(dir)
	fi, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("kubeconfig folder %s does not exist", dir)
		}
		return nil, fmt.Errorf("kubeconfig folder %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is a file, not a folder (use --kubeconfig for a single file)", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading kubeconfig folder %s: %w", dir, err)
	}
	used := map[string]bool{}
	for n := range taken {
		used[n] = true
	}
	f := &Folder{Dir: dir, Config: clientcmdapi.NewConfig(), Origin: map[string]string{}, Original: map[string]string{}}
	for _, e := range entries { // ReadDir sorts by name
		name := e.Name()
		if e.IsDir() || ignoredFile(name) {
			continue
		}
		ff := FolderFile{Name: name}
		cfg, why := readKubeconfig(filepath.Join(dir, name), e)
		if why != "" {
			ff.Skipped = why
			f.Files = append(f.Files, ff)
			continue
		}
		if p, ok := tunnelPorts.Load(filepath.Clean(filepath.Join(dir, name))); ok {
			pinPort(cfg, p.(int))
		}
		ff.Contexts = f.add(name, cfg, used)
		f.Files = append(f.Files, ff)
	}
	return f, nil
}

// ignoredFile is a hidden, temporary or backup file.
func ignoredFile(name string) bool {
	l := strings.ToLower(name)
	if strings.HasPrefix(l, ".") || strings.HasSuffix(l, "~") {
		return true
	}
	for _, ext := range []string{".tmp", ".bak", ".swp", ".lock", ".orig"} {
		if strings.HasSuffix(l, ext) {
			return true
		}
	}
	return false
}

// readKubeconfig loads one file, or says why it is not a usable kubeconfig.
func readKubeconfig(path string, e fs.DirEntry) (*clientcmdapi.Config, string) {
	info, err := e.Info()
	if err != nil {
		return nil, "cannot read: " + err.Error()
	}
	if !info.Mode().IsRegular() {
		// A symlink is fine when it points at a file.
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return nil, "not a regular file"
		}
		info = st
	}
	if info.Size() > maxKubeconfigSize {
		return nil, "too large to be a kubeconfig"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "cannot read: " + err.Error()
	}
	cfg, err := clientcmd.Load(data)
	if err != nil {
		return nil, "not a kubeconfig"
	}
	if len(cfg.Contexts) == 0 {
		return nil, "no contexts in it"
	}
	// Relative certificate and command paths are relative to the file.
	for _, c := range cfg.Clusters {
		c.LocationOfOrigin = path
	}
	for _, a := range cfg.AuthInfos {
		a.LocationOfOrigin = path
	}
	if err := clientcmd.ResolveLocalPaths(cfg); err != nil {
		return nil, "cannot resolve its paths: " + err.Error()
	}
	return cfg, ""
}

// tunnelPorts holds, by kubeconfig file path, the port of a tunnel K-Vista
// had Wayfinder open and whose window is still open.
var tunnelPorts sync.Map

// SetTunnelPort makes K-Vista reach the tunnel clusters of one folder file
// (those whose server is on this machine) on port, whatever port the file
// names; port 0 stops that. Wayfinder rewrites every tunnel cluster's file
// with port 16443 after each sign-in, while tunnels opened earlier still
// listen on their own ports. Only K-Vista's copy in memory changes: the
// file is never written.
func SetTunnelPort(file string, port int) {
	file = filepath.Clean(file)
	if port <= 0 {
		tunnelPorts.Delete(file)
		return
	}
	tunnelPorts.Store(file, port)
}

// pinPort points cfg's local tunnel clusters at port, keeping each one's
// tls-server-name (so the certificate is still checked).
func pinPort(cfg *clientcmdapi.Config, port int) {
	for _, c := range cfg.Clusters {
		if !isLoopback(c.Server) {
			continue
		}
		u, err := url.Parse(c.Server)
		if err != nil {
			continue
		}
		u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
		c.Server = u.String()
	}
}

var kubeconfigExt = regexp.MustCompile(`(?i)\.(ya?ml|json|conf|config|kubeconfig|kcfg)$`)

// add merges one file's contexts under unique names and returns them.
func (f *Folder) add(file string, cfg *clientcmdapi.Config, used map[string]bool) []string {
	stem := kubeconfigExt.ReplaceAllString(file, "")
	if stem == "" {
		stem = file
	}
	// Clusters and users keep their own names behind the file's, which is
	// unique in the folder.
	cluster := func(n string) string { return file + "/" + n }
	user := func(n string) string { return file + "/user/" + n }
	for n, c := range cfg.Clusters {
		f.Config.Clusters[cluster(n)] = c
	}
	for n, a := range cfg.AuthInfos {
		f.Config.AuthInfos[user(n)] = a
	}
	names := make([]string, 0, len(cfg.Contexts))
	for n := range cfg.Contexts {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, 0, len(names))
	for _, orig := range names {
		want := stem
		if len(names) > 1 {
			want = stem + "/" + orig
		}
		name := unique(want, used)
		c := cfg.Contexts[orig].DeepCopy()
		c.LocationOfOrigin = ""
		if c.Cluster != "" {
			c.Cluster = cluster(c.Cluster)
		}
		if c.AuthInfo != "" {
			c.AuthInfo = user(c.AuthInfo)
		}
		f.Config.Contexts[name] = c
		f.Origin[name] = file
		f.Original[name] = orig
		used[name] = true
		out = append(out, name)
	}
	return out
}

func unique(want string, used map[string]bool) string {
	if !used[want] {
		return want
	}
	for i := 2; ; i++ {
		n := want + "-" + strconv.Itoa(i)
		if !used[n] {
			return n
		}
	}
}

// mergeFolder adds the folder's contexts, clusters and users to base (an
// empty config when the folder is used alone). When base has no current
// context, the folder's first context becomes current,
// so K-Vista connects to something on start.
func mergeFolder(base *clientcmdapi.Config, f *Folder) *clientcmdapi.Config {
	out := base.DeepCopy()
	if out == nil {
		out = clientcmdapi.NewConfig()
	}
	for n, c := range f.Config.Clusters {
		out.Clusters[n] = c
	}
	for n, a := range f.Config.AuthInfos {
		out.AuthInfos[n] = a
	}
	first := ""
	for n, c := range f.Config.Contexts {
		out.Contexts[n] = c
		if first == "" || n < first {
			first = n
		}
	}
	if _, ok := out.Contexts[out.CurrentContext]; !ok || out.CurrentContext == "" {
		out.CurrentContext = first
	}
	return out
}

// ExpandPath turns ~, $VAR and %VAR% in a folder path into real paths, and
// trims spaces and the quotes Windows' "Copy as path" adds.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && (p[0] == '"' && p[len(p)-1] == '"' || p[0] == '\'' && p[len(p)-1] == '\'') {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	p = winEnv.ReplaceAllStringFunc(p, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
	if runtime.GOOS != "windows" || strings.Contains(p, "$") {
		p = os.Expand(p, func(k string) string {
			if v, ok := os.LookupEnv(k); ok {
				return v
			}
			return "$" + k
		})
	}
	return filepath.Clean(p)
}

var winEnv = regexp.MustCompile(`%[A-Za-z_][A-Za-z0-9_()]*%`)

// FolderSetting is the kubeconfig folder chosen in the UI.
type FolderSetting struct {
	Folder string `json:"folder"`
}

// LoadFolderSetting reads the folder saved in K-Vista's home folder, or "".
func LoadFolderSetting(home string) string {
	data, err := os.ReadFile(filepath.Join(home, folderSettingFile))
	if err != nil {
		return ""
	}
	var s FolderSetting
	if json.Unmarshal(data, &s) != nil {
		return ""
	}
	return s.Folder
}

// SaveFolderSetting keeps the folder for the next start; "" forgets it.
func SaveFolderSetting(home, dir string) error {
	path := filepath.Join(home, folderSettingFile)
	if dir == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(FolderSetting{Folder: dir}, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ResolveFolder picks the kubeconfig folder: the --kubeconfig-dir flag,
// then $KVISTA_KUBECONFIG_DIR, then the one saved in the UI. source says
// which ("flag", "env", "saved" or "").
func ResolveFolder(flag, home string) (dir, source string) {
	if flag != "" {
		return flag, "flag"
	}
	if v := os.Getenv(FolderEnv); v != "" {
		return v, "env"
	}
	if home != "" {
		if v := LoadFolderSetting(home); v != "" {
			return v, "saved"
		}
	}
	return "", ""
}

// WayfinderKubeconfigs is the folder Wayfinder writes its kubeconfigs to,
// when it exists on this machine, or "".
func WayfinderKubeconfigs() string {
	var dirs []string
	if h := os.Getenv("WAYFINDER_HOME"); h != "" {
		dirs = append(dirs, filepath.Join(h, "kubeconfigs"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".wayfinder", "kubeconfigs"))
	}
	for _, d := range dirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return d
		}
	}
	return ""
}
