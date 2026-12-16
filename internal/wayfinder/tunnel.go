package wayfinder

import (
	"context"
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
)

// Job is one request to open a cluster's tunnel through Wayfinder.
type Job struct {
	// Context is the cluster's name in K-Vista.
	Context string `json:"context"`
	// State is opening, ready or failed.
	State   string    `json:"state"`
	Message string    `json:"message,omitempty"`
	Target  Target    `json:"target"`
	Started time.Time `json:"started"`
	// Port is the local port the tunnel listens on, once ready.
	Port int `json:"port,omitempty"`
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
	// PortOpen reports whether something answers on 127.0.0.1:port.
	PortOpen func(port int) bool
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
	return &Opener{Launch: launchWindow, Run: runCommand, PortOpen: portOpen}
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
	o.mu.Unlock()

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
		// listens (on another port when the usual one is taken), so wait
		// for a new file whose port answers.
		if mt := modTime(file); !mt.IsZero() && !mt.Equal(before) {
			if port := localPort(file); port > 0 && o.PortOpen(port) {
				set("ready", "", port)
				return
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
	ctxName := cfg.CurrentContext
	c := cfg.Contexts[ctxName]
	if c == nil {
		for _, x := range cfg.Contexts {
			c = x
			break
		}
	}
	if c == nil || cfg.Clusters[c.Cluster] == nil {
		return 0
	}
	u, err := url.Parse(cfg.Clusters[c.Cluster].Server)
	if err != nil {
		return 0
	}
	h := u.Hostname()
	if h != "localhost" && !(net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback()) {
		return 0
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		return 0
	}
	return p
}

func portOpen(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 800*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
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
