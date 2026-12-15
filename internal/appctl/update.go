package appctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/magnuscloud/k-vista/internal/version"
)

// Branch is the only branch Update follows.
const Branch = "main"

// Commit is one new commit on main.
type Commit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

// UpdateState is what the UI shows about updates.
//
// Kind is one of: unavailable, container, unknown, no-git, not-git, branch,
// no-remote, offline, current, available, dirty, diverged, updating,
// restarting or error. Can is true when Update would move this copy forward.
type UpdateState struct {
	Kind      string   `json:"kind"`
	Message   string   `json:"message"`
	Checked   string   `json:"checked,omitempty"`
	Checking  bool     `json:"checking"`
	Available bool     `json:"available"`
	Can       bool     `json:"can"`
	Branch    string   `json:"branch,omitempty"`
	Remote    string   `json:"remote,omitempty"`
	Ahead     int      `json:"ahead"`
	Behind    int      `json:"behind"`
	Current   string   `json:"current"`
	Latest    string   `json:"latest,omitempty"`
	Commits   []Commit `json:"commits"`
	// Step says what an update in progress is doing.
	Step string `json:"step,omitempty"`
}

// GitResult is the outcome of one git command. Missing is set when git could
// not be started at all.
type GitResult struct {
	Out     string
	Err     string
	Code    int
	Missing error
}

// Updater checks for and applies updates from main to a copy of K-Vista
// installed with git clone. It only ever fast-forwards: a copy on another
// branch, with changed files, or with commits of its own is left alone and
// the UI says why. A failed build puts the copy back where it was.
type Updater struct {
	// Dir is the git clone (the folder with kvista.cjs).
	Dir string
	// Current is the running version.
	Current string
	// Git runs git in Dir. Defaults to the git on PATH.
	Git func(ctx context.Context, args ...string) GitResult
	// Build builds the new binary next to the running one.
	Build func(ctx context.Context) error
	// Verify runs the new binary and returns its version.
	Verify func(ctx context.Context) (string, error)
	// Discard removes a new binary that will not be used.
	Discard func()
	// Restart is called once the new binary is ready.
	Restart func()
	// BuildTimeout bounds Build (default 20 minutes).
	BuildTimeout time.Duration

	mu       sync.Mutex
	st       UpdateState
	inflight chan struct{}
	applying bool
}

func (u *Updater) git(ctx context.Context, args ...string) GitResult {
	if u.Git != nil {
		return u.Git(ctx, args...)
	}
	return RunGit(ctx, u.Dir, args...)
}

// gitEnv keeps git from ever stopping to ask for a password: a background
// K-Vista has no terminal.
var gitEnv = []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "LC_ALL=C"}

// RunGit runs git -C dir args.
func RunGit(ctx context.Context, dir string, args ...string) GitResult {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), gitEnv...)
	hideWindow(cmd)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	r := GitResult{Out: strings.TrimSpace(out.String()), Err: errb.String()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		r.Code = ee.ExitCode()
	default:
		r.Code = -1
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			r.Missing = err
		} else {
			r.Err = err.Error()
		}
	}
	return r
}

// gitError is the useful line of a failed git command's output.
func gitError(r GitResult) string {
	text := r.Err
	if strings.TrimSpace(text) == "" {
		text = r.Out
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	line := fmt.Sprintf("git exited with code %d", r.Code)
	if len(lines) > 0 {
		line = lines[len(lines)-1]
		for _, l := range lines {
			if strings.HasPrefix(l, "fatal:") || strings.HasPrefix(l, "error:") {
				line = l
				break
			}
		}
	}
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "fatal:"), "error:"))
	return clip(line, 300)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + one + "s"
}

// State returns a copy of the current state.
func (u *Updater) State() UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.copyLocked()
}

func (u *Updater) copyLocked() UpdateState {
	s := u.st
	if s.Kind == "" {
		s.Kind = "unknown"
	}
	s.Current = u.Current
	s.Commits = append([]Commit{}, u.st.Commits...)
	return s
}

func (u *Updater) set(s UpdateState) UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	s.Current = u.Current
	s.Checked = time.Now().UTC().Format(time.RFC3339)
	if s.Commits == nil {
		s.Commits = []Commit{}
	}
	u.st = s
	return u.copyLocked()
}

var remoteName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Check looks at main on the remote. Concurrent calls share one check. While
// an update runs it returns the update's state.
func (u *Updater) Check(ctx context.Context) UpdateState {
	u.mu.Lock()
	if u.applying {
		s := u.copyLocked()
		u.mu.Unlock()
		return s
	}
	if ch := u.inflight; ch != nil {
		u.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		return u.State()
	}
	ch := make(chan struct{})
	u.inflight = ch
	u.st.Checking = true
	u.mu.Unlock()

	s := u.check(ctx)

	u.mu.Lock()
	u.inflight = nil
	u.st.Checking = false
	s.Checking = false
	u.mu.Unlock()
	close(ch)
	return s
}

func (u *Updater) check(ctx context.Context) UpdateState {
	r := u.git(ctx, "ls-files", "--full-name", "--", "kvista.cjs")
	if r.Missing != nil {
		return u.set(UpdateState{Kind: "no-git", Message: "git was not found on this computer, so K-Vista can't update itself. Install git, then use Update again."})
	}
	if r.Code != 0 || r.Out == "" {
		return u.set(UpdateState{Kind: "not-git", Message: "This copy of K-Vista wasn't installed with git clone, so it can't update itself. Download the latest code from GitHub, or clone it with git clone https://github.com/magnuscloud/k-vista kvista."})
	}
	branch := u.git(ctx, "rev-parse", "--abbrev-ref", "HEAD").Out
	if branch != Branch {
		msg := fmt.Sprintf("This copy is on branch %q, not %s. Update only follows %s, so it leaves your branch alone. To follow %s: git checkout %s", branch, Branch, Branch, Branch, Branch)
		if branch == "HEAD" {
			msg = fmt.Sprintf("This copy isn't on a branch (detached HEAD), so Update leaves it alone. To follow %s: git checkout %s", Branch, Branch)
		}
		return u.set(UpdateState{Kind: "branch", Branch: branch, Message: msg})
	}
	remote := u.git(ctx, "config", "--get", "branch."+Branch+".remote").Out
	if remote == "" {
		remote = "origin"
	}
	known := false
	for _, r := range strings.Fields(u.git(ctx, "remote").Out) {
		known = known || r == remote
	}
	if !remoteName.MatchString(remote) || !known {
		return u.set(UpdateState{Kind: "no-remote", Branch: branch, Message: fmt.Sprintf("This copy has no remote %q to update from. Add one with git remote add origin https://github.com/magnuscloud/k-vista", remote)})
	}
	ref := "refs/remotes/" + remote + "/" + Branch
	fctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	f := u.git(fctx, "fetch", "--quiet", "--no-tags", remote, "+refs/heads/"+Branch+":"+ref)
	cancel()
	if f.Code != 0 {
		return u.set(UpdateState{Kind: "offline", Branch: branch, Remote: remote, Message: fmt.Sprintf("Could not check %s for updates: %s", remote, gitError(f))})
	}
	counts := strings.Fields(u.git(ctx, "rev-list", "--left-right", "--count", "HEAD..."+ref).Out)
	ahead, behind := 0, 0
	if len(counts) == 2 {
		ahead, _ = strconv.Atoi(counts[0])
		behind, _ = strconv.Atoi(counts[1])
	}
	base := UpdateState{Branch: branch, Remote: remote, Ahead: ahead, Behind: behind}
	if behind == 0 {
		base.Kind = "current"
		base.Message = "You have the latest K-Vista from " + Branch + "."
		if ahead > 0 {
			base.Message = fmt.Sprintf("You have the latest K-Vista from %s, plus %s of your own.", Branch, plural(ahead, "commit"))
		}
		return u.set(base)
	}
	if log := u.git(ctx, "log", "--format=%h%x09%s", "-n", "15", "HEAD.."+ref).Out; log != "" {
		for _, l := range strings.Split(log, "\n") {
			hash, subject, _ := strings.Cut(strings.TrimRight(l, "\r"), "\t")
			base.Commits = append(base.Commits, Commit{Hash: hash, Subject: clip(subject, 200)})
		}
	}
	base.Latest = u.latestBuild(ctx, ref)
	news := fmt.Sprintf("%s/%s has %s", remote, Branch, plural(behind, "new commit"))
	if ahead > 0 {
		base.Kind, base.Available = "diverged", true
		base.Message = fmt.Sprintf("%s, but this copy also has %s of its own, so Update can't simply move it forward. Update leaves it alone: merge or rebase by hand.", news, plural(ahead, "commit"))
		return u.set(base)
	}
	// Not trimmed per line: each line starts with two status columns, often " M".
	st := u.git(ctx, "status", "--porcelain", "--untracked-files=no")
	var files []string
	for _, l := range strings.Split(st.Out, "\n") {
		// Each line is "XY path"; Out is trimmed, so the first may have lost
		// a leading space. The path follows the first blank.
		l = strings.TrimSpace(l)
		if i := strings.IndexAny(l, " \t"); i > 0 {
			files = append(files, strings.TrimSpace(l[i:]))
		}
	}
	if len(files) > 0 {
		list := strings.Join(files[:min(5, len(files))], ", ")
		if len(files) > 5 {
			list += fmt.Sprintf(" and %d more", len(files)-5)
		}
		base.Kind, base.Available = "dirty", true
		base.Message = fmt.Sprintf("%s, but you have changed %s in this folder. Update won't overwrite your changes: commit them, or set them aside with git stash, then update.", news, list)
		return u.set(base)
	}
	base.Kind, base.Available, base.Can = "available", true, true
	base.Message = news + "."
	return u.set(base)
}

// ErrNothing is returned by Start when there is nothing to update.
var ErrNothing = errors.New("nothing to update")

// Start checks main and, when this copy can move forward, updates it in the
// background: fast-forward, build, check the new binary, then Restart. If the
// build or the check fails, the copy goes back to where it was and K-Vista
// keeps running the old version. The returned state is "updating".
func (u *Updater) Start(ctx context.Context) (UpdateState, error) {
	s := u.Check(ctx)
	if s.Kind == "updating" || s.Kind == "restarting" {
		return s, nil
	}
	if !s.Can {
		if s.Message == "" {
			return s, ErrNothing
		}
		return s, errors.New(s.Message)
	}
	u.mu.Lock()
	if u.applying {
		s := u.copyLocked()
		u.mu.Unlock()
		return s, nil
	}
	u.applying = true
	u.mu.Unlock()
	s.Kind, s.Can, s.Step = "updating", false, "Getting the new code"
	s.Message = fmt.Sprintf("Updating K-Vista to %s.", version.Short(s.Latest))
	s = u.set(s)
	go u.run(s)
	return s, nil
}

func (u *Updater) step(text string) {
	u.mu.Lock()
	u.st.Step = text
	u.mu.Unlock()
}

func (u *Updater) fail(old, msg string) {
	if old != "" {
		// Back to where it was. The files had no local changes (checked above).
		u.git(context.Background(), "reset", "--keep", old)
	}
	if u.Discard != nil {
		u.Discard()
	}
	u.mu.Lock()
	u.applying = false
	u.mu.Unlock()
	u.set(UpdateState{Kind: "error", Message: msg})
}

func (u *Updater) run(s UpdateState) {
	ctx := context.Background()
	old := u.git(ctx, "rev-parse", "HEAD").Out
	m := u.git(ctx, "merge", "--ff-only", "--quiet", "refs/remotes/"+s.Remote+"/"+Branch)
	if m.Code != 0 {
		u.fail("", "git could not update this copy: "+gitError(m))
		return
	}
	u.step("Building the new version (this can take a minute or two)")
	timeout := u.BuildTimeout
	if timeout == 0 {
		timeout = 20 * time.Minute
	}
	bctx, cancel := context.WithTimeout(ctx, timeout)
	err := errors.New("no build step")
	if u.Build != nil {
		err = u.Build(bctx)
	}
	cancel()
	if err != nil {
		u.fail(old, fmt.Sprintf("The new version didn't build (%s), so K-Vista stayed on %s and your copy is back where it was.", clip(err.Error(), 300), version.Short(u.Current)))
		return
	}
	u.step("Checking the new version")
	to := s.Latest
	if u.Verify != nil {
		v, err := u.Verify(ctx)
		if err != nil {
			u.fail(old, fmt.Sprintf("The new version didn't start (%s), so K-Vista stayed on %s and your copy is back where it was.", clip(err.Error(), 300), version.Short(u.Current)))
			return
		}
		if v != "" {
			to = v
		}
	}
	u.set(UpdateState{Kind: "restarting", Branch: Branch, Remote: s.Remote, Latest: to, Step: "Restarting",
		Message: fmt.Sprintf("Updated to %s. K-Vista is restarting; this page reloads by itself.", version.Short(to))})
	if u.Restart != nil {
		u.Restart()
	}
}

// versionFile is where K-Vista keeps its version (see package version).
const versionFile = "internal/version/version.go"

var versionConst = regexp.MustCompile(`(?m)^\s*(?:const\s+)?Version\s*=\s*"([^"\s]{1,40})"`)

// latestBuild is the build waiting on ref, the way `kvista version` will
// print it once built: "0.6.0+abc1234", or just the commit when ref has no
// version to read.
func (u *Updater) latestBuild(ctx context.Context, ref string) string {
	hash := u.git(ctx, "rev-parse", "--short", ref).Out
	if m := versionConst.FindStringSubmatch(u.git(ctx, "show", ref+":"+versionFile).Out); m != nil {
		if hash == "" {
			return m[1]
		}
		return m[1] + "+" + hash
	}
	return hash
}
