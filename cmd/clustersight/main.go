// Command clustersight is the ClusterSight CLI and API server.
package main

import (
	"os"

	"github.com/magnuscloud/clustersight/internal/cli"
)

func main() {
	if err := cli.NewRootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
