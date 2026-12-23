//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// updateTo offers a release and waits until it runs. While the launcher is in
// its trial no "completed" event and no final command result may exist
// (AC-001, AC-023): they are sent only after the confirmation.
func updateTo(t *testing.T, version string, commandID string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Minute)
	for runningVersion() != version {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for version %s (running %q, launcher state %q)", version, runningVersion(), stateName())
		}
		if stateName() == "trial" {
			if n := eventCount("agent_update_completed"); n > 0 {
				t.Fatalf("AC-001: a completed event was sent while the launcher was still in its trial")
			}
			if commandID != "" {
				for _, r := range w.stub.Reports(commandID) {
					if string(r.Kind) == "result" {
						t.Fatalf("AC-001: the command result was sent during the trial: %+v", r)
					}
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
}

// phaseUpdate covers AC-001 (automatic path and command path) and AC-042.
func phaseUpdate(t *testing.T) {
	defer dumpOnFailure(t)

	t.Run("AC-001: automatic update", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.3"})
		w.stub.Reset()
		w.stub.Offer("9.0.3")
		step(t, "restarting the agent to trigger its first check")
		triggerCheck(t)
		updateTo(t, "9.0.3", "")
		must(t, "the launcher to record the commit", 2*time.Minute, func() bool { return lastResult() == "installed" })
		must(t, "one completed event", 2*time.Minute, func() bool { return eventCount("agent_update_completed") >= 1 })
		time.Sleep(10 * time.Second)
		if got := eventCount("agent_update_completed"); got != 1 {
			t.Errorf("exactly one completed event is expected, got %d", got)
		}
		if got := eventCount("agent_update_failed"); got != 0 {
			t.Errorf("no failed event is expected, got %d", got)
		}
		if failedVersion() != "" {
			t.Errorf("a confirmed update must leave no failed version, got %q", failedVersion())
		}
		step(t, "AC-042: signature and quarantine flag of the new agent")
		checkMacSignature(t, lay.agent)
	})

	t.Run("AC-001: update by command", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.4"})
		w.stub.Reset()
		w.stub.Offer("9.0.4")
		id := w.stub.QueueCommand("agent_update", nil)
		updateTo(t, "9.0.4", id)
		must(t, "the launcher to record the commit", 2*time.Minute, func() bool { return lastResult() == "installed" })
		var final int
		must(t, "the final command result", 2*time.Minute, func() bool {
			final = 0
			for _, r := range w.stub.Reports(id) {
				if string(r.Kind) == "result" {
					final++
				}
			}
			return final >= 1
		})
		if final != 1 {
			t.Errorf("exactly one final command result is expected, got %d", final)
		}
		for _, r := range w.stub.Reports(id) {
			if string(r.Kind) == "result" && r.Result != nil && r.Result.Status != "success" {
				t.Errorf("the command must end in success, got %+v", r.Result)
			}
		}
	})
}

// AC-002: the refusal names the hash of the file and the one that was signed.
var hashRefusal = regexp.MustCompile(`has hash ([0-9a-f]{64}), the signed list says ([0-9a-f]{64})`)

// failedEvent waits for the n-th agent_update_failed event since the last Reset.
func failedEvent(t *testing.T, n int, limit time.Duration) string {
	t.Helper()
	var msg string
	must(t, "an agent_update_failed event", limit, func() bool {
		ev := w.stub.EventsOfType("agent_update_failed")
		if len(ev) >= n {
			msg = ev[n-1].Message
			return true
		}
		return false
	})
	return msg
}

// phaseRefuse covers AC-002, AC-003 and AC-005. The agent keeps running 9.0.4.
func phaseRefuse(t *testing.T) {
	defer dumpOnFailure(t)

	t.Run("AC-002: a changed download is refused and named by its hash", func(t *testing.T) {
		defer dumpOnFailure(t)
		rel := buildRelease(t, spec{version: "9.0.5"})
		w.stub.Reset()
		w.stub.Offer("9.0.5")
		w.stub.SetTamper(func(name string, data []byte) []byte {
			if strings.HasPrefix(name, "riot-agent-") {
				return append(append([]byte(nil), data...), 0)
			}
			return data
		})
		defer w.stub.SetTamper(nil)
		lp := launcherPIDs()
		triggerCheck(t)
		msg := failedEvent(t, 1, 3*time.Minute)
		good := sha256File(t, filepath.Join(rel.Dir, localAgentName()))
		if m := hashRefusal.FindStringSubmatch(msg); m == nil || m[1] == good || m[2] != good {
			t.Errorf("the failed event must name the hash of the changed file and the signed one (%s): %q", good, msg)
		}
		waitVersion(t, "9.0.4", time.Minute)
		step(t, "BR-003: the same refusal is reported once")
		triggerCheck(t)
		time.Sleep(20 * time.Second)
		if got := eventCount("agent_update_failed"); got != 1 {
			t.Errorf("the same refusal must be reported once; got %d failed events", got)
		}
		if got := launcherPIDs(); len(got) != 1 || got[0] != lp[0] {
			t.Errorf("the launcher must not have restarted: %v then %v", lp, got)
		}
	})

	t.Run("AC-003: a list signed with another key is refused", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.6", signWith: w.otherPriv, label: "9.0.6-otherkey"})
		w.stub.Reset()
		w.stub.Offer("9.0.6")
		triggerCheck(t)
		msg := failedEvent(t, 1, 3*time.Minute)
		if !strings.Contains(strings.ToLower(msg), "signature") {
			t.Errorf("the failed event must name the signature: %q", msg)
		}
		waitVersion(t, "9.0.4", time.Minute)
	})

	t.Run("AC-005: a writable program folder, then a writable parent, is refused", func(t *testing.T) {
		defer dumpOnFailure(t)
		for i, dir := range []string{lay.programDir, lay.rootDir} {
			version := []string{"9.0.7", "9.0.8"}[i]
			buildRelease(t, spec{version: version})
			w.stub.Reset()
			w.stub.Offer(version)
			// The folder is opened after the start: an agent that starts with an
			// unsafe folder is told so by the launcher and asks for no update at all.
			regs, checks := len(w.stub.Registrations()), w.stub.UpdateChecks()
			restartAgent(t)
			must(t, "the agent to register", time.Minute, func() bool { return len(w.stub.Registrations()) > regs })
			undo := makeUnsafe(t, dir)
			t.Cleanup(undo)
			must(t, "an automatic update check", 150*time.Second, func() bool { return w.stub.UpdateChecks() > checks })
			msg := failedEvent(t, 1, 3*time.Minute)
			undo()
			if !strings.Contains(strings.ToLower(msg), strings.ToLower(dir)) {
				t.Errorf("the refusal must name the folder %s: %q", dir, msg)
			}
			waitVersion(t, "9.0.4", time.Minute)
		}
	})
}
