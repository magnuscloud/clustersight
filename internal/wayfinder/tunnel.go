package wayfinder

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/magnuscloud/k-vista/internal/kube"
)

// Job is one request to open a cluster's tunnel through Wayfinder.
type Job struct {
	// Context is the cluster's name in K-Vista.
	Context string `json:"context"`
	// State is opening, ready, failed or closed (its window was closed
	// after the tunnel opened).
	State   string    `json:"state"`
	Message string    `json:"message,omitempty"`
	Target  Target    `json:"target"`
	Started time.Time `json:"started"`
	// Port is the local port the tunnel listens on, once ready.
	Port int `json:"port,omitempty"`
	// ReadyAt is when the tunnel answered.
	ReadyAt time.Time `json:"readyAt,omitempty"`
}

// Proc is the Wayfinder process a job started.
type Proc interface {
	// Exited reports whether the process (and so its window) has ended.
	Exited() bool
}

// ErrNoWindow means this system cannot open a Wayfinder window for the
// person to see; Command says what to run instead.
type ErrNoWindow struct{ Command string }

func (e *ErrNoWindow) Error() string {
	return "K-Vista can open a Wayfinder window only on Windows. Run this in a terminal, keep it open, then choose Open again: " + e.Command
}

// Opener runs `wayfinder kube` for one cluster at a time and watches for its
// tunnel.
type Opener struct {
	// Launch starts node with args in a new, visible terminal window.
	Launch func(node string, args []string) (Proc, error)
	// Run runs a command and returns what it printed (for `list`).
	Run func(ctx context.Context, node string, args []string) (string, error)
	// Reach reports the local port in the kubeconfig file and whether this
	// cluster answers there: the port may answer for another cluster
	// (Wayfinder writes port 16443 into every tunnel cluster's file), so
	// the answer must carry this cluster's own certificate.
	Reach func(file string) (port int, ok bool)
	// Pin makes K-Vista use port for the file's tunnel clusters whatever
	// port the file names, or stops that when port is 0. Wayfinder rewrites
	// every tunnel cluster's file with port 16443 after each sign-in, while
	// the tunnels opened earlier still listen on their own ports.
	Pin func(file string, port int)
	// Timeout is how long to wait for the tunnel (default 5 minutes: the
	// window may first sign in or ask for something).
	Timeout time.Duration
	// Poll is how often to look (default 1 second).
	Poll time.Duration

	mu   sync.Mutex
	jobs map[string]*Job
}

// NewOpener returns an Opener that opens real windows.
func NewOpener() *Opener {
	return &Opener{Launch: launchWindow, Run: runCommand, Reach: reach, Pin: kube.SetTunnelPort}
}

// Targets lists the Kubernetes clusters in Wayfinder's client files, as
// `node wayfinder.cjs list` prints them. It only reads.
func (o *Opener) Targets(ctx context.Context, p *Program) ([]Target, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := o.Run(ctx, p.Node, []string{p.Script, "--home", p.Home, "list"})
	if err != nil {
		return nil, fmt.Errorf("could not list Wayfinder's clusters (node %s list): %v", p.Script, err)
	}
	return ParseList(out), nil
}

// Job returns the last job for a context, or nil.
func (o *Opener) Job(contextName string) *Job {
	o.mu.Lock()
	defer o.mu.Unlock()
	if j := o.jobs[contextName]; j != nil {
		c := *j
		return &c
	}
	return nil
}

// Jobs returns every job, by context.
func (o *Opener) Jobs() map[string]Job {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make(map[string]Job, len(o.jobs))
	for k, v := range o.jobs {
		out[k] = *v
	}
	return out
}

// Forget drops a context's job (after K-Vista connected to it).
func (o *Opener) Forget(contextName string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.jobs, contextName)
}

// CommandArgs are wayfinder.cjs's arguments to open a cluster's tunnel.
// --pause keeps the window open on failure so the person can read why.
func CommandArgs(p *Program, t Target, reason string) []string {
	args := []string{p.Script, "--home", p.Home, "kube", t.Account, t.Resource, "--pause"}
	if reason != "" {
		args = append(args, "--reason", reason)
	}
	return args
}

// Start asks Wayfinder to open the tunnel of target, whose kubeconfig file
// is file and whose name in K-Vista is contextName, and watches in the
// background until the tunnel answers. reason is required for production.
// A job already opening for the context is returned as it is.
func (o *Opener) Start(p *Program, t Target, contextName, file, reason string) (*Job, error) {
	reason = CleanReason(reason)
	if t.Prod && reason == "" {
		return nil, errors.New("a reason is required for production")
	}
	o.mu.Lock()
	if o.jobs == nil {
		o.jobs = map[string]*Job{}
	}
	if j := o.jobs[contextName]; j != nil && j.State == "opening" {
		c := *j
		o.mu.Unlock()
		return &c, nil
	}
	ready := o.jobs[contextName]
	o.mu.Unlock()
	// A tunnel opened earlier whose window is still open and whose cluster
	// still answers needs no second window.
	if ready != nil && ready.State == "ready" && o.Reach != nil {
		if _, ok := o.Reach(file); ok {
			o.mu.Lock()
			c := *ready
			o.mu.Unlock()
			return &c, nil
		}
	}

	before := modTime(file)
	started := time.Now()
	proc, err := o.Launch(p.Node, CommandArgs(p, t, reason))
	if err != nil {
		var nw *ErrNoWindow
		if errors.As(err, &nw) {
			// Never show the reason in the command to copy.
			nw.Command = commandLine(p.Node, CommandArgs(p, t, ""))
		}
		return nil, err
	}
	j := &Job{Context: contextName, State: "opening", Target: t, Started: started}
	o.mu.Lock()
	o.jobs[contextName] = j
	c := *j
	o.mu.Unlock()
	go o.watch(j, proc, file, before)
	return &c, nil
}

func (o *Opener) watch(j *Job, proc Proc, file string, before time.Time) {
	timeout, poll := o.Timeout, o.Poll
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if poll <= 0 {
		poll = time.Second
	}
	deadline := time.Now().Add(timeout)
	set := func(state, msg string, port int) {
		o.mu.Lock()
		j.State, j.Message, j.Port = state, msg, port
		o.mu.Unlock()
	}
	for {
		// Wayfinder rewrites the cluster's kubeconfig once its tunnel
		// listens (on another port when 16443 is taken). It also rewrites
		// it at 16443 when the window signs in, so a new file is not
		// enough: wait until this cluster itself answers on its port.
		if mt := modTime(file); !mt.IsZero() && !mt.Equal(before) {
			if port, ok := o.Reach(file); ok {
				set("ready", "", port)
				o.mu.Lock()
				j.ReadyAt = time.Now()
				o.mu.Unlock()
				break
			}
		}
		if proc.Exited() {
			set("failed", "The Wayfinder window closed before the tunnel opened. Choose Open to try again.", 0)
			return
		}
		if time.Now().After(deadline) {
			set("failed", fmt.Sprintf("No tunnel after %s. Look at the Wayfinder window for what it needs or why it stopped, then choose Open again.", timeout.Round(time.Second)), 0)
			return
		}
		time.Sleep(poll)
	}
	// Keep the tunnel's port for as long as its window is open.
	o.mu.Lock()
	port := j.Port
	o.mu.Unlock()
	if o.Pin != nil {
		o.Pin(file, port)
	}
	for !proc.Exited() {
		time.Sleep(poll)
	}
	o.mu.Lock()
	latest := o.jobs[j.Context] == j
	o.mu.Unlock()
	if o.Pin != nil && latest { // a newer window for this cluster keeps its own port
		o.Pin(file, 0)
	}
	o.mu.Lock()
	if j.State == "ready" {
		j.State, j.Message = "closed", "The Wayfinder window was closed, so this cluster's tunnel is closed."
	}
	o.mu.Unlock()
}

func modTime(file string) time.Time {
	fi, err := os.Stat(file)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// localPort is the 127.0.0.1 port of the file's current cluster, or 0.
func localPort(file string) int {
	cfg, err := clientcmd.LoadFromFile(file)
	if err != nil {
		return 0
	}
	cl := currentCluster(cfg)
	if cl == nil {
		return 0
	}
	u, err := url.Parse(cl.Server)
	if err != nil || !kube.IsLoopback(cl.Server) {
		return 0
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		return 0
	}
	return p
}

// currentCluster is the cluster of the file's current context, or of its
// only context.
func currentCluster(cfg *clientcmdapi.Config) *clientcmdapi.Cluster {
	c := cfg.Contexts[cfg.CurrentContext]
	if c == nil {
		for _, x := range cfg.Contexts {
			c = x
			break
		}
	}
	if c == nil {
		return nil
	}
	return cfg.Clusters[c.Cluster]
}

// reach dials the file's local tunnel port and checks, with TLS, that the
// cluster named in the file answers there: its certificate must be valid
// for the file's tls-server-name (or server host) under the file's CA.
func reach(file string) (int, bool) {
	port := localPort(file)
	if port == 0 {
		return 0, false
	}
	cfg, err := clientcmd.LoadFromFile(file)
	if err != nil {
		return port, false
	}
	cl := currentCluster(cfg)
	if cl == nil {
		return port, false
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if cl.InsecureSkipTLSVerify {
		tc.InsecureSkipVerify = true
	} else {
		ca := cl.CertificateAuthorityData
		if len(ca) == 0 && cl.CertificateAuthority != "" {
			ca, _ = os.ReadFile(cl.CertificateAuthority)
		}
		if len(ca) > 0 {
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM(ca)
			tc.RootCAs = pool
		}
		tc.ServerName = cl.TLSServerName
		if tc.ServerName == "" {
			if u, err := url.Parse(cl.Server); err == nil {
				tc.ServerName = u.Hostname()
			}
		}
	}
	d := &net.Dialer{Timeout: 3 * time.Second}
	host := "127.0.0.1"
	if u, err := url.Parse(cl.Server); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	c, err := tls.DialWithDialer(d, "tcp", net.JoinHostPort(host, strconv.Itoa(port)), tc)
	if err != nil {
		return port, false
	}
	_ = c.Close()
	return port, true
}

func runCommand(ctx context.Context, node string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, node, args...)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", errors.New(strings.TrimSpace(firstLine(string(ee.Stderr))))
		}
		return "", err
	}
	return string(out), nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}

// commandLine shows a command for a person to copy.
func commandLine(node string, args []string) string {
	q := func(s string) string {
		if s == "" || strings.ContainsAny(s, " \t\"'") {
			return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
		}
		return s
	}
	parts := []string{q(node)}
	for _, a := range args {
		parts = append(parts, q(a))
	}
	return strings.Join(parts, " ")
}
