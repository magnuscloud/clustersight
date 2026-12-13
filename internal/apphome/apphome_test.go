package apphome

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInPrefersNewFolder(t *testing.T) {
	u := t.TempDir()
	if got := in(u); got != filepath.Join(u, DirName) {
		t.Fatalf("empty home: got %s", got)
	}
	if err := os.Mkdir(filepath.Join(u, LegacyDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := in(u); got != filepath.Join(u, LegacyDirName) {
		t.Fatalf("only legacy folder: got %s", got)
	}
	if err := os.Mkdir(filepath.Join(u, DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := in(u); got != filepath.Join(u, DirName) {
		t.Fatalf("both folders: got %s", got)
	}
}

func TestDirEnv(t *testing.T) {
	t.Setenv(EnvVar, "")
	t.Setenv(LegacyEnvVar, "/old")
	if got, _ := Dir(); got != "/old" {
		t.Fatalf("legacy env: got %s", got)
	}
	t.Setenv(EnvVar, "/new")
	if got, _ := Dir(); got != "/new" {
		t.Fatalf("env: got %s", got)
	}
}
