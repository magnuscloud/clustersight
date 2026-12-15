package onboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"k8s.io/client-go/tools/clientcmd"
)

// K-Vista was called ClusterSight, and before that Kurix. Files that those
// versions generated name their AWS sso-session "clustersight" or "kurix" and
// their profiles "clustersight-<account>-<role>" or "kurix-<account>-<role>".
// The upgrade below renames them in place, once, so existing sign-ins, pasted
// STS keys and kubeconfig contexts keep working without signing in or
// configuring again. Nothing in AWS or in ~/.kube/config is touched.

// legacyNames are the older names, newest first. Each was the sso-session
// name, the profile prefix (with a dash) and the binary name.
var legacyNames = []string{"clustersight", "kurix"}

// legacyBrands are the older product names as written in comments and hints.
var legacyBrands = strings.NewReplacer(
	"ClusterSight", "K-Vista", "clustersight", "kvista",
	"Kurix", "K-Vista", "kurix", "kvista",
)

// legacyPrefix returns the older profile prefix that name starts with, if any.
func legacyPrefix(name string) (string, bool) {
	for _, n := range legacyNames {
		if strings.HasPrefix(name, n+"-") {
			return n + "-", true
		}
	}
	return "", false
}

func isLegacyName(v string) bool {
	for _, n := range legacyNames {
		if v == n {
			return true
		}
	}
	return false
}

func hasLegacyBrand(s string) bool {
	return strings.Contains(s, "Kurix") || strings.Contains(s, "ClusterSight")
}

var upgradeOnce sync.Once

func upgradeLegacyOnce(p Paths) {
	upgradeOnce.Do(func() { _ = UpgradeLegacy(p) })
}

// UpgradeLegacy renames ClusterSight- and Kurix-era names in the files under
// p. It is safe to run any number of times: files without old names are left
// as they are.
func UpgradeLegacy(p Paths) error {
	var errs []error
	oldSession, err := upgradeAWSConfig(p)
	errs = append(errs, err)
	errs = append(errs, upgradeCredentials(p))
	if oldSession != "" {
		errs = append(errs, copySSOToken(oldSession, SessionName))
	}
	errs = append(errs, upgradeKubeconfig(p, SelfPath()))
	return errors.Join(errs...)
}

// upgradeAWSConfig renames the sso-session and profiles in the generated
// AWS config. It returns the old sso-session name the file had, if any.
func upgradeAWSConfig(p Paths) (string, error) {
	b, err := os.ReadFile(p.AWSConfig)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	lines := strings.Split(string(b), "\n")
	oldSession, changed := "", false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "[sso-session ") && strings.HasSuffix(t, "]") &&
			isLegacyName(strings.TrimSuffix(strings.TrimPrefix(t, "[sso-session "), "]")):
			if oldSession == "" {
				oldSession = strings.TrimSuffix(strings.TrimPrefix(t, "[sso-session "), "]")
			}
			lines[i] = "[sso-session " + SessionName + "]"
		case strings.HasPrefix(t, "[profile "):
			if pre, ok := legacyPrefix(strings.TrimPrefix(t, "[profile ")); ok {
				lines[i] = "[profile " + profilePrefix + strings.TrimPrefix(t, "[profile "+pre)
			}
		case strings.HasPrefix(t, "sso_session") && strings.Contains(t, "="):
			if _, v, _ := strings.Cut(t, "="); isLegacyName(strings.TrimSpace(v)) {
				lines[i] = "sso_session = " + SessionName
			}
		case strings.HasPrefix(t, "#") && hasLegacyBrand(t):
			lines[i] = legacyBrands.Replace(line)
		}
		changed = changed || lines[i] != line
	}
	if !changed {
		return oldSession, nil
	}
	return oldSession, writeFileAtomic(p.AWSConfig, []byte(strings.Join(lines, "\n")))
}

// upgradeCredentials renames pasted STS keys stored under clustersight-* or
// kurix-* profiles. Keys under the newest name win when both exist.
func upgradeCredentials(p Paths) error {
	all, err := readCredentials(p)
	if err != nil || len(all) == 0 {
		return err
	}
	changed := false
	for _, old := range legacyNames { // newest first, so its keys win
		pre := old + "-"
		for name, prof := range all {
			if !strings.HasPrefix(name, pre) {
				continue
			}
			if n := profilePrefix + strings.TrimPrefix(name, pre); all[n] == nil {
				all[n] = prof
			}
			delete(all, name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return writeCredentials(p, all)
}

// copySSOToken copies the AWS CLI's cached SSO token from the old session
// name to the new one, unless the new one is already there. The old file
// stays, in case an older binary still uses it.
func copySSOToken(from, to string) error {
	src, err := TokenCachePath(from)
	if err != nil {
		return err
	}
	dst, err := TokenCachePath(to)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writeFileAtomic(dst, b)
}

// upgradeKubeconfig points the generated kubeconfig's exec entries at the
// renamed AWS profiles and, when self is the running K-Vista binary,
// replaces a path to the old clustersight or kurix binary with it.
func upgradeKubeconfig(p Paths, self string) error {
	cfg, err := clientcmd.LoadFromFile(p.Kubeconfig)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	changed := false
	for _, u := range cfg.AuthInfos {
		if u == nil || u.Exec == nil {
			continue
		}
		for i, e := range u.Exec.Env {
			if pre, ok := legacyPrefix(e.Value); ok && e.Name == "AWS_PROFILE" {
				u.Exec.Env[i].Value = profilePrefix + strings.TrimPrefix(e.Value, pre)
				changed = true
			}
		}
		base := strings.TrimSuffix(strings.ToLower(filepath.Base(u.Exec.Command)), ".exe")
		if self != "" && isLegacyName(base) {
			u.Exec.Command = self
			changed = true
		}
		if hasLegacyBrand(u.Exec.InstallHint) {
			u.Exec.InstallHint = legacyBrands.Replace(u.Exec.InstallHint)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	b, err := clientcmd.Write(*cfg)
	if err != nil {
		return err
	}
	return writeFileAtomic(p.Kubeconfig, b)
}
