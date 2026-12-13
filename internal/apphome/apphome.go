// Package apphome finds the folder where ClusterSight keeps its files.
//
// ClusterSight was called Kurix before, and kept its files in ~/.kurix. The
// files there (AWS config, pasted STS keys, the kubeconfig, FinOps and
// Prometheus settings) hold absolute paths to that folder, so it is used in
// place, never moved: when ~/.clustersight does not exist and ~/.kurix does,
// ~/.kurix stays the home.
package apphome

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// EnvVar overrides the home folder.
	EnvVar = "CLUSTERSIGHT_HOME"
	// LegacyEnvVar is the variable Kurix read; it is still honoured.
	LegacyEnvVar = "KURIX_HOME"
	// DirName is the default folder under the user's home.
	DirName = ".clustersight"
	// LegacyDirName is the folder Kurix used.
	LegacyDirName = ".kurix"
)

// Dir returns $CLUSTERSIGHT_HOME, then $KURIX_HOME, then ~/.clustersight,
// or ~/.kurix when only that one exists.
func Dir() (string, error) {
	if h := os.Getenv(EnvVar); h != "" {
		return h, nil
	}
	if h := os.Getenv(LegacyEnvVar); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding your home folder: %w", err)
	}
	return in(u), nil
}

// in picks the folder under the user home u.
func in(u string) string {
	cur := filepath.Join(u, DirName)
	if _, err := os.Stat(cur); err == nil || !errors.Is(err, os.ErrNotExist) {
		return cur
	}
	legacy := filepath.Join(u, LegacyDirName)
	if fi, err := os.Stat(legacy); err == nil && fi.IsDir() {
		return legacy
	}
	return cur
}
