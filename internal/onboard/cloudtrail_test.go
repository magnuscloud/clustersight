package onboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestCloudTrailWrites(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if got := r.Header.Get("X-Amz-Target"); !strings.HasSuffix(got, ".LookupEvents") {
			t.Errorf("target %q", got)
		}
		if !strings.Contains(r.Header.Get("Authorization"), "/cloudtrail/aws4_request") {
			t.Errorf("not signed for cloudtrail: %q", r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		var in struct {
			LookupAttributes []map[string]string
			NextToken        string
		}
		_ = json.Unmarshal(b, &in)
		if in.LookupAttributes[0]["AttributeKey"] != "EventSource" || in.LookupAttributes[0]["AttributeValue"] != "eks.amazonaws.com" {
			t.Errorf("lookup %v", in.LookupAttributes)
		}
		if in.NextToken == "" {
			_, _ = w.Write([]byte(`{"NextToken":"p2","Events":[
			 {"EventName":"DescribeCluster","EventSource":"eks.amazonaws.com","EventTime":1797508800,"ReadOnly":"true"},
			 {"EventName":"UpdateNodegroupVersion","EventSource":"eks.amazonaws.com","EventTime":1797505200.5,"ReadOnly":"false","Username":"alice",
			  "Resources":[{"ResourceType":"AWS::EKS::Nodegroup","ResourceName":"ng-1"}],
			  "CloudTrailEvent":"{\"requestParameters\":{\"name\":\"shop\",\"nodegroupName\":\"ng-1\",\"config\":{\"x\":1}}}"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"Events":[{"EventName":"UpdateClusterConfig","EventSource":"eks.amazonaws.com","EventTime":1797500000,"ReadOnly":"false",
			"CloudTrailEvent":"{\"errorCode\":\"AccessDenied\",\"userIdentity\":{\"arn\":\"arn:aws:sts::1:assumed-role/x/bob\"},\"requestParameters\":{\"name\":\"shop\"}}"}]}`))
	}))
	defer srv.Close()
	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}, nil
	})
	ct := &CloudTrail{creds: creds, hc: srv.Client(), url: srv.URL}
	evs, err := ct.Writes(context.Background(), "eu-west-1", TrailLookup{"EventSource", "eks.amazonaws.com"}, time.Now().Add(-time.Hour), time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(evs) != 2 {
		t.Fatalf("calls %d, events %+v", calls, evs)
	}
	e := evs[0]
	if e.Name != "UpdateNodegroupVersion" || e.User != "alice" || e.Params["name"] != "shop" || e.Params["config"] != "" || e.Resources[0] != "AWS::EKS::Nodegroup:ng-1" {
		t.Fatalf("event %+v", e)
	}
	if !e.Time.Equal(time.Unix(1797505200, 5e8)) {
		t.Fatalf("time %v", e.Time)
	}
	if evs[1].Error != "AccessDenied" || evs[1].User != "arn:aws:sts::1:assumed-role/x/bob" {
		t.Fatalf("second %+v", evs[1])
	}
}

func TestCloudTrailDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"__type":"AccessDeniedException","Message":"not allowed"}`))
	}))
	defer srv.Close()
	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}, nil
	})
	ct := &CloudTrail{creds: creds, hc: srv.Client(), url: srv.URL}
	_, err := ct.Writes(context.Background(), "eu-west-1", TrailLookup{"ResourceName", "i-1"}, time.Now().Add(-time.Hour), time.Now(), 10)
	if !IsAccessDenied(err) {
		t.Fatalf("err %v", err)
	}
}

func TestParseProcessCredentials(t *testing.T) {
	c, err := parseProcessCredentials([]byte(`{"Version":1,"AccessKeyId":"ASIAX","SecretAccessKey":"s","SessionToken":"t","Expiration":"2026-12-17T12:00:00+00:00"}`))
	if err != nil || c.AccessKeyID != "ASIAX" || !c.CanExpire {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := parseProcessCredentials([]byte(`{}`)); err == nil {
		t.Fatal("empty credentials accepted")
	}
}
