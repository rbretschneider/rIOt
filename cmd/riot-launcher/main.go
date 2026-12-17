// Command riot-launcher starts the agent on macOS and Windows, restarts it,
// swaps verified releases and rolls back (AGENT-UPDATE-001).
package main

import (
	"os"

	"github.com/DesyncTheThird/rIOt/internal/launcher"
)

var version = "dev"

func main() {
	os.Exit(launcher.Main(os.Args[1:], os.Stdout, os.Stderr, version))
}
