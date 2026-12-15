// Command kvista is the K-Vista CLI and API server.
package main

import (
	"os"

	"github.com/magnuscloud/kvista/internal/cli"
)

func main() {
	if err := cli.NewRootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
