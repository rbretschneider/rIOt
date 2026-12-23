//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"strings"
	"testing"
	"time"
)

func contains(pids []int, pid int) bool {
	for _, p := range pids {
		if p == pid {
			return true
		}
	}
	return false
}

// phaseProcess covers AC-009, AC-010 and AC-016. The agent starts as 9.0.10.
func phaseProcess(t *testing.T) {
	defer dumpOnFailure(t)

	t.Run("AC-009: the agent runs again after an exit, clean or not", func(t *testing.T) {
		defer dumpOnFailure(t)
		for _, force := range []bool{false, true} {
			old := firstPID(agentPIDs())
			if old == 0 {
				t.Fatal("no agent process")
			}
			if !force && !killIsGraceful {
				step(t, "this system has no graceful stop for the agent; the exit-0 case is covered by unit tests")
				continue
			}
			step(t, "ending agent %d (forced=%v)", old, force)
			killPID(old, force)
			must(t, "a new agent process", 3*time.Minute, func() bool {
				now := agentPIDs()
				return len(now) == 1 && now[0] != old
			})
			waitVersion(t, "9.0.10", 3*time.Minute)
		}
	})

	t.Run("AC-010: killing the launcher ends the agent; one of each comes back", func(t *testing.T) {
		defer dumpOnFailure(t)
		lp, ap := firstPID(launcherPIDs()), firstPID(agentPIDs())
		step(t, "killing launcher %d (agent %d)", lp, ap)
		killPID(lp, true)
		must(t, "the old agent to end", 90*time.Second, func() bool { return !contains(agentPIDs(), ap) })
		must(t, "one launcher and one agent to run again", 4*time.Minute, func() bool {
			l, a := launcherPIDs(), agentPIDs()
			return len(l) == 1 && l[0] != lp && len(a) == 1 && a[0] != ap
		})
		for i := 0; i < 10; i++ { // never two of either, once settled
			if l, a := launcherPIDs(), agentPIDs(); len(l) != 1 || len(a) != 1 {
				t.Fatalf("exactly one launcher and one agent must run; launcher=%v agent=%v", l, a)
			}
			time.Sleep(2 * time.Second)
		}
		waitVersion(t, "9.0.10", 3*time.Minute)
	})

	t.Run("AC-016: the launcher killed during a trial; a good version is confirmed", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.12"})
		w.stub.Reset()
		w.stub.Offer("9.0.12")
		triggerCheck(t)
		must(t, "the trial to begin", 6*time.Minute, func() bool { return stateName() == "trial" })
		lp := firstPID(launcherPIDs())
		step(t, "killing launcher %d during the trial", lp)
		killPID(lp, true)
		waitVersion(t, "9.0.12", 8*time.Minute)
		must(t, "the launcher to record the commit", 3*time.Minute, func() bool { return lastResult() == "installed" })
		must(t, "the completed event", 3*time.Minute, func() bool { return eventCount("agent_update_completed") >= 1 })
		if got := eventCount("agent_update_completed"); got != 1 {
			t.Errorf("exactly one completed event is expected, got %d", got)
		}
	})

	t.Run("AC-016: the launcher killed during a trial; a bad version is rolled back", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.13", agentMode: "silent", label: "9.0.13-silent"})
		w.stub.Reset()
		w.stub.Offer("9.0.13")
		triggerCheck(t)
		must(t, "the trial to begin", 6*time.Minute, func() bool { return stateName() == "trial" })
		lp := firstPID(launcherPIDs())
		step(t, "killing launcher %d during the trial", lp)
		killPID(lp, true)
		msg := failedEvent(t, 1, 8*time.Minute)
		if !strings.Contains(msg, "9.0.13") {
			t.Errorf("the failed event must name 9.0.13: %q", msg)
		}
		waitVersion(t, "9.0.12", 4*time.Minute)
		time.Sleep(30 * time.Second)
		if got := eventCount("agent_update_failed"); got != 1 {
			t.Errorf("exactly one failed event is expected, got %d", got)
		}
	})
}
