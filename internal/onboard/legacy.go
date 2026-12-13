package onboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"k8s.io/client-go/tools/clientcmd"
)

// ClusterSight was called Kurix. Files that Kurix generated name its AWS
// sso-session "kurix" and its profiles "kurix-<account>-<role>". The upgrade
// below renames them in place, once, so existing sign-ins, pasted STS keys
// and kubeconfig contexts keep working without signing in or configuring
// again. Nothing in AWS or in ~/.kube/config is touched.
const (
	legacySessionName   = "kurix"
	legacyProfilePrefix = "kurix-"
)

var upgradeOnce sync.Once

func upgradeLegacyOnce(p Paths) {
	upgradeOnce.Do(func() { _ = UpgradeLegacy(p) })
}

// UpgradeLegacy renames Kurix-era names in the files under p. It is safe to
// run any number of times: files without old names are left as they are.
func UpgradeLegacy(p Paths) error {
	var errs []error
	hadSession, err := upgradeAWSConfig(p)
	errs = append(errs, err)
	errs = append(errs, upgradeCredentials(p))
	if hadSession {
		errs = append(errs, copySSOToken(legacySessionName, SessionName))
	}
	errs = append(errs, upgradeKubeconfig(p, SelfPath()))
	return errors.Join(errs...)
}

// upgradeAWSConfig renames the sso-session and profiles in the generated
// AWS config. It reports whether the file had the old sso-session.
func upgradeAWSConfig(p Paths) (bool, error) {
	b, err := os.ReadFile(p.AWSConfig)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	lines := strings.Split(string(b), "\n")
	hadSession, changed := false, false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "[sso-session "+legacySessionName+"]":
			lines[i] = "[sso-session " + SessionName + "]"
			hadSession = true
		case strings.HasPrefix(t, "[profile "+legacyProfilePrefix):
			lines[i] = "[profile " + profilePrefix + strings.TrimPrefix(t, "[profile "+legacyProfilePrefix)
		case strings.HasPrefix(t, "sso_session") && strings.Contains(t, "="):
			if _, v, _ := strings.Cut(t, "="); strings.TrimSpace(v) == legacySessionName {
				lines[i] = "sso_session = " + SessionName
			}
		case strings.HasPrefix(t, "#") && strings.Contains(t, "Kurix"):
			lines[i] = strings.NewReplacer("Kurix", "ClusterSight", "kurix", "clustersight").Replace(line)
		}
		changed = changed || lines[i] != line
	}
	if !changed {
		return hadSession, nil
	}
	return hadSession, writeFileAtomic(p.AWSConfig, []byte(strings.Join(lines, "\n")))
}

// upgradeCredentials renames pasted STS keys stored under kurix-* profiles.
func upgradeCredentials(p Paths) error {
	all, err := readCredentials(p)
	if err != nil || len(all) == 0 {
		return err
	}
	changed := false
	for name, prof := range all {
		if !strings.HasPrefix(name, legacyProfilePrefix) {
			continue
		}
		if n := profilePrefix + strings.TrimPrefix(name, legacyProfilePrefix); all[n] == nil {
			all[n] = prof
		}
		delete(all, name)
		changed = true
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
// renamed AWS profiles and, when self is the running ClusterSight binary,
// replaces a path to the old kurix binary with it.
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
			if e.Name == "AWS_PROFILE" && strings.HasPrefix(e.Value, legacyProfilePrefix) {
				u.Exec.Env[i].Value = profilePrefix + strings.TrimPrefix(e.Value, legacyProfilePrefix)
				changed = true
			}
		}
		base := strings.TrimSuffix(strings.ToLower(filepath.Base(u.Exec.Command)), ".exe")
		if self != "" && base == "kurix" {
			u.Exec.Command = self
			changed = true
		}
		if strings.Contains(u.Exec.InstallHint, "Kurix") {
			u.Exec.InstallHint = strings.ReplaceAll(u.Exec.InstallHint, "Kurix", "ClusterSight")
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
