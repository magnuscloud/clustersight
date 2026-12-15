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
	if err := os.Mkdir(filepath.Join(u, ".kurix"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := in(u); got != filepath.Join(u, ".kurix") {
		t.Fatalf("only kurix folder: got %s", got)
	}
	if err := os.Mkdir(filepath.Join(u, ".clustersight"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := in(u); got != filepath.Join(u, ".clustersight") {
		t.Fatalf("clustersight and kurix folders: got %s", got)
	}
	if err := os.Mkdir(filepath.Join(u, DirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := in(u); got != filepath.Join(u, DirName) {
		t.Fatalf("all folders: got %s", got)
	}
}

func TestDirEnv(t *testing.T) {
	t.Setenv(EnvVar, "")
	t.Setenv("CLUSTERSIGHT_HOME", "")
	t.Setenv("KURIX_HOME", "/oldest")
	if got, _ := Dir(); got != "/oldest" {
		t.Fatalf("KURIX_HOME: got %s", got)
	}
	t.Setenv("CLUSTERSIGHT_HOME", "/old")
	if got, _ := Dir(); got != "/old" {
		t.Fatalf("CLUSTERSIGHT_HOME: got %s", got)
	}
	t.Setenv(EnvVar, "/new")
	if got, _ := Dir(); got != "/new" {
		t.Fatalf("KVISTA_HOME: got %s", got)
	}
}
