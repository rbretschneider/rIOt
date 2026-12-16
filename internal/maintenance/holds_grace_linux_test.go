//go:build linux

package maintenance

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHold_PD_AC079_RunHoldCommandUsesTheShortGrace proves that RunHoldCommand
// really uses SplitHoldTime: SplitHoldTime has its own pure test, but nothing else
// would notice if the call went back to the 90 s package-run grace (QA D1).
//
// A stand-in apt-mark records how long after its start it receives SIGTERM, and
// exits. With 30 s left, the work ends after 30 - 10 (grace) - 5 (drain) = 15 s.
// The package-run grace would have halved the time (15 s of grace), so the
// signal would have come after 10 s. The stand-in replaces /usr/bin/apt-mark, so
// the test runs only in a disposable root container that asks for it with
// RIOT_REPLACE_APT_TOOLS=1. It takes about 15 s of real time: the deadline is the
// quantity under test, and it runs on the real clock.
func TestHold_PD_AC079_RunHoldCommandUsesTheShortGrace(t *testing.T) {
	if os.Getenv("RIOT_REPLACE_APT_TOOLS") != "1" || os.Geteuid() != 0 {
		t.Skip("[AC-079] needs a disposable root container and RIOT_REPLACE_APT_TOOLS=1: it replaces /usr/bin/apt-mark")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("[AC-079] not a Docker container; the test replaces /usr/bin/apt-mark")
	}
	const marker = "/tmp/riot-hold-grace-term"
	standIn := `#!/bin/sh
start=$(date +%s%N)
trap 'end=$(date +%s%N); echo $(( (end - start) / 1000000 )) > ` + marker + `; exit 0' TERM
while :; do sleep 0.2; done
`
	_ = os.Remove("/usr/bin/apt-mark")
	if err := os.WriteFile("/usr/bin/apt-mark", []byte(standIn), 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(marker)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	began := time.Now()
	_, _ = RunHoldCommand(ctx, "/usr/bin/apt-mark", "showhold")
	took := time.Since(began)
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("[AC-079] the stand-in never saw SIGTERM: %v (the call took %v)", err, took)
	}
	ms, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("[AC-079] unreadable marker %q: %v", data, err)
	}
	t.Logf("SIGTERM %.1f s after the start, the call took %v", float64(ms)/1000, took)
	if ms < 13000 || ms > 17500 {
		t.Errorf("[AC-079] SIGTERM after %.1f s; the short grace (10 s) gives about 15 s of work with 30 s left, the package-run split would give 10 s", float64(ms)/1000)
	}
}
