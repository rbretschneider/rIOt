// Command badagent is a fixture that stands in for riot-agent in the
// end-to-end self-update tests (AGENT-UPDATE-001). It is built with a version
// and a behaviour:
//
//	go build -ldflags "-X main.version=9.0.4 -X main.mode=crash" ./test/e2e/badagent
//
// Modes:
//
//	crash   exits 1 at once (a version that cannot start)
//	silent  runs and never contacts the server; ends when its stdin ends,
//	        like the real agent does when the launcher stops it
//
// The program does nothing else: it opens no network connection and writes no
// file. It must never be started outside the end-to-end tests.
package main

import (
	"fmt"
	"io"
	"os"
)

var (
	version = "dev"
	mode    = "crash"
)

func main() {
	fmt.Fprintf(os.Stderr, "badagent %s mode=%s\n", version, mode)
	switch mode {
	case "crash":
		os.Exit(1)
	case "silent":
		// Block until the launcher closes stdin, then end cleanly.
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "badagent: unknown mode %q\n", mode)
		os.Exit(2)
	}
}
