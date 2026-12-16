package wayfinder

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// What `node wayfinder.cjs list` prints (Wayfinder 0.46.0).
const listOut = `workload-dev  (client helios-001, 111111111111, eu-central-1, dev)
  EC2
    bastion-dev              gspp-dev-bastion
  EKS
    gspp-euc1-dev-share1-eks-cluster cluster gspp-euc1-dev-share1-eks-cluster, ssm-forward

workload-prod  (client helios-001, 222222222222, eu-central-1, PROD)
  EKS
    gspp-euc1-prod-eks       cluster gspp-euc1-prod-eks, ssm-forward
  RDS
    orders-db                db.example:5432, ssm-forward

sandbox  (client acme corp, Azure subscription 00000000-0000-0000-0000-000000000000, no env)
  AKS
    aks-1                    cluster aks-1 (group rg)
`

func TestParseList(t *testing.T) {
	got := ParseList(strings.ReplaceAll(listOut, "\n", "\r\n"))
	want := []Target{
		{Client: "helios-001", Account: "workload-dev", Resource: "gspp-euc1-dev-share1-eks-cluster", Type: "eks", Env: "dev"},
		{Client: "helios-001", Account: "workload-prod", Resource: "gspp-euc1-prod-eks", Type: "eks", Prod: true},
		{Client: "acme corp", Account: "sandbox", Resource: "aks-1", Type: "aks"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestMatch(t *testing.T) {
	ts := ParseList(listOut)
	if m := Match(ts, "helios-001--workload-prod-gspp-euc1-prod-eks.yaml"); m == nil || m.Account != "workload-prod" || !m.Prod {
		t.Fatalf("prod match: %+v", m)
	}
	if m := Match(ts, "acme_corp--sandbox-aks-1.yaml"); m == nil || m.Resource != "aks-1" {
		t.Fatalf("unsafe client name: %+v", m)
	}
	if m := Match(ts, "helios-001--workload-prod-orders-db.yaml"); m != nil {
		t.Fatalf("a database is not a cluster: %+v", m)
	}
	if m := Match(ts, "my-own.yaml"); m != nil {
		t.Fatalf("unrelated file matched: %+v", m)
	}
}

func TestParseUIArgs(t *testing.T) {
	abs := filepath.Join(string(filepath.Separator)+"opt", "wf", "wayfinder.cjs")
	node := filepath.Join(string(filepath.Separator)+"usr", "bin", "node")
	n, s, h := parseUIArgs([]string{node, abs, "--home", "/h/.wayfinder", "ui", "--detached"})
	if n != node || s != abs || h != "/h/.wayfinder" {
		t.Fatalf("background UI: %q %q %q", n, s, h)
	}
	// Started as `node wayfinder.cjs ui` from its folder: the relative path
	// cannot be used, and a bare "node" leaves the lookup to PATH.
	n, s, h = parseUIArgs([]string{"node", "wayfinder.cjs", "ui"})
	if n != "" || s != "" || h != "" {
		t.Fatalf("relative: %q %q %q", n, s, h)
	}
}

func fakeEnv(home string, cmdline []string) Env {
	return Env{
		Getenv:   func(string) string { return "" },
		UserHome: func() (string, error) { return home, nil },
		LookPath: func(string) (string, error) { return "/usr/bin/node", nil },
		Cmdline: func(pid int) ([]string, error) {
			if pid != 4242 || cmdline == nil {
				return nil, errors.New("no such process")
			}
			return cmdline, nil
		},
	}
}

func TestFind(t *testing.T) {
	user := t.TempDir()
	wfHome := filepath.Join(user, ".wayfinder")
	kubeDir := filepath.Join(wfHome, "kubeconfigs")
	for _, d := range []string{kubeDir, filepath.Join(wfHome, "clients"), filepath.Join(wfHome, "state")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(user, "tools", "wayfinder", "wayfinder.cjs")
	_ = os.MkdirAll(filepath.Dir(script), 0o700)
	if err := os.WriteFile(script, []byte("// wayfinder"), 0o600); err != nil {
		t.Fatal(err)
	}
	kv := filepath.Join(user, ".kvista")

	// Nothing running, nothing saved.
	if _, err := Find(kv, kubeDir, fakeEnv(user, nil)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}

	// The running background UI gives node, the script and its folder.
	_ = os.WriteFile(filepath.Join(wfHome, "state", "ui.json"), []byte(`{"pid":4242,"port":7300}`), 0o600)
	node := filepath.Join(user, "node", "node.exe")
	p, err := Find(kv, kubeDir, fakeEnv(user, []string{node, script, "--home", wfHome, "ui", "--detached"}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Script != script || p.Node != node || p.Home != wfHome || p.Source != "running" {
		t.Fatalf("running: %+v", p)
	}

	// A saved path wins; node then still comes from the running UI.
	if _, err := SaveSetting(kv, `"`+script+`"`); err != nil {
		t.Fatal(err)
	}
	p, err = Find(kv, kubeDir, fakeEnv(user, []string{"node", "wayfinder.cjs", "ui"}))
	if err != nil {
		t.Fatal(err)
	}
	if p.Script != script || p.Source != "saved" || p.Node != "/usr/bin/node" || p.Home != wfHome {
		t.Fatalf("saved: %+v", p)
	}

	// A wrong path is refused when saving.
	if _, err := SaveSetting(kv, filepath.Dir(script)); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("folder accepted: %v", err)
	}
	if _, err := SaveSetting(kv, ""); err != nil || LoadSetting(kv) != "" {
		t.Fatalf("forget: %v", err)
	}
}

func TestCleanReason(t *testing.T) {
	if got := CleanReason("  CHG-123\r\n fix\tpods  "); got != "CHG-123 fix pods" {
		t.Fatalf("%q", got)
	}
	if got := CleanReason(strings.Repeat("x", 300)); len(got) != 200 {
		t.Fatalf("len %d", len(got))
	}
}

type fakeProc struct{ done atomic.Bool }

func (p *fakeProc) Exited() bool { return p.done.Load() }

const tunnelKubeconfig = `apiVersion: v1
kind: Config
current-context: workload-dev-c
clusters:
- name: workload-dev-c
  cluster: {server: "https://localhost:%PORT%", tls-server-name: x.eks.amazonaws.com}
contexts:
- name: workload-dev-c
  context: {cluster: workload-dev-c, user: u}
users:
- name: u
  user: {token: t}
`

func writeKC(t *testing.T, file, port string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(tunnelKubeconfig, "%PORT%", port)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenerStartAndReady(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "helios-001--workload-dev-c.yaml")
	writeKC(t, file, "16443")
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(file, old, old)

	var mu sync.Mutex
	var gotArgs, pins []string
	proc := &fakeProc{}
	o := &Opener{
		Poll:    10 * time.Millisecond,
		Timeout: 5 * time.Second,
		// 16443 is held by another cluster's tunnel: it answers, but not
		// for this cluster, so only 50123 counts.
		Reach: func(f string) (int, bool) { p := localPort(f); return p, p == 50123 },
		Pin: func(f string, port int) {
			mu.Lock()
			pins = append(pins, fmt.Sprintf("%s:%d", filepath.Base(f), port))
			mu.Unlock()
		},
		Launch: func(node string, args []string) (Proc, error) {
			mu.Lock()
			gotArgs = append([]string{node}, args...)
			mu.Unlock()
			go func() {
				time.Sleep(30 * time.Millisecond)
				writeKC(t, file, "16443") // the window signed in: Wayfinder rewrote every file at 16443
				time.Sleep(60 * time.Millisecond)
				writeKC(t, file, "50123") // then its tunnel listened on another port
			}()
			return proc, nil
		},
	}
	p := &Program{Node: "node", Script: "/wf/wayfinder.cjs", Home: "/h/.wayfinder"}
	tg := Target{Client: "helios-001", Account: "workload-dev", Resource: "c", Type: "eks"}
	j, err := o.Start(p, tg, "helios-001--workload-dev-c", file, "")
	if err != nil || j.State != "opening" {
		t.Fatalf("start: %+v %v", j, err)
	}
	// A second Open while it opens does not start another window.
	if j2, err := o.Start(p, tg, "helios-001--workload-dev-c", file, ""); err != nil || j2.State != "opening" {
		t.Fatalf("second start: %+v %v", j2, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		j = o.Job("helios-001--workload-dev-c")
		if j.State != "opening" || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if j.State != "ready" || j.Port != 50123 {
		t.Fatalf("job: %+v", j)
	}
	mu.Lock()
	want := "node /wf/wayfinder.cjs --home /h/.wayfinder kube workload-dev c --pause"
	if strings.Join(gotArgs, " ") != want {
		t.Fatalf("args %q", strings.Join(gotArgs, " "))
	}
	mu.Unlock()
	// The port is pinned while the window is open, and let go when it closes.
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(pins) == 1 })
	proc.done.Store(true)
	waitState(t, o, "helios-001--workload-dev-c", "closed", "window was closed")
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(pins, ",") != "helios-001--workload-dev-c.yaml:50123,helios-001--workload-dev-c.yaml:0" {
		t.Fatalf("pins %q", pins)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReachChecksTheCertificate: a port that answers for another cluster
// does not count as this cluster's tunnel.
func TestReachChecksTheCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	file := filepath.Join(t.TempDir(), "c.yaml")
	write := func(name string) {
		kc := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: https://localhost:%s
    tls-server-name: %s
    certificate-authority-data: %s
contexts:
- name: c
  context: {cluster: c, user: u}
current-context: c
users:
- name: u
  user: {token: x}
`, port, name, base64.StdEncoding.EncodeToString(ca))
		if err := os.WriteFile(file, []byte(kc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("example.com") // httptest's certificate is for example.com
	if p, ok := reach(file); !ok || strconv.Itoa(p) != port {
		t.Fatalf("own cluster: %d %v", p, ok)
	}
	write("BDEFC8.gr7.eu-central-1.eks.amazonaws.com")
	if _, ok := reach(file); ok {
		t.Fatal("another cluster's certificate counted as this cluster's tunnel")
	}
}

func TestOpenerProductionNeedsReason(t *testing.T) {
	var got []string
	o := &Opener{Poll: 10 * time.Millisecond, Timeout: 100 * time.Millisecond, Reach: func(string) (int, bool) { return 0, false },
		Launch: func(_ string, args []string) (Proc, error) { got = args; p := &fakeProc{}; return p, nil }}
	p := &Program{Node: "node", Script: "wf.cjs", Home: "h"}
	tg := Target{Client: "c", Account: "prod", Resource: "eks", Prod: true}
	if _, err := o.Start(p, tg, "x", filepath.Join(t.TempDir(), "x.yaml"), "  "); err == nil {
		t.Fatal("production without a reason was started")
	}
	if got != nil {
		t.Fatal("launched without a reason")
	}
	if _, err := o.Start(p, tg, "x", filepath.Join(t.TempDir(), "x.yaml"), "CHG-1 \n look at pods"); err != nil {
		t.Fatal(err)
	}
	if n := len(got); n < 2 || got[n-2] != "--reason" || got[n-1] != "CHG-1 look at pods" {
		t.Fatalf("args %q", got)
	}
}

func TestOpenerWindowClosedAndTimeout(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.yaml")
	proc := &fakeProc{}
	o := &Opener{Poll: 5 * time.Millisecond, Timeout: time.Second, Reach: func(string) (int, bool) { return 0, false },
		Launch: func(string, []string) (Proc, error) { return proc, nil }}
	p := &Program{Node: "node", Script: "wf.cjs", Home: "h"}
	if _, err := o.Start(p, Target{Account: "a", Resource: "r"}, "x", file, ""); err != nil {
		t.Fatal(err)
	}
	proc.done.Store(true)
	waitState(t, o, "x", "failed", "window closed")

	o.Timeout = 30 * time.Millisecond
	if _, err := o.Start(p, Target{Account: "a", Resource: "r"}, "y", file, ""); err != nil {
		t.Fatal(err)
	}
	proc.done.Store(false)
	waitState(t, o, "y", "failed", "No tunnel after")
}

func waitState(t *testing.T, o *Opener, name, state, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if j := o.Job(name); j != nil && j.State == state {
			if !strings.Contains(j.Message, msg) {
				t.Fatalf("message %q", j.Message)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never became %s: %+v", name, state, o.Job(name))
}

func TestNoWindowGivesCommandWithoutReason(t *testing.T) {
	o := &Opener{Launch: func(string, []string) (Proc, error) { return nil, &ErrNoWindow{} }}
	p := &Program{Node: "node", Script: "/my tools/wayfinder.cjs", Home: "/h"}
	_, err := o.Start(p, Target{Account: "prod", Resource: "eks", Prod: true}, "x", "/nope.yaml", "secret ticket")
	var nw *ErrNoWindow
	if !errors.As(err, &nw) {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), `"/my tools/wayfinder.cjs" --home /h kube prod eks`) {
		t.Fatalf("message %q", err.Error())
	}
}

func TestTargetsRunsList(t *testing.T) {
	var got []string
	o := &Opener{Run: func(_ context.Context, node string, args []string) (string, error) {
		got = append([]string{node}, args...)
		return listOut, nil
	}}
	ts, err := o.Targets(context.Background(), &Program{Node: "node", Script: "wf.cjs", Home: "h"})
	if err != nil || len(ts) != 3 {
		t.Fatalf("%v %+v", err, ts)
	}
	if strings.Join(got, " ") != "node wf.cjs --home h list" {
		t.Fatalf("%q", got)
	}
}
