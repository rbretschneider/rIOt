//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

func updateEventTotal() int {
	n := 0
	for _, e := range w.stub.Events() {
		if strings.HasPrefix(string(e.Type), "agent_update_") {
			n++
		}
	}
	return n
}

var agentSection = regexp.MustCompile(`\nagent:\n( +)`)

// setConfirmMinutes writes agent.update_confirm_minutes into agent.yaml and
// restarts the agent so it reads it.
func setConfirmMinutes(t *testing.T, minutes string) {
	t.Helper()
	text, err := readRootFile(lay.config)
	if err != nil {
		t.Fatal(err)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if strings.Contains(text, "update_confirm_minutes") {
		return
	}
	// The agent may have rewritten the file with another indentation: keep it.
	m := agentSection.FindStringSubmatch(text)
	if m == nil {
		t.Fatal("the configuration has no agent section")
	}
	text = strings.Replace(text, m[0], "\nagent:\n"+m[1]+"update_confirm_minutes: "+minutes+"\n"+m[1], 1)
	if err := rootWriteFile(lay.config, []byte(text), "600"); err != nil {
		t.Fatal(err)
	}
	restartAgent(t)
}

// phaseRollback covers AC-011, AC-020, AC-012 and AC-022. The agent starts as 9.0.4.
func phaseRollback(t *testing.T) {
	defer dumpOnFailure(t)
	setConfirmMinutes(t, "2")
	waitVersion(t, "9.0.4", 2*time.Minute)
	time.Sleep(20 * time.Second) // the agent rewrites its config once after a start
	cfgHash, idHash := fileSHA(t, lay.config), fileSHA(t, lay.idFile)

	t.Run("AC-011: a version that crashes is rolled back, told once", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.9", agentMode: "crash", label: "9.0.9-crash"})
		w.stub.Reset()
		w.stub.Offer("9.0.9")
		triggerCheck(t)
		msg := failedEvent(t, 1, 6*time.Minute)
		for _, want := range []string{"9.0.9", "9.0.4"} {
			if !strings.Contains(msg, want) {
				t.Errorf("the failed event must name %s: %q", want, msg)
			}
		}
		waitVersion(t, "9.0.4", 3*time.Minute)
		if got := failedVersion(); got != "9.0.9" {
			t.Errorf("the launcher must remember 9.0.9 as failed; got %q", got)
		}
		time.Sleep(60 * time.Second)
		if got := eventCount("agent_update_failed"); got != 1 {
			t.Errorf("exactly one failed event is expected, got %d", got)
		}
		if got := eventCount("agent_update_completed"); got != 0 {
			t.Errorf("no completed event is expected for a rolled-back version, got %d", got)
		}
	})

	t.Run("AC-020: a failed version is not tried again; the next one is", func(t *testing.T) {
		defer dumpOnFailure(t)
		events, downloads := updateEventTotal(), len(w.stub.Downloads())
		for i := 0; i < 2; i++ {
			triggerCheck(t)
		}
		time.Sleep(15 * time.Second)
		if got := updateEventTotal(); got != events {
			t.Errorf("no update event may follow a restart: %d events before, %d after", events, got)
		}
		if got := len(w.stub.Downloads()); got != downloads {
			t.Errorf("a failed version must not be downloaded again: %v", w.stub.Downloads()[downloads:])
		}
		buildRelease(t, spec{version: "9.0.10"})
		w.stub.Offer("9.0.10")
		triggerCheck(t)
		updateTo(t, "9.0.10", "")
		must(t, "the launcher to record the commit", 2*time.Minute, func() bool { return lastResult() == "installed" })
	})

	t.Run("AC-012: a version that never reaches the server is rolled back after the confirmation time", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.0.11", agentMode: "silent", label: "9.0.11-silent"})
		w.stub.Reset()
		w.stub.Offer("9.0.11")
		triggerCheck(t)
		must(t, "the trial to begin", 6*time.Minute, func() bool { return stateName() == "trial" })
		trialStart := time.Now()
		msg := failedEvent(t, 1, 5*time.Minute)
		elapsed := time.Since(trialStart)
		if elapsed > 2*time.Minute+75*time.Second {
			t.Errorf("rollback came %s after the trial began; the limit is the 2 minute setting plus 1 minute", elapsed.Round(time.Second))
		}
		if !strings.Contains(msg, "9.0.11") || !strings.Contains(msg, "9.0.10") {
			t.Errorf("the failed event must name both versions: %q", msg)
		}
		waitVersion(t, "9.0.10", 3*time.Minute)
	})

	t.Run("AC-022: configuration and identity are unchanged", func(t *testing.T) {
		if got := fileSHA(t, lay.config); got != cfgHash {
			t.Errorf("the configuration changed during updates and rollbacks")
		}
		if got := fileSHA(t, lay.idFile); got != idHash {
			t.Errorf("the identity file changed during updates and rollbacks")
		}
	})
}
