// Package kube builds Kubernetes API clients for K-Vista.
//
// K-Vista works with any conformant cluster (EKS, AKS, GKE, on-prem). It
// authenticates with whatever the kubeconfig or in-cluster service account
// provides, so access is always bounded by the caller's Kubernetes RBAC.
package kube

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/magnuscloud/k-vista/internal/explore"
	"github.com/magnuscloud/k-vista/internal/inspect"
	"github.com/magnuscloud/k-vista/internal/metrics"
)

// Options selects which cluster to talk to.
type Options struct {
	// Kubeconfig is an explicit kubeconfig path. Empty means the default
	// loading rules ($KUBECONFIG, then ~/.kube/config).
	Kubeconfig string
	// Context overrides the kubeconfig's current-context.
	Context string
	// Extra kubeconfig files merged after the default ones (K-Vista's own
	// ~/.kvista/kubeconfig, written by `kvista aws configure`). Ignored when
	// Kubeconfig is set.
	Extra []string
	// Folder is a folder of kubeconfig files merged on top of the above,
	// each context named after its file (see LoadFolder). Never written to.
	Folder string
}

// Client bundles the typed clientset with metadata about the connection.
type Client struct {
	Clientset   kubernetes.Interface
	ContextName string
	Host        string
	// Config is the REST configuration the clientset was built from, for
	// clients of other kinds (discovery, dynamic) that share its credentials
	// and transport.
	Config *rest.Config
}

// New returns a client. It tries the kubeconfig first and falls back to the
// in-cluster service account when running inside a Pod.
func New(opts Options) (*Client, error) {
	cfg, ctxName, err := restConfig(opts)
	if err != nil {
		return nil, err
	}
	cfg.UserAgent = "kvista"
	// Conservative client-side rate limits: K-Vista is read-heavy and must
	// never put pressure on the API server it is diagnosing.
	cfg.QPS = 20
	cfg.Burst = 40

	if isLoopback(cfg.Host) {
		// An SSM tunnel: many large responses multiplexed over one HTTP/2
		// connection through it break with "stream error ... INTERNAL_ERROR".
		// One response per connection (HTTP/1.1) is what the tunnel carries well.
		cfg.TLSClientConfig.NextProtos = []string{"http/1.1"}
	}
	// The typed clients speak protobuf: a fraction of the size of JSON and
	// quicker to decode, which matters most for big pod lists over a tunnel.
	// cfg itself stays JSON for the explorer's dynamic and raw requests.
	pcfg := rest.CopyConfig(cfg)
	pcfg.AcceptContentTypes = "application/vnd.kubernetes.protobuf,application/json"
	pcfg.ContentType = "application/vnd.kubernetes.protobuf"
	cs, err := kubernetes.NewForConfig(pcfg)
	if err != nil {
		return nil, fmt.Errorf("creating clientset: %w", err)
	}
	return &Client{Clientset: cs, ContextName: ctxName, Host: cfg.Host, Config: cfg}, nil
}

func loader(opts Options) clientcmd.ClientConfig {
	cc, _ := load(opts)
	return cc
}

// load builds the client config and, when a kubeconfig folder is set, the
// file each folder context came from.
func load(opts Options) (clientcmd.ClientConfig, *Folder) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	if opts.Kubeconfig != "" {
		rules.ExplicitPath = opts.Kubeconfig
	} else {
		rules.Precedence = append(rules.Precedence, opts.Extra...)
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: opts.Context}
	deferred := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides)
	if opts.Folder == "" {
		return deferred, nil
	}
	base, err := rules.Load()
	if err != nil {
		return deferred, nil // reports the same error
	}
	taken := map[string]bool{}
	for n := range base.Contexts {
		taken[n] = true
	}
	f, err := LoadFolder(opts.Folder, taken)
	if err != nil || len(f.Config.Contexts) == 0 {
		return deferred, f
	}
	merged := mergeFolder(base, f)
	return clientcmd.NewNonInteractiveClientConfig(*merged, "", overrides, nil), f
}

// Context is a kubeconfig context K-Vista can switch to.
type Context struct {
	Name      string `json:"name"`
	Cluster   string `json:"cluster"`
	Server    string `json:"server"`
	Namespace string `json:"namespace,omitempty"`
	Current   bool   `json:"current"`
	// File is the kubeconfig folder file the context came from, and
	// Original its name in that file; both empty for other contexts.
	File     string `json:"file,omitempty"`
	Original string `json:"original,omitempty"`
}

// Contexts lists the contexts in the merged kubeconfig, sorted by name,
// and the name of the current one.
func Contexts(opts Options) ([]Context, string, error) {
	cc, folder := load(opts)
	raw, err := cc.RawConfig()
	if err != nil {
		return nil, "", fmt.Errorf("loading kubeconfig: %w", err)
	}
	current := raw.CurrentContext
	if opts.Context != "" {
		current = opts.Context
	}
	out := make([]Context, 0, len(raw.Contexts))
	for name, c := range raw.Contexts {
		ctx := Context{Name: name, Cluster: c.Cluster, Namespace: c.Namespace, Current: name == current}
		if cl, ok := raw.Clusters[c.Cluster]; ok {
			ctx.Server = cl.Server
		}
		if folder != nil {
			ctx.File, ctx.Original = folder.Origin[name], folder.Original[name]
		}
		out = append(out, ctx)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, current, nil
}

func restConfig(opts Options) (*rest.Config, string, error) {
	loader := loader(opts)

	cfg, err := loader.ClientConfig()
	if err == nil {
		raw, _ := loader.RawConfig()
		name := raw.CurrentContext
		if opts.Context != "" {
			name = opts.Context
		}
		return cfg, name, nil
	}

	// Fall back to in-cluster config only when no kubeconfig was requested.
	if opts.Kubeconfig == "" && os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		inCluster, icErr := rest.InClusterConfig()
		if icErr == nil {
			return inCluster, "in-cluster", nil
		}
	}
	if clientcmd.IsEmptyConfig(err) {
		return nil, "", ErrNoKubeconfig
	}
	return nil, "", fmt.Errorf("loading kubeconfig: %w", err)
}

// ErrNoKubeconfig means no kubeconfig was found and K-Vista is not running
// inside a cluster, so there is nothing to connect to.
var ErrNoKubeconfig = errors.New("no Kubernetes cluster configured: no kubeconfig found " +
	"(connect your EKS clusters with Connect AWS in the UI or `kvista aws login`, set KUBECONFIG, " +
	"pass --kubeconfig or --context, or use --demo for the sample cluster)")

// isLoopback reports whether the API server address is this machine, as it
// is for a cluster reached through a local SSM tunnel.
func isLoopback(host string) bool {
	u, err := url.Parse(host)
	if err != nil || u.Host == "" {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// Inspector returns the read-only inspector for this connection, with the
// resource explorer attached.
func (c *Client) Inspector() *inspect.Inspector {
	in := inspect.New(c.Clientset, c.ContextName, c.Host)
	if c.Config != nil {
		if be, err := explore.NewKubeBackend(c.Config); err == nil {
			in.WithExplorer(explore.New(be))
		}
		if hc, err := rest.HTTPClientFor(c.Config); err == nil {
			if base, _, err := rest.DefaultServerUrlFor(c.Config); err == nil {
				in.WithCharts(metrics.New(c.ContextName, hc, base, metrics.DefaultConfig()))
			}
		}
	}
	return in
}

// IsLoopback reports whether an API server URL points at this machine, as
// one reached through a local tunnel does.
func IsLoopback(host string) bool { return isLoopback(host) }

// ReadFolder loads opts.Folder the way the connection does, with the names
// its contexts get beside the person's own kubeconfig.
func ReadFolder(opts Options) (*Folder, error) {
	if opts.Folder == "" {
		return nil, errors.New("no kubeconfig folder set")
	}
	f2 := opts.Folder
	opts.Folder = ""
	taken := map[string]bool{}
	if raw, err := loader(opts).RawConfig(); err == nil {
		for n := range raw.Contexts {
			taken[n] = true
		}
	}
	return LoadFolder(f2, taken)
}
