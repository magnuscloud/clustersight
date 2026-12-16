//go:build windows

package wayfinder

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// createNoWindow keeps node and PowerShell from flashing a console window
// for commands that only print (list, reading a process's arguments).
const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// launchWindow starts node in a new console window of its own, so
// Wayfinder's kube command can ask for a sign-in or a reason there and keeps
// the tunnel open until the window is closed. CreateProcess is called
// directly: os/exec would hand the new window empty standard input, which
// would end Wayfinder's shell, and its tunnel, at once. No command shell
// reads the arguments, so nothing in them is run as a command.
func launchWindow(node string, args []string) (Proc, error) {
	argv := append([]string{node}, args...)
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = windows.EscapeArg(a)
	}
	app, err := windows.UTF16PtrFromString(node)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(strings.Join(parts, " "))
	if err != nil {
		return nil, err
	}
	title, _ := windows.UTF16PtrFromString("Wayfinder tunnel (opened by K-Vista)")
	si := &windows.StartupInfo{Title: title}
	si.Cb = uint32(unsafe.Sizeof(*si))
	pi := &windows.ProcessInformation{}
	if err := windows.CreateProcess(app, line, nil, nil, false,
		windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT, nil, nil, si, pi); err != nil {
		return nil, errors.New("could not start Wayfinder: " + err.Error())
	}
	_ = windows.CloseHandle(pi.Thread)
	return &winProc{h: pi.Process}, nil
}

type winProc struct {
	mu     sync.Mutex
	h      windows.Handle
	exited bool
}

func (p *winProc) Exited() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exited {
		return true
	}
	ev, err := windows.WaitForSingleObject(p.h, 0)
	if err == nil && ev == windows.WAIT_OBJECT_0 {
		p.exited = true
		_ = windows.CloseHandle(p.h)
	}
	return p.exited
}

// processArgs reads a running process's command line through Windows'
// process list (PowerShell's Get-CimInstance, which needs no admin rights
// for the person's own processes).
func processArgs(pid int) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"(Get-CimInstance Win32_Process -Filter 'ProcessId="+strconv.Itoa(pid)+"').CommandLine")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return nil, errors.New("process not found")
	}
	return windows.DecomposeCommandLine(line)
}
