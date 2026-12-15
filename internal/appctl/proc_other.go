//go:build !windows

package appctl

import "os/exec"

func hideWindow(*exec.Cmd) {}
