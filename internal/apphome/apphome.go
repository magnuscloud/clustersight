// Package apphome finds the folder where K-Vista keeps its files.
//
// K-Vista was called ClusterSight, and before that Kurix, and kept its files
// in ~/.clustersight or ~/.kurix. The files there (AWS config, pasted STS
// keys, the kubeconfig, FinOps and Prometheus settings) hold absolute paths
// to that folder, so it is used in place, never moved: when ~/.kvista does
// not exist, the newest older folder that does exists stays the home.
package apphome

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// EnvVar overrides the home folder.
	EnvVar = "KVISTA_HOME"
	// DirName is the default folder under the user's home.
	DirName = ".kvista"
)

// LegacyEnvVars are the variables older names read, newest first; they are
// still honoured when EnvVar is not set.
var LegacyEnvVars = []string{"CLUSTERSIGHT_HOME", "KURIX_HOME"}

// LegacyDirNames are the folders older names used, newest first.
var LegacyDirNames = []string{".clustersight", ".kurix"}

// Dir returns $KVISTA_HOME, then $CLUSTERSIGHT_HOME, then $KURIX_HOME, then
// ~/.kvista, or ~/.clustersight or ~/.kurix when only an older one exists.
func Dir() (string, error) {
	if h := os.Getenv(EnvVar); h != "" {
		return h, nil
	}
	for _, v := range LegacyEnvVars {
		if h := os.Getenv(v); h != "" {
			return h, nil
		}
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
	for _, name := range LegacyDirNames {
		legacy := filepath.Join(u, name)
		if fi, err := os.Stat(legacy); err == nil && fi.IsDir() {
			return legacy
		}
	}
	return cur
}
