//go:build !windows

package wayfinder

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func hideWindow(*exec.Cmd) {}

// launchWindow cannot open a terminal window the person sees on this
// system; Start fills in the command to run by hand.
func launchWindow(string, []string) (Proc, error) {
	return nil, &ErrNoWindow{}
}

// processArgs reads a running process's arguments (Linux only).
func processArgs(pid int) ([]string, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil, err
	}
	args := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
	if len(args) == 0 || args[0] == "" {
		return nil, errors.New("process not found")
	}
	return args, nil
}
