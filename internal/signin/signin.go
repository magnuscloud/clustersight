// Package signin says how a kubeconfig user signs in and, for AWS SSO, until
// when that sign-in lasts. It only reads: the kubeconfig entry, the AWS
// config and credentials files and the AWS CLI's SSO token cache
// (~/.aws/sso/cache). It never runs a command and never returns a token.
package signin

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// Methods of signing in.
const (
	AWSSSO     = "aws-sso"     // AWS IAM Identity Center (SSO) profile
	AWSKeys    = "aws-keys"    // AWS access keys in the config or credentials file
	AWSProcess = "aws-process" // AWS credential_process
	AWS        = "aws"         // AWS, but how it signs in could not be told
	Azure      = "azure"       // az or kubelogin
	GCloud     = "gcloud"      // gke-gcloud-auth-plugin or gcloud
	Exec       = "exec"        // another command
	Token      = "token"       // a fixed token in the kubeconfig
	Cert       = "cert"        // a client certificate in the kubeconfig
	Other      = "other"       // an auth provider, such as oidc
	None       = "none"        // nothing set
)

// Info is how one kubeconfig user signs in.
type Info struct {
	Method string `json:"method"`
	// Profile is the AWS profile the cluster's token is made with.
	Profile string `json:"profile,omitempty"`
	// SSOSession is the profile's sso-session name, for the newer SSO setup.
	SSOSession string `json:"ssoSession,omitempty"`
	// ValidUntil is when the AWS SSO sign-in's token ends (expiresAt in its
	// cache file), nil when it is not known.
	ValidUntil *time.Time `json:"validUntil,omitempty"`
	// Renews is true when the AWS CLI renews that token by itself (an
	// sso-session with a refresh token), until the SSO session itself ends,
	// which the cache does not record.
	Renews bool `json:"renews,omitempty"`
	// NotSignedIn is true for an SSO profile with no sign-in saved on this
	// machine.
	NotSignedIn bool `json:"notSignedIn,omitempty"`
	// Note says why there is no time, when there is something to say.
	Note string `json:"note,omitempty"`
}

// Env is where to look; Default() is this machine.
type Env struct {
	Home   string
	Getenv func(string) string
}

// Default is the current user's home folder and environment. On Windows the
// home folder is %USERPROFILE%.
func Default() Env {
	h, _ := os.UserHomeDir()
	return Env{Home: h, Getenv: os.Getenv}
}

func (e Env) get(k string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(k)
}

// Describe says how the kubeconfig user a signs in.
func Describe(a *clientcmdapi.AuthInfo, env Env) Info {
	if a == nil {
		return Info{Method: None}
	}
	if a.Exec != nil {
		return describeExec(a.Exec, env)
	}
	switch {
	case a.AuthProvider != nil:
		return Info{Method: Other}
	case a.Token != "" || a.TokenFile != "":
		return Info{Method: Token}
	case len(a.ClientCertificateData) > 0 || a.ClientCertificate != "":
		return Info{Method: Cert}
	case a.Username != "":
		return Info{Method: Other}
	}
	return Info{Method: None}
}

// command is the command's base name in lower case, without .exe or .cmd.
func command(c string) string {
	c = strings.ToLower(filepath.Base(strings.ReplaceAll(c, `\`, "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		c = strings.TrimSuffix(c, ext)
	}
	return c
}

func describeExec(x *clientcmdapi.ExecConfig, env Env) Info {
	vars := map[string]string{}
	for _, v := range x.Env {
		vars[v.Name] = v.Value
	}
	look := func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return env.get(k)
	}
	switch command(x.Command) {
	case "aws", "aws2", "aws-iam-authenticator":
		profile := flagValue(x.Args, "--profile")
		if profile == "" {
			profile = look("AWS_PROFILE")
		}
		if profile == "" {
			profile = look("AWS_DEFAULT_PROFILE")
		}
		if profile == "" {
			profile = "default"
		}
		return describeAWS(profile, look, env)
	case "kubelogin", "az":
		return Info{Method: Azure}
	case "gke-gcloud-auth-plugin", "gcloud":
		return Info{Method: GCloud}
	}
	return Info{Method: Exec}
}

// flagValue finds "--name value" or "--name=value" in args.
func flagValue(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
		if v, ok := strings.CutPrefix(a, name+"="); ok {
			return v
		}
	}
	return ""
}

func expand(p, home string) string {
	if p == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, rest)
	}
	if rest, ok := strings.CutPrefix(p, `~\`); ok {
		return filepath.Join(home, rest)
	}
	return p
}

func describeAWS(profile string, look func(string) string, env Env) Info {
	cfgPath := look("AWS_CONFIG_FILE")
	if cfgPath == "" {
		cfgPath = filepath.Join(env.Home, ".aws", "config")
	}
	credPath := look("AWS_SHARED_CREDENTIALS_FILE")
	if credPath == "" {
		credPath = filepath.Join(env.Home, ".aws", "credentials")
	}
	cfg := readINI(expand(cfgPath, env.Home))
	creds := readINI(expand(credPath, env.Home))
	out := Info{Method: AWS, Profile: profile}

	// Follow source_profile for a role assumed from another profile, a few
	// steps at most.
	p := profile
	for range 5 {
		sec, ok := cfg[profileSection(p)]
		if !ok && p == "default" {
			sec, ok = cfg["profile default"]
		}
		if !ok {
			if c, ok := creds[p]; ok && c["aws_access_key_id"] != "" {
				out.Method = AWSKeys
				return out
			}
			out.Note = "profile " + p + " is not in the AWS config on this machine"
			return out
		}
		switch {
		case sec["sso_session"] != "":
			name := sec["sso_session"]
			out.Method, out.SSOSession = AWSSSO, name
			startURL := cfg["sso-session "+name]["sso_start_url"]
			ssoCache(&out, env.Home, name, startURL)
			return out
		case sec["sso_start_url"] != "":
			out.Method = AWSSSO
			ssoCache(&out, env.Home, sec["sso_start_url"], sec["sso_start_url"])
			return out
		case sec["source_profile"] != "" && sec["source_profile"] != p:
			p = sec["source_profile"]
			continue
		case sec["credential_process"] != "":
			out.Method = AWSProcess
			return out
		case sec["aws_access_key_id"] != "":
			out.Method = AWSKeys
			return out
		}
		if c, ok := creds[p]; ok && c["aws_access_key_id"] != "" {
			out.Method = AWSKeys
		}
		return out
	}
	return out
}

func profileSection(p string) string {
	if p == "default" {
		return "default"
	}
	return "profile " + p
}

// cacheFile is the part of an SSO cache file K-Vista reads. The tokens in
// it are left alone.
type cacheFile struct {
	StartURL     string `json:"startUrl"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken string `json:"refreshToken"`
}

// ssoCache fills in the token's end from the AWS CLI's SSO cache. The file
// is named after the SHA-1 of the sso-session name (or, for the older
// setup, of the start URL); otherwise the file with the same start URL that
// lasts longest is used.
func ssoCache(out *Info, home, key, startURL string) {
	dir := filepath.Join(home, ".aws", "sso", "cache")
	sum := sha1.Sum([]byte(key))
	best, ok := readCache(filepath.Join(dir, hex.EncodeToString(sum[:])+".json"))
	if !ok && startURL != "" {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			c, cok := readCache(filepath.Join(dir, e.Name()))
			if !cok || !sameURL(c.StartURL, startURL) {
				continue
			}
			if !ok || c.end().After(best.end()) {
				best, ok = c, true
			}
		}
	}
	if !ok {
		out.NotSignedIn = true
		out.Note = "no AWS SSO sign-in saved on this machine for this profile"
		return
	}
	if t := best.end(); !t.IsZero() {
		out.ValidUntil = &t
	}
	out.Renews = best.RefreshToken != ""
}

func sameURL(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/#") == strings.TrimRight(strings.TrimSpace(b), "/#")
}

func readCache(path string) (cacheFile, bool) {
	var c cacheFile
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return c, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil || c.ExpiresAt == "" {
		return cacheFile{}, false
	}
	return c, true
}

// end parses expiresAt, written as RFC 3339 by the AWS CLI v2 and as
// "2026-12-16T15:04:05UTC" by older versions.
func (c cacheFile) end() time.Time {
	s := strings.TrimSpace(c.ExpiresAt)
	if strings.HasSuffix(s, "UTC") {
		s = strings.TrimSuffix(s, "UTC") + "Z"
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// readINI reads an AWS config or credentials file: sections, each with
// lower-case keys. Indented lines (nested settings) are skipped.
func readINI(path string) map[string]map[string]string {
	out := map[string]map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	var cur map[string]string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		raw := sc.Text()
		line := strings.TrimSpace(raw)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.Join(strings.Fields(line[1:len(line)-1]), " ")
			if out[name] == nil {
				out[name] = map[string]string{}
			}
			cur = out[name]
			continue
		}
		if cur == nil || raw[0] == ' ' || raw[0] == '\t' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		cur[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out
}

// EKS is what an `aws eks get-token` exec entry says about its cluster.
type EKS struct {
	Cluster string
	Region  string
	// Env is what the AWS CLI needs to sign in the same way: the exec
	// entry's variables and its profile.
	Env []string
}

// EKSExec reads an `aws eks get-token` exec entry. ok is false for any other
// way of signing in. server is the API server URL, whose host names the
// region when the entry does not.
func EKSExec(a *clientcmdapi.AuthInfo, server string, getenv func(string) string) (EKS, bool) {
	if a == nil || a.Exec == nil {
		return EKS{}, false
	}
	x := a.Exec
	if c := command(x.Command); c != "aws" && c != "aws2" {
		return EKS{}, false
	}
	e := EKS{Cluster: flagValue(x.Args, "--cluster-name"), Region: flagValue(x.Args, "--region")}
	if e.Cluster == "" {
		e.Cluster = flagValue(x.Args, "--cluster-id")
	}
	if e.Cluster == "" {
		return EKS{}, false
	}
	vars := map[string]string{}
	for _, v := range x.Env {
		vars[v.Name] = v.Value
		e.Env = append(e.Env, v.Name+"="+v.Value)
	}
	if p := flagValue(x.Args, "--profile"); p != "" {
		e.Env = append(e.Env, "AWS_PROFILE="+p)
	}
	for _, k := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
		if e.Region == "" {
			e.Region = vars[k]
		}
		if e.Region == "" && getenv != nil {
			e.Region = getenv(k)
		}
	}
	if e.Region == "" {
		e.Region = eksRegion(server)
	}
	if e.Region != "" {
		e.Env = append(e.Env, "AWS_REGION="+e.Region)
	}
	return e, true
}

// eksRegion reads the region from an EKS endpoint such as
// https://ABC.gr7.eu-west-1.eks.amazonaws.com.
func eksRegion(server string) string {
	host := server
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	parts := strings.Split(host, ".")
	for i := 1; i < len(parts); i++ {
		if parts[i] == "eks" && i >= 1 {
			return parts[i-1]
		}
	}
	return ""
}
