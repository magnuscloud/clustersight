package signin

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const awsConfig = `
[default]
region = eu-west-1

[profile acme-prod]
sso_session = acme
sso_account_id = 111111111111
sso_role_name = ReadOnly
region = eu-west-1
s3 =
  max_concurrent_requests = 10

[sso-session acme]
sso_start_url = https://acme.awsapps.com/start
sso_region = eu-west-1

[profile legacy]
sso_start_url = https://old.awsapps.com/start/
sso_region = us-east-1
sso_account_id = 222222222222
sso_role_name = Admin

[profile assumed]
role_arn = arn:aws:iam::333333333333:role/Deploy
source_profile = acme-prod

[profile proc]
credential_process = /usr/local/bin/get-creds

[profile nosignin]
sso_session = nobody

[sso-session nobody]
sso_start_url = https://nobody.awsapps.com/start
`

const awsCreds = `
[keys]
aws_access_key_id = AKIAEXAMPLE
aws_secret_access_key = secret
`

func sha(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func home(t *testing.T) string {
	h := t.TempDir()
	write(t, filepath.Join(h, ".aws", "config"), awsConfig)
	write(t, filepath.Join(h, ".aws", "credentials"), awsCreds)
	cache := filepath.Join(h, ".aws", "sso", "cache")
	// The newer setup: named after the session, with a refresh token.
	write(t, filepath.Join(cache, sha("acme")+".json"),
		`{"startUrl":"https://acme.awsapps.com/start","region":"eu-west-1","accessToken":"SECRET-A","expiresAt":"2026-12-16T21:30:00Z","refreshToken":"SECRET-R","clientId":"c","clientSecret":"s"}`)
	// The older setup, under another file name (found by its start URL),
	// in the old "UTC" format.
	write(t, filepath.Join(cache, "other.json"),
		`{"startUrl":"https://old.awsapps.com/start","region":"us-east-1","accessToken":"SECRET-B","expiresAt":"2026-12-16T18:00:00UTC"}`)
	// Not JSON: skipped.
	write(t, filepath.Join(cache, "broken.json"), "{")
	return h
}

func awsUser(args []string, env ...clientcmdapi.ExecEnvVar) *clientcmdapi.AuthInfo {
	return &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: "aws", Args: args, Env: env}}
}

func eksArgs(extra ...string) []string {
	return append([]string{"--region", "eu-west-1", "eks", "get-token", "--cluster-name", "prod"}, extra...)
}

func TestAWSSSOSession(t *testing.T) {
	h := home(t)
	got := Describe(awsUser(eksArgs(), clientcmdapi.ExecEnvVar{Name: "AWS_PROFILE", Value: "acme-prod"}), Env{Home: h})
	want := time.Date(2026, 12, 16, 21, 30, 0, 0, time.UTC)
	if got.Method != AWSSSO || got.Profile != "acme-prod" || got.SSOSession != "acme" || !got.Renews {
		t.Fatalf("got %+v", got)
	}
	if got.ValidUntil == nil || !got.ValidUntil.Equal(want) {
		t.Fatalf("valid until %v, want %v", got.ValidUntil, want)
	}
}

func TestAWSLegacyProfileFromArgs(t *testing.T) {
	h := home(t)
	for _, args := range [][]string{eksArgs("--profile", "legacy"), eksArgs("--profile=legacy")} {
		got := Describe(awsUser(args), Env{Home: h})
		want := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
		if got.Method != AWSSSO || got.Profile != "legacy" || got.Renews || got.ValidUntil == nil || !got.ValidUntil.Equal(want) {
			t.Fatalf("args %v: got %+v", args, got)
		}
	}
}

func TestAWSFollowsSourceProfile(t *testing.T) {
	h := home(t)
	got := Describe(awsUser(eksArgs("--profile", "assumed")), Env{Home: h})
	if got.Method != AWSSSO || got.Profile != "assumed" || got.SSOSession != "acme" || got.ValidUntil == nil {
		t.Fatalf("got %+v", got)
	}
}

func TestAWSOtherKinds(t *testing.T) {
	h := home(t)
	cases := map[string]string{"keys": AWSKeys, "proc": AWSProcess, "default": AWS}
	for p, want := range cases {
		got := Describe(awsUser(eksArgs("--profile", p)), Env{Home: h})
		if got.Method != want || got.ValidUntil != nil {
			t.Errorf("%s: got %+v, want %s", p, got, want)
		}
	}
	got := Describe(awsUser(eksArgs("--profile", "nosignin")), Env{Home: h})
	if got.Method != AWSSSO || !got.NotSignedIn || got.ValidUntil != nil {
		t.Errorf("nosignin: got %+v", got)
	}
	got = Describe(awsUser(eksArgs("--profile", "missing")), Env{Home: h})
	if got.Method != AWS || !strings.Contains(got.Note, "missing") {
		t.Errorf("missing: got %+v", got)
	}
}

func TestAWSProfileFromEnvironmentAndConfigFile(t *testing.T) {
	h := home(t)
	// No profile in the kubeconfig: the environment's AWS_PROFILE is used.
	env := Env{Home: h, Getenv: func(k string) string {
		if k == "AWS_PROFILE" {
			return "legacy"
		}
		return ""
	}}
	if got := Describe(awsUser(eksArgs()), env); got.Profile != "legacy" || got.ValidUntil == nil {
		t.Fatalf("got %+v", got)
	}
	// AWS_CONFIG_FILE in the kubeconfig's env points elsewhere (as a tool
	// with its own AWS config might), with ~ for the home folder.
	write(t, filepath.Join(h, "tool", "aws-config"), "[profile client-a]\nsso_session = acme\n[sso-session acme]\nsso_start_url = https://acme.awsapps.com/start\n")
	got := Describe(awsUser(eksArgs(),
		clientcmdapi.ExecEnvVar{Name: "AWS_PROFILE", Value: "client-a"},
		clientcmdapi.ExecEnvVar{Name: "AWS_CONFIG_FILE", Value: "~/tool/aws-config"}), Env{Home: h})
	if got.Method != AWSSSO || got.ValidUntil == nil {
		t.Fatalf("own config file: got %+v", got)
	}
}

func TestWindowsCommandAndOtherMethods(t *testing.T) {
	h := home(t)
	win := &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{
		Command: `C:\Program Files\Amazon\AWSCLIV2\aws.exe`, Args: eksArgs("--profile", "acme-prod")}}
	if got := Describe(win, Env{Home: h}); got.Method != AWSSSO {
		t.Fatalf("aws.exe: got %+v", got)
	}
	cases := []struct {
		a    *clientcmdapi.AuthInfo
		want string
	}{
		{&clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: "kubelogin", Args: []string{"get-token"}}}, Azure},
		{&clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: "gke-gcloud-auth-plugin"}}, GCloud},
		{&clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: "my-helper"}}, Exec},
		{&clientcmdapi.AuthInfo{Token: "abc"}, Token},
		{&clientcmdapi.AuthInfo{ClientCertificateData: []byte("x")}, Cert},
		{&clientcmdapi.AuthInfo{}, None},
		{nil, None},
	}
	for _, c := range cases {
		if got := Describe(c.a, Env{Home: h}); got.Method != c.want {
			t.Errorf("got %+v, want %s", got, c.want)
		}
	}
}

func TestNoTokenEverReturned(t *testing.T) {
	h := home(t)
	got := Describe(awsUser(eksArgs("--profile", "acme-prod")), Env{Home: h})
	s := strings.ToLower(strings.Join([]string{got.Method, got.Profile, got.SSOSession, got.Note}, " "))
	if strings.Contains(s, "secret") {
		t.Fatalf("a token leaked: %+v", got)
	}
}

func TestEKSExec(t *testing.T) {
	a := &clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: `C:\Program Files\Amazon\AWSCLIV2\aws.exe`,
		Args: []string{"--region", "eu-west-1", "eks", "get-token", "--cluster-name", "shop", "--output", "json"},
		Env:  []clientcmdapi.ExecEnvVar{{Name: "AWS_PROFILE", Value: "dev"}}}}
	e, ok := EKSExec(a, "", nil)
	if !ok || e.Cluster != "shop" || e.Region != "eu-west-1" || !contains(e.Env, "AWS_PROFILE=dev") {
		t.Fatalf("%+v %v", e, ok)
	}
	a.Exec.Args = []string{"eks", "get-token", "--cluster-name=shop", "--profile", "ops"}
	a.Exec.Env = nil
	e, ok = EKSExec(a, "https://ABC123.gr7.ap-south-1.eks.amazonaws.com", func(string) string { return "" })
	if !ok || e.Region != "ap-south-1" || !contains(e.Env, "AWS_PROFILE=ops") || !contains(e.Env, "AWS_REGION=ap-south-1") {
		t.Fatalf("%+v", e)
	}
	if _, ok := EKSExec(&clientcmdapi.AuthInfo{Exec: &clientcmdapi.ExecConfig{Command: "kubelogin"}}, "", nil); ok {
		t.Fatal("kubelogin read as EKS")
	}
	if _, ok := EKSExec(&clientcmdapi.AuthInfo{Token: "x"}, "", nil); ok {
		t.Fatal("token read as EKS")
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
