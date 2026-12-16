//go:build linux && aptfixture

package maintenance

import (
	"os"
	"testing"
)

// The real-apt tests of the plan library change /etc/apt and package state, so
// they run only in a disposable Debian container as root:
//
//	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -tags aptfixture ./internal/maintenance
//	docker run --rm --network none -e RIOT_APT_FIXTURE=1 -v ...:/t:ro debian:trixie-slim /t/maintenance.test -test.run '^TestApt_'
func requireDisposableContainer(t *testing.T) {
	t.Helper()
	if os.Getenv("RIOT_APT_FIXTURE") != "1" {
		t.Skip("RIOT_APT_FIXTURE=1 is required: this test changes /etc/apt and package state")
	}
	if os.Geteuid() != 0 {
		t.Skip("the apt fixture needs root")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("the apt fixture runs only inside a disposable Docker container")
	}
}
