package connect

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/magnuscloud/k-vista/internal/azsignin"
	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/onboard"
	"github.com/magnuscloud/k-vista/internal/rca"
	"github.com/magnuscloud/k-vista/internal/signin"
)

// Timeline reads the "what changed" history of one workload on the current
// cluster, from the cluster, its Prometheus and the cloud account's change
// history where K-Vista can sign in to it. Everything is read on demand;
// nothing is stored on this machine.
func (m *Manager) Timeline(ctx context.Context, t rca.Target, window time.Duration) (*rca.Timeline, error) {
	in, err := m.Current()
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	var cluster *onboard.Cluster
	if m.active != nil {
		cluster = m.active.cluster
	}
	m.mu.RUnlock()
	o := rca.TimelineOptions{Context: in.ContextName(), Window: window}
	if c := in.Charts(); c != nil {
		o.Metrics = c
	}
	o.Cloud, o.Skipped = m.cloudHistories(in.ContextName(), cluster)
	return rca.BuildTimeline(ctx, in, t, o)
}

// cloudHistories picks the cloud change history for a context: AWS
// CloudTrail for EKS clusters K-Vista or the AWS CLI can sign in to, the
// Azure Activity Log for AKS clusters K-Vista's Azure sign-in found.
func (m *Manager) cloudHistories(name string, cluster *onboard.Cluster) ([]rca.CloudHistory, []rca.SourceInfo) {
	trail := rca.SourceInfo{Name: "cloudtrail", Label: "AWS CloudTrail", State: rca.StateSkipped}
	activity := rca.SourceInfo{Name: "activitylog", Label: "Azure Activity Log", State: rca.StateSkipped}
	if az, ok := m.azureFor(name); ok {
		return []rca.CloudHistory{azureHistory{api: az.st.api, sess: az.st.sess, cl: az.cluster}}, nil
	}
	if cluster != nil {
		creds, err := onboard.ClusterCredentials(m.paths, *cluster)
		if err != nil {
			trail.State, trail.Note = rca.StateUnavailable, err.Error()
			return nil, []rca.SourceInfo{trail}
		}
		return []rca.CloudHistory{newAWSHistory(creds, cluster.Name, cluster.Region)}, nil
	}
	auth, server, err := kube.AuthFor(m.KubeOptions(), name)
	if err != nil {
		return nil, nil
	}
	if e, ok := signin.EKSExec(auth, server, os.Getenv); ok {
		if e.Region == "" {
			trail.State, trail.Note = rca.StateUnavailable, "K-Vista could not tell this EKS cluster's region from the kubeconfig."
			return nil, []rca.SourceInfo{trail}
		}
		return []rca.CloudHistory{newAWSHistory(onboard.CLICredentials(e.Env), e.Cluster, e.Region)}, nil
	}
	switch signin.Describe(auth, signin.Default()).Method {
	case signin.Azure:
		activity.Note = "Sign in to Azure in K-Vista (Manage > Kubeconfig folder > Azure sign-in) to read this cluster's Activity Log."
		return nil, []rca.SourceInfo{activity}
	case signin.AWS, signin.AWSSSO, signin.AWSKeys, signin.AWSProcess:
		trail.Note = "K-Vista could not tell which EKS cluster this kubeconfig signs in to, so CloudTrail was not read."
		return nil, []rca.SourceInfo{trail}
	}
	return nil, []rca.SourceInfo{{Name: "cloud", Label: "Cloud change history", State: rca.StateSkipped,
		Note: "This cluster does not sign in through AWS or Azure, so no cloud history was read."}}
}

// ---- AWS CloudTrail --------------------------------------------------------

type awsHistory struct {
	ct              *onboard.CloudTrail
	cluster, region string
}

func newAWSHistory(creds aws.CredentialsProvider, cluster, region string) awsHistory {
	return awsHistory{ct: onboard.NewCloudTrail(creds), cluster: cluster, region: region}
}

func (awsHistory) Name() string  { return "cloudtrail" }
func (awsHistory) Label() string { return "AWS CloudTrail" }

const (
	maxTrailPerLookup = 150
	maxInstances      = 3
)

// Changes reads the EKS calls on the cluster, the calls on the nodes'
// instances, and the Auto Scaling calls on its managed node groups.
func (h awsHistory) Changes(ctx context.Context, q rca.CloudQuery) ([]rca.Entry, error) {
	type lookup struct {
		l    onboard.TrailLookup
		keep func(onboard.TrailEvent) (string, bool)
	}
	lookups := []lookup{{l: onboard.TrailLookup{Key: "EventSource", Value: "eks.amazonaws.com"}, keep: func(e onboard.TrailEvent) (string, bool) {
		if e.Params["name"] == h.cluster || e.Params["clusterName"] == h.cluster {
			if ng := e.Params["nodegroupName"]; ng != "" {
				return "Node group " + ng, true
			}
			return "EKS cluster " + h.cluster, true
		}
		return "", false
	}}}
	groups := map[string]bool{}
	n := 0
	for _, node := range q.Nodes {
		if ng := node.Labels["eks.amazonaws.com/nodegroup"]; ng != "" {
			groups[ng] = true
		}
		id := instanceID(node.ProviderID)
		if id == "" || n == maxInstances {
			continue
		}
		n++
		name := node.Name
		lookups = append(lookups, lookup{l: onboard.TrailLookup{Key: "ResourceName", Value: id}, keep: func(onboard.TrailEvent) (string, bool) {
			return "Instance " + id + " (node " + name + ")", true
		}})
	}
	if len(groups) > 0 {
		lookups = append(lookups, lookup{l: onboard.TrailLookup{Key: "EventSource", Value: "autoscaling.amazonaws.com"}, keep: func(e onboard.TrailEvent) (string, bool) {
			asg := e.Params["autoScalingGroupName"]
			for ng := range groups {
				if strings.HasPrefix(asg, "eks-"+ng+"-") {
					return "Node group " + ng + " (Auto Scaling)", true
				}
			}
			return "", false
		}})
	}
	var out []rca.Entry
	seen := map[string]bool{}
	for _, lk := range lookups {
		evs, err := h.ct.Writes(ctx, h.region, lk.l, q.From, q.To, maxTrailPerLookup)
		if err != nil {
			if onboard.IsAccessDenied(err) {
				return out, &rca.SourceError{State: rca.StateDenied, Note: "No permission for cloudtrail:LookupEvents with this AWS sign-in."}
			}
			return out, &rca.SourceError{State: rca.StateUnavailable, Note: "CloudTrail could not be read: " + err.Error()}
		}
		for _, e := range evs {
			obj, ok := lk.keep(e)
			key := e.Time.String() + e.Name + obj
			if !ok || seen[key] {
				continue
			}
			seen[key] = true
			en := rca.Entry{At: e.Time, Source: "cloudtrail", Kind: rca.KindChange, Object: obj, Title: e.Name, Actor: e.User, Detail: "AWS " + strings.TrimSuffix(e.Source, ".amazonaws.com") + " call"}
			if e.Error != "" {
				en.Kind, en.Detail = rca.KindInfo, en.Detail+" that failed: "+e.Error
			}
			out = append(out, en)
		}
	}
	return out, nil
}

// instanceID reads the EC2 instance from a node's provider ID
// (aws:///eu-west-1a/i-0abc).
func instanceID(providerID string) string {
	if !strings.HasPrefix(providerID, "aws://") {
		return ""
	}
	id := providerID[strings.LastIndex(providerID, "/")+1:]
	if !strings.HasPrefix(id, "i-") {
		return ""
	}
	return id
}

// ---- Azure Activity Log ----------------------------------------------------

type azureHistory struct {
	api  *azsignin.Client
	sess *azsignin.Session
	cl   azsignin.Cluster
}

func (azureHistory) Name() string  { return "activitylog" }
func (azureHistory) Label() string { return "Azure Activity Log" }

const maxActivity = 200

// Changes reads the Activity Log for the cluster resource and for the
// resource group that holds its nodes.
func (h azureHistory) Changes(ctx context.Context, q rca.CloudQuery) ([]rca.Entry, error) {
	evs, err := h.api.ActivityLog(ctx, h.sess, h.cl.Subscription, h.cl.ID, "", q.From, q.To, maxActivity)
	if err == nil && h.cl.NodeResourceGroup != "" {
		var more []azsignin.ActivityEvent
		more, err = h.api.ActivityLog(ctx, h.sess, h.cl.Subscription, "", h.cl.NodeResourceGroup, q.From, q.To, maxActivity)
		evs = append(evs, more...)
	}
	var out []rca.Entry
	for _, e := range evs {
		en := rca.Entry{At: e.Time, Source: "activitylog", Kind: rca.KindChange, Object: shortResource(e.Resource), Title: e.Name, Actor: e.Caller, Detail: e.Operation}
		if en.Title == "" {
			en.Title = e.Operation
		}
		if e.Status == "Failed" {
			en.Kind, en.Title = rca.KindInfo, en.Title+" (failed)"
		}
		out = append(out, en)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	if err != nil {
		if errors.Is(err, azsignin.ErrSessionExpired) {
			return out, &rca.SourceError{State: rca.StateUnavailable, Note: "The Azure sign-in has expired: sign in again in K-Vista."}
		}
		if s := err.Error(); strings.Contains(s, "403") || strings.Contains(s, "AuthorizationFailed") {
			return out, &rca.SourceError{State: rca.StateDenied, Note: "No permission to read the Activity Log (Reader on the subscription or resource group covers it)."}
		}
		return out, &rca.SourceError{State: rca.StateUnavailable, Note: "The Activity Log could not be read: " + err.Error()}
	}
	return out, nil
}

// shortResource keeps the last type/name pair of an ARM id.
func shortResource(id string) string {
	parts := strings.Split(strings.Trim(id, "/"), "/")
	if len(parts) >= 2 {
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	return id
}
