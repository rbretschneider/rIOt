// Command badlauncher is a fixture that stands in for riot-launcher in the
// end-to-end tests of the installer scripts (AGENT-UPDATE-001 AC-032). It
// accepts every step of the install (verify, version, check, stage) and then
// never comes up: run exits at once, and wait ends as chosen at build time.
// With -X main.checkExit=N the full check (after the launcher is installed)
// fails with N, to prove the way back from a failed upgrade.
//
//	go build -ldflags "-X main.version=9.0.1 -X main.waitExit=10" ./test/e2e/badlauncher
//
// It changes nothing on the machine. It must never be started outside the
// end-to-end tests.
package main

import (
	"fmt"
	"os"
	"strconv"
)

var (
	version  = "dev"
	waitExit = "12"
	// checkExit is the exit code of the full check (without --before-install).
	// 0 accepts it. The check before the install is always accepted.
	checkExit = "0"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version":
		fmt.Println(version)
	case "verify":
		// accepted
	case "check":
		full := true
		for _, a := range os.Args[2:] {
			if a == "--before-install" {
				full = false
			}
		}
		if code, err := strconv.Atoi(checkExit); full && err == nil && code != 0 {
			fmt.Fprintln(os.Stderr, "badlauncher: the full check fails")
			os.Exit(code)
		}
	case "stage":
		fmt.Println("staged 00000000000000000000000000000001")
	case "wait":
		code, err := strconv.Atoi(waitExit)
		if err != nil {
			code = 12
		}
		fmt.Fprintln(os.Stderr, "badlauncher: no agent comes up")
		os.Exit(code)
	case "run":
		fmt.Fprintln(os.Stderr, "badlauncher: cannot run")
		os.Exit(1)
	default:
		os.Exit(2)
	}
}
