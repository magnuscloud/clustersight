// Package wayfinder lets K-Vista ask Wayfinder to open the SSM tunnel of one
// cluster from a kubeconfig folder that Wayfinder wrote.
//
// Wayfinder (a separate tool) writes one kubeconfig per cluster to
// ~/.wayfinder/kubeconfigs. A private EKS cluster there points at a port on
// 127.0.0.1 that answers only while Wayfinder holds that cluster's SSM
// session open, which `node wayfinder.cjs kube <account> <resource>` does in
// a terminal window until the window is closed. K-Vista runs exactly that
// command, in a new window, for the one cluster the person picks: Wayfinder
// itself signs in, asks for a reason on production accounts (K-Vista passes
// the person's own reason with Wayfinder's --reason option), writes its audit
// log and shows the session under Active sessions. K-Vista never opens the
// tunnel itself and never writes to Wayfinder's folder.
package wayfinder

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// ProgramEnv names wayfinder.cjs, like the path saved on the folder page.
const ProgramEnv = "KVISTA_WAYFINDER"

// settingFile is where the folder page keeps wayfinder.cjs's path, in
// K-Vista's home folder.
const settingFile = "wayfinder.json"

// Program is how to run Wayfinder on this machine.
type Program struct {
	// Node is the Node.js program that runs Script.
	Node string `json:"node"`
	// Script is wayfinder.cjs.
	Script string `json:"script"`
	// Home is Wayfinder's folder (passed as --home).
	Home string `json:"home"`
	// Source says how Script was found: saved (on the folder page), env
	// ($KVISTA_WAYFINDER) or running (from the Wayfinder UI running now).
	Source string `json:"source"`
}

// ErrNotFound means K-Vista could not find wayfinder.cjs.
var ErrNotFound = errors.New("K-Vista could not find Wayfinder on this machine. Start the Wayfinder UI " +
	"(node wayfinder.cjs ui --background) or enter the path of wayfinder.cjs on this page, then try again")

// Setting is the wayfinder.cjs path saved on the folder page.
type Setting struct {
	Script string `json:"script"`
}

// LoadSetting reads the saved wayfinder.cjs path, or "".
func LoadSetting(kvHome string) string {
	data, err := os.ReadFile(filepath.Join(kvHome, settingFile))
	if err != nil {
		return ""
	}
	var s Setting
	if json.Unmarshal(data, &s) != nil {
		return ""
	}
	return s.Script
}

// SaveSetting keeps the wayfinder.cjs path for the next start; "" forgets it.
// The path must be an existing .cjs file.
func SaveSetting(kvHome, script string) (string, error) {
	path := filepath.Join(kvHome, settingFile)
	script = cleanPath(script)
	if script == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if abs, err := filepath.Abs(script); err == nil {
		script = abs
	}
	if err := checkScript(script); err != nil {
		return "", err
	}
	if err := os.MkdirAll(kvHome, 0o700); err != nil {
		return "", err
	}
	data, _ := json.MarshalIndent(Setting{Script: script}, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return script, os.Rename(tmp, path)
}

// cleanPath trims spaces and the quotes Windows' "Copy as path" adds.
func cleanPath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && (p[0] == '"' && p[len(p)-1] == '"' || p[0] == '\'' && p[len(p)-1] == '\'') {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	return p
}

func checkScript(p string) error {
	fi, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s does not exist", p)
	case err != nil:
		return fmt.Errorf("cannot open %s: %w", p, err)
	case fi.IsDir():
		if _, err := os.Stat(filepath.Join(p, "wayfinder.cjs")); err == nil {
			return fmt.Errorf("%s is a folder; enter the path of wayfinder.cjs inside it", p)
		}
		return fmt.Errorf("%s is a folder; enter the path of wayfinder.cjs", p)
	case !strings.EqualFold(filepath.Ext(p), ".cjs"):
		return fmt.Errorf("%s is not wayfinder.cjs", p)
	}
	return nil
}

// Env is what Find reads from this machine; tests replace it.
type Env struct {
	Getenv   func(string) string
	UserHome func() (string, error)
	LookPath func(string) (string, error)
	// Cmdline returns a running process's arguments.
	Cmdline func(pid int) ([]string, error)
}

// DefaultEnv reads this machine.
func DefaultEnv() Env {
	return Env{Getenv: os.Getenv, UserHome: os.UserHomeDir, LookPath: exec.LookPath, Cmdline: processArgs}
}

// Find works out how to run Wayfinder. kvHome is K-Vista's home folder and
// folder the kubeconfig folder in use (Wayfinder's folder is its parent).
// wayfinder.cjs comes from the path saved on the folder page, then
// $KVISTA_WAYFINDER, then the Wayfinder UI running now.
func Find(kvHome, folder string, env Env) (*Program, error) {
	homes := homeCandidates(folder, env)
	p := &Program{}
	if s := LoadSetting(kvHome); s != "" {
		p.Script, p.Source = s, "saved"
	} else if s := cleanPath(env.Getenv(ProgramEnv)); s != "" {
		p.Script, p.Source = s, "env"
	}
	if p.Script != "" {
		if err := checkScript(p.Script); err != nil {
			what := "The wayfinder.cjs path saved on the folder page"
			if p.Source == "env" {
				what = "$" + ProgramEnv
			}
			return nil, fmt.Errorf("%s is not usable: %v", what, err)
		}
	}
	// The running UI gives the script (when not set above), its Node.js
	// and its Wayfinder folder.
	for _, h := range homes {
		args := runningUI(h, env)
		if args == nil {
			continue
		}
		node, script, home := parseUIArgs(args)
		if p.Script == "" && script != "" && checkScript(script) == nil {
			p.Script, p.Source = script, "running"
		}
		if p.Node == "" && node != "" {
			p.Node = node
		}
		if p.Home == "" {
			p.Home = home
			if p.Home == "" {
				p.Home = h
			}
		}
		break
	}
	if p.Script == "" {
		return nil, ErrNotFound
	}
	if p.Node == "" {
		n, err := env.LookPath("node")
		if err != nil {
			return nil, errors.New("Node.js (node) was not found on this machine's PATH; Wayfinder needs it")
		}
		p.Node = n
	}
	if p.Home == "" && len(homes) > 0 {
		p.Home = homes[0]
	}
	return p, nil
}

// homeCandidates lists where Wayfinder's folder may be, best first: the
// parent of the kubeconfig folder when that is Wayfinder's kubeconfigs
// folder, then $WAYFINDER_HOME, then ~/.wayfinder.
func homeCandidates(folder string, env Env) []string {
	var out []string
	add := func(d string) {
		if d == "" {
			return
		}
		d = filepath.Clean(d)
		for _, x := range out {
			if x == d {
				return
			}
		}
		out = append(out, d)
	}
	if folder != "" && strings.EqualFold(filepath.Base(folder), "kubeconfigs") {
		parent := filepath.Dir(folder)
		if fi, err := os.Stat(filepath.Join(parent, "clients")); err == nil && fi.IsDir() {
			add(parent)
		}
	}
	add(env.Getenv("WAYFINDER_HOME"))
	if h, err := env.UserHome(); err == nil {
		add(filepath.Join(h, ".wayfinder"))
	}
	return out
}

// runningUI returns the arguments of the Wayfinder UI that runs from home,
// or nil when none does. Wayfinder records its process in
// <home>/state/ui.json while the UI runs.
func runningUI(home string, env Env) []string {
	data, err := os.ReadFile(filepath.Join(home, "state", "ui.json"))
	if err != nil {
		return nil
	}
	var lock struct {
		Pid int `json:"pid"`
	}
	if json.Unmarshal(data, &lock) != nil || lock.Pid <= 0 || env.Cmdline == nil {
		return nil
	}
	args, err := env.Cmdline(lock.Pid)
	if err != nil || len(args) == 0 {
		return nil
	}
	return args
}

// parseUIArgs reads node, wayfinder.cjs and --home from the arguments of a
// running Wayfinder (node <path>\wayfinder.cjs [--home <dir>] ui ...). The
// script is returned only when its path is absolute: a path relative to the
// folder Wayfinder was started in cannot be found from here.
func parseUIArgs(args []string) (node, script, home string) {
	for i, a := range args {
		switch {
		case i == 0:
			if base := strings.ToLower(filepath.Base(a)); (base == "node" || base == "node.exe") && filepath.IsAbs(a) {
				node = a
			}
		case script == "" && strings.EqualFold(filepath.Ext(a), ".cjs") && strings.Contains(strings.ToLower(filepath.Base(a)), "wayfinder"):
			if filepath.IsAbs(a) {
				script = a
			}
		case a == "--home" && i+1 < len(args):
			home = args[i+1]
		case strings.HasPrefix(a, "--home="):
			home = a[len("--home="):]
		}
	}
	return node, script, home
}

// Target is one Kubernetes cluster in Wayfinder's client files.
type Target struct {
	Client   string `json:"client"`
	Account  string `json:"account"`
	Resource string `json:"resource"`
	Type     string `json:"type"` // eks, aks or gke
	// Prod is true when Wayfinder treats the account as production: it then
	// needs a reason for every connection.
	Prod bool   `json:"prod"`
	Env  string `json:"env,omitempty"`
}

var (
	accountLine  = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9-]*)  \(client ([^,]+), (.*), ([^,()]*)\)\s*$`)
	typeLine     = regexp.MustCompile(`^  ([A-Z][A-Z0-9-]*)\s*$`)
	resourceLine = regexp.MustCompile(`^    (\S+)(\s|$)`)
)

// ParseList reads the Kubernetes clusters from `node wayfinder.cjs list`.
func ParseList(text string) []Target {
	var out []Target
	var client, account, env string
	prod := false
	kind := ""
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := accountLine.FindStringSubmatch(line); m != nil {
			account, client = m[1], strings.TrimSpace(m[2])
			e := strings.TrimSpace(m[4])
			prod = e == "PROD"
			env = ""
			if !prod && e != "no env" {
				env = e
			}
			kind = ""
			continue
		}
		if m := typeLine.FindStringSubmatch(line); m != nil {
			kind = strings.ToLower(m[1])
			continue
		}
		if m := resourceLine.FindStringSubmatch(line); m != nil && account != "" {
			if kind == "eks" || kind == "aks" || kind == "gke" {
				out = append(out, Target{Client: client, Account: account, Resource: m[1], Type: kind, Prod: prod, Env: env})
			}
		}
	}
	return out
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// FileStem is the name Wayfinder gives a cluster's kubeconfig file, without
// its extension: <client>--<account>-<resource>.
func (t Target) FileStem() string {
	safe := func(s string) string { return unsafeName.ReplaceAllString(s, "_") }
	return safe(t.Client) + "--" + safe(t.Account) + "-" + safe(t.Resource)
}

// Match finds the cluster whose kubeconfig file is file (a name in the
// kubeconfig folder), or nil.
func Match(targets []Target, file string) *Target {
	stem := strings.TrimSuffix(file, filepath.Ext(file))
	for i := range targets {
		if strings.EqualFold(targets[i].FileStem(), stem) {
			t := targets[i]
			return &t
		}
	}
	return nil
}

// CleanReason makes a reason safe to pass on: one line, at most 200
// characters, as Wayfinder itself keeps it.
func CleanReason(r string) string {
	r = strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f {
			return ' '
		}
		return c
	}, r)
	r = strings.Join(strings.Fields(r), " ")
	if len([]rune(r)) > 200 {
		r = string([]rune(r)[:200])
	}
	return r
}
