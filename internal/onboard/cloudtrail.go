package onboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// CloudTrail reads an account's management events with
// cloudtrail:LookupEvents (read-only; CloudTrail keeps 90 days of them in
// every account without any trail set up).
type CloudTrail struct {
	creds aws.CredentialsProvider
	hc    *http.Client
	url   string        // endpoint override, for tests
	pause time.Duration // between calls: LookupEvents allows 2 a second
}

// NewCloudTrail returns a CloudTrail reader that signs with creds.
func NewCloudTrail(creds aws.CredentialsProvider) *CloudTrail {
	return &CloudTrail{creds: creds, hc: &http.Client{Timeout: 30 * time.Second}, pause: 600 * time.Millisecond}
}

// TrailEvent is one CloudTrail management event that changed something.
type TrailEvent struct {
	Time      time.Time
	Name      string // e.g. UpdateNodegroupVersion
	Source    string // e.g. eks.amazonaws.com
	User      string
	Resources []string // type:name
	// Error is the error code when the call failed.
	Error string
	// Params are the request's string parameters (names of things, never
	// bodies), for matching events to a cluster.
	Params map[string]string
}

// TrailLookup is one LookupEvents attribute: ResourceName, EventSource,
// EventName, ResourceType, Username or EventId.
type TrailLookup struct{ Key, Value string }

// Writes returns the events that changed something (ReadOnly false) in a
// region between from and to that match the lookup, newest first, at most
// max of them.
func (c *CloudTrail) Writes(ctx context.Context, region string, l TrailLookup, from, to time.Time, max int) ([]TrailEvent, error) {
	r := newRPC(accountConfig(region, c.creds), "cloudtrail")
	r.client, r.url = c.hc, c.url
	var out []TrailEvent
	next := ""
	for page := 0; page < 10 && len(out) < max; page++ {
		if page > 0 && c.pause > 0 {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(c.pause):
			}
		}
		in := map[string]any{
			"LookupAttributes": []map[string]string{{"AttributeKey": l.Key, "AttributeValue": l.Value}},
			"StartTime":        from.Unix(),
			"EndTime":          to.Unix(),
			"MaxResults":       50,
		}
		if next != "" {
			in["NextToken"] = next
		}
		body, _ := json.Marshal(in)
		b, err := r.send(ctx, body, http.Header{
			"Content-Type": {"application/x-amz-json-1.1"},
			"X-Amz-Target": {"com.amazonaws.cloudtrail.v20131101.CloudTrail_20131101.LookupEvents"},
		})
		if err != nil {
			return out, err
		}
		evs, tok, err := parseLookup(b)
		if err != nil {
			return out, err
		}
		for _, e := range evs {
			if len(out) < max {
				out = append(out, e)
			}
		}
		if next = tok; next == "" {
			break
		}
	}
	return out, nil
}

func parseLookup(b []byte) ([]TrailEvent, string, error) {
	var res struct {
		Events []struct {
			EventName   string  `json:"EventName"`
			EventSource string  `json:"EventSource"`
			EventTime   float64 `json:"EventTime"`
			ReadOnly    string  `json:"ReadOnly"`
			Username    string  `json:"Username"`
			Resources   []struct {
				ResourceType string `json:"ResourceType"`
				ResourceName string `json:"ResourceName"`
			} `json:"Resources"`
			CloudTrailEvent string `json:"CloudTrailEvent"`
		} `json:"Events"`
		NextToken string `json:"NextToken"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, "", fmt.Errorf("reading the CloudTrail response: %w", err)
	}
	var out []TrailEvent
	for _, e := range res.Events {
		if e.ReadOnly == "true" {
			continue
		}
		sec, frac := math.Modf(e.EventTime)
		te := TrailEvent{Time: time.Unix(int64(sec), int64(frac*1e9)).UTC(), Name: e.EventName, Source: e.EventSource, User: e.Username, Params: map[string]string{}}
		for _, r := range e.Resources {
			te.Resources = append(te.Resources, r.ResourceType+":"+r.ResourceName)
		}
		var detail struct {
			ErrorCode         string         `json:"errorCode"`
			RequestParameters map[string]any `json:"requestParameters"`
			UserIdentity      struct {
				Arn string `json:"arn"`
			} `json:"userIdentity"`
		}
		if json.Unmarshal([]byte(e.CloudTrailEvent), &detail) == nil {
			te.Error = detail.ErrorCode
			for k, v := range detail.RequestParameters {
				if s, ok := v.(string); ok && len(s) <= 256 {
					te.Params[k] = s
				}
			}
			if te.User == "" {
				te.User = detail.UserIdentity.Arn
			}
		}
		out = append(out, te)
	}
	return out, res.NextToken, nil
}

// CLICredentials signs AWS calls with the AWS CLI's own sign-in, through
// `aws configure export-credentials` (AWS CLI 2.9 or later). env holds the
// variables a kubeconfig's exec entry sets (AWS_PROFILE and the like). The
// credentials are kept in memory only.
func CLICredentials(env []string) aws.CredentialsProvider {
	return aws.NewCredentialsCache(aws.CredentialsProviderFunc(func(ctx context.Context) (aws.Credentials, error) {
		cli := LookTool("aws")
		if cli == "" {
			return aws.Credentials{}, errors.New("the AWS CLI was not found")
		}
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, "configure", "export-credentials", "--format", "process")
		cmd.Env = append(os.Environ(), env...)
		hideWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			msg := strings.TrimSpace(stderr.String())
			if ssoExpiredText(msg) {
				return aws.Credentials{}, errors.New("the AWS sign-in for this cluster has expired: sign in again (aws sso login)")
			}
			if msg == "" {
				msg = err.Error()
			}
			return aws.Credentials{}, fmt.Errorf("the AWS CLI could not give credentials: %s", firstLine(msg))
		}
		return parseProcessCredentials(out)
	}))
}

func parseProcessCredentials(b []byte) (aws.Credentials, error) {
	var p struct {
		AccessKeyID     string `json:"AccessKeyId"`
		SecretAccessKey string `json:"SecretAccessKey"`
		SessionToken    string `json:"SessionToken"`
		Expiration      string `json:"Expiration"`
	}
	if err := json.Unmarshal(b, &p); err != nil || p.AccessKeyID == "" {
		return aws.Credentials{}, errors.New("the AWS CLI gave no credentials")
	}
	c := aws.Credentials{AccessKeyID: p.AccessKeyID, SecretAccessKey: p.SecretAccessKey, SessionToken: p.SessionToken, Source: "aws configure export-credentials"}
	if t, err := time.Parse(time.RFC3339, p.Expiration); err == nil {
		c.CanExpire, c.Expires = true, t
	}
	return c, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
