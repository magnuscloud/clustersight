package version

import (
	"os"
	"regexp"
	"testing"
)

func TestVersionIsSemver(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(Version) {
		t.Fatalf("Version %q should be three numbers, like 0.5.0", Version)
	}
}

// Update and the Makefile read the version from this file's source, so the
// line has to keep its shape.
func TestVersionLineShape(t *testing.T) {
	src, err := os.ReadFile("version.go")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^const Version = "` + regexp.QuoteMeta(Version) + `"$`).Match(src) {
		t.Fatalf(`version.go should have the line: const Version = %q`, Version)
	}
}

func TestBuildAndShort(t *testing.T) {
	old := Commit
	t.Cleanup(func() { Commit = old })
	Commit = "none"
	if got := Build(); got != Version {
		t.Fatalf("Build() with no commit = %q", got)
	}
	Commit = "029325f"
	if got := Build(); got != Version+"+029325f" {
		t.Fatalf("Build() = %q", got)
	}
	if got := Short("0.5.0+029325f"); got != "0.5.0 (029325f)" {
		t.Fatalf("Short = %q", got)
	}
	if got := Short("0.5.0"); got != "0.5.0" {
		t.Fatalf("Short without commit = %q", got)
	}
}
