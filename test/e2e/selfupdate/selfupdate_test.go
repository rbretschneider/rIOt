//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"testing"
	"time"
)

// TestSelfUpdate runs the scenarios in a fixed order on ONE installation, so
// the run stays within the 70 minute test limit (85 minute job limit) per
// system: the fixed waits alone add up to about 30 minutes. A trial takes about two
// minutes of real time (60 s settle time, 2 minute minimum confirmation) and
// building a new installation for every scenario would repeat it.
//
// Each phase prints its progress, and dumps launcher and agent logs, state
// files and the start entry when it fails. A failed phase stops the run,
// because the later phases depend on its result.
func TestSelfUpdate(t *testing.T) {
	wipe(t) // a GitHub runner is clean; this keeps a re-run honest
	t.Cleanup(func() { wipe(t) })

	phases := []struct {
		name string
		run  func(*testing.T)
	}{
		{"1 today's layout: refusals, failed moves, the move, repeat and upgrade (AC-031 to AC-036)", phaseInstall},
		{"2 automatic and command updates (AC-001, AC-042)", phaseUpdate},
		{"3 refusals while the agent runs (AC-002, AC-003, AC-005)", phaseRefuse},
		{"4 rollback, memory of a failed version, config unchanged (AC-011, AC-012, AC-020, AC-022)", phaseRollback},
		{"5 restart, killed launcher, killed launcher during a trial (AC-009, AC-010, AC-016)", phaseProcess},
		{"6 uninstall, fresh install, uninstall during a trial (AC-038, AC-030, AC-035)", phaseUninstall},
	}
	for _, p := range phases {
		start := time.Now()
		ok := t.Run(p.name, p.run)
		t.Logf("phase %q took %s", p.name, time.Since(start).Round(time.Second))
		if !ok {
			t.Fatalf("phase failed: %s; later phases depend on it", p.name)
		}
	}
}
