// Package cli implements the kvista command-line interface.
package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/k-vista/internal/apphome"
	"github.com/magnuscloud/k-vista/internal/connect"
	"github.com/magnuscloud/k-vista/internal/demo"
	"github.com/magnuscloud/k-vista/internal/inspect"
	"github.com/magnuscloud/k-vista/internal/kube"
	"github.com/magnuscloud/k-vista/internal/onboard"
	"github.com/magnuscloud/k-vista/internal/version"
)

// globalOptions are flags shared by every subcommand.
type globalOptions struct {
	kubeconfig string
	kubeDir    string
	context    string
	output     string
	timeout    time.Duration
	demo       bool

	conn *connect.Manager // set by inspector(); closed by closeConn()
}

// NewRootCommand builds the full command tree.
func NewRootCommand() *cobra.Command {
	g := &globalOptions{}
	root := &cobra.Command{
		Use:   "kvista",
		Short: "K-Vista: Intelligent Kubernetes Operations",
		Long: `K-Vista connects to a Kubernetes cluster, assesses its health and helps
engineers find the root cause of operational problems.

Phase 1 is strictly read-only: K-Vista never modifies your cluster.`,
		SilenceUsage: true,
		Version:      version.Build(),
		PersistentPreRunE: func(*cobra.Command, []string) error {
			if g.kubeconfig != "" && g.kubeDir != "" {
				return errors.New("use either --kubeconfig (one file) or --kubeconfig-dir (a folder), not both")
			}
			return nil
		},
	}
	root.SetVersionTemplate("kvista {{.Version}}\n")
	pf := root.PersistentFlags()
	pf.StringVar(&g.kubeconfig, "kubeconfig", "", "path to one kubeconfig file, used instead of the kubeconfig folder for this run (defaults to $KUBECONFIG or ~/.kube/config, plus ~/.kvista/kubeconfig, when no folder is set)")
	pf.StringVar(&g.kubeDir, "kubeconfig-dir", "", "folder of kubeconfig files, one cluster per file; while set, only its clusters are used (or $"+kube.FolderEnv+"; set in the UI under Kubeconfig folder)")
	pf.StringVar(&g.context, "context", "", "kubeconfig context to use")
	pf.StringVarP(&g.output, "output", "o", "table", "output format: table or json")
	pf.DurationVar(&g.timeout, "timeout", 30*time.Second, "timeout for cluster requests")
	pf.BoolVar(&g.demo, "demo", false, "use a built-in synthetic sample cluster instead of a real one")

	root.AddCommand(
		newHealthCommand(g),
		newNodesCommand(g),
		newPodsCommand(g),
		newDeploymentsCommand(g),
		newEventsCommand(g),
		newRCACommand(g),
		newReportCommand(g),
		newAssessCommand(g),
		newFinOpsCommand(g),
		newClustersCommand(g),
		newServeCommand(g),
		newAWSCommand(g),
		newContextsCommand(g),
		newTunnelCommand(g),
		newVersionCommand(),
	)
	return root
}

func (g *globalOptions) kubeOptions() kube.Options {
	dir, _ := g.kubeFolder()
	return kube.Options{Kubeconfig: g.kubeconfig, Context: g.context, Folder: dir}
}

// kubeFolder is the kubeconfig folder, the only source of clusters while
// it is set, and where it was set:
// --kubeconfig-dir, $KVISTA_KUBECONFIG_DIR or the one saved in the UI.
func (g *globalOptions) kubeFolder() (dir, source string) {
	home, _ := apphome.Dir()
	return kube.ResolveFolder(g.kubeDir, home)
}

// demoClient is the synthetic demo cluster.
func demoClient() *kube.Client {
	return &kube.Client{Clientset: demo.Clientset(), ContextName: demo.ContextName, Host: "in-memory (synthetic data)"}
}

// inspector connects to the cluster selected by the global flags,
// including contexts written by `kvista aws configure` (opening their SSM
// tunnel when they need one). Call closeConn when done.
func (g *globalOptions) inspector() (*inspect.Inspector, error) {
	if g.demo {
		c := demoClient()
		return demo.Wire(inspect.New(c.Clientset, c.ContextName, c.Host), c.Clientset), nil
	}
	paths, err := onboard.DefaultPaths()
	if err != nil {
		return nil, err
	}
	g.conn = connect.New(g.kubeOptions(), paths, nil)
	ctx, cancel := context.WithTimeout(context.Background(), g.timeout+60*time.Second)
	defer cancel()
	if err := g.conn.Use(ctx, g.context); err != nil {
		return nil, err
	}
	return g.conn.Current()
}

func (g *globalOptions) closeConn() {
	if g.conn != nil {
		g.conn.Close()
	}
}

func (g *globalOptions) ctx(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, g.timeout)
}

func (g *globalOptions) validateOutput() error {
	if g.output != "table" && g.output != "json" {
		return fmt.Errorf("unsupported output %q (use table or json)", g.output)
	}
	return nil
}
