//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// waitGone waits until nothing of the agent runs and no start entry exists,
// then watches for two more minutes that nothing comes back (AC-038).
func waitGone(t *testing.T) {
	t.Helper()
	must(t, "agent and launcher to end and the start entry to go", 4*time.Minute, func() bool {
		return len(agentPIDs()) == 0 && len(launcherPIDs()) == 0 && !entryActive()
	})
	step(t, "watching for two minutes that nothing starts again")
	end := time.Now().Add(2 * time.Minute)
	for time.Now().Before(end) {
		if a, l := agentPIDs(), launcherPIDs(); len(a) != 0 || len(l) != 0 || entryActive() {
			t.Fatalf("AC-038: something came back: agent=%v launcher=%v entry active=%v", a, l, entryActive())
		}
		time.Sleep(5 * time.Second)
	}
	if def := entryDefinition(); def != "" {
		t.Errorf("AC-038: the start entry still exists:\n%s", def)
	}
}

// phaseUninstall covers AC-038 (idle and in a trial), AC-035 (missing server)
// and AC-030 (fresh install). The agent starts as 9.0.12.
func phaseUninstall(t *testing.T) {
	w.stub.Offer("")
	defer dumpOnFailure(t)

	t.Run("AC-038: uninstall of an idle device", func(t *testing.T) {
		defer dumpOnFailure(t)
		if stateName() != "idle" {
			t.Fatalf("the launcher must be idle before the uninstall; state %q", stateName())
		}
		w.stub.Reset()
		id := w.stub.QueueCommand("agent_uninstall", nil)
		step(t, "uninstall command %s queued", id)
		waitGone(t)
	})
	wipe(t) // files may stay by design (D-09); the next scenario needs a clean machine

	rel := buildRelease(t, spec{version: "9.1.0"})

	t.Run("AC-035: a fresh install without a server address changes nothing", func(t *testing.T) {
		defer dumpOnFailure(t)
		args := []string{"--asset-dir", rel.Dir, "--key-file", w.keyFile}
		if runtime.GOOS == "windows" {
			args = []string{"-AssetDir", rel.Dir, "-KeyFile", w.keyFile}
		}
		res := runInstall(t, rel, args)
		if res.code != 2 {
			t.Errorf("exit %d; want 2", res.code)
		}
		if rootFileExists(lay.rootDir) || rootFileExists(lay.launcherDir) || entryActive() {
			t.Errorf("a refused install must leave nothing behind")
		}
	})

	t.Run("AC-030: a fresh install with no terminal", func(t *testing.T) {
		defer dumpOnFailure(t)
		w.stub.Reset()
		regs := len(w.stub.Registrations())
		res := runInstall(t, rel, installArgs(rel)) // runCmd gives the script no stdin
		if res.code != 0 {
			t.Fatalf("a fresh install must exit 0; got %d", res.code)
		}
		must(t, "the agent to register", 4*time.Minute, func() bool {
			r := w.stub.Registrations()
			return len(r) > regs && r[len(r)-1].SelfUpdate != nil && r[len(r)-1].SelfUpdate.Supported
		})
		waitVersion(t, "9.1.0", 3*time.Minute)
		if out, code := asRoot(2*time.Minute, lay.launcher, "check"); code != 0 {
			t.Errorf("FR-005: riot-launcher check exit %d\n%s", code, out)
		}
		if runtime.GOOS == "darwin" {
			for path, want := range map[string]string{lay.programDir: "755", lay.launcherDir: "700", lay.config: "600"} {
				out, _ := asRoot(20*time.Second, "/usr/bin/stat", "-f", "%Lp %Su", path)
				if strings.TrimSpace(out) != want+" root" {
					t.Errorf("%s: mode and owner %q; want %q", path, strings.TrimSpace(out), want+" root")
				}
			}
		}
		if filepath.Base(lay.config) != "agent.yaml" {
			t.Fatal("layout is wrong")
		}
	})

	t.Run("AC-038: uninstall during a trial does not roll back", func(t *testing.T) {
		defer dumpOnFailure(t)
		buildRelease(t, spec{version: "9.2.0"})
		w.stub.Reset()
		w.stub.Offer("9.2.0")
		triggerCheck(t)
		must(t, "the new version to run inside its trial", 6*time.Minute, func() bool {
			return stateName() == "trial" && runningVersion() == "9.2.0"
		})
		id := w.stub.QueueCommand("agent_uninstall", nil)
		step(t, "uninstall command %s queued during the trial", id)
		waitGone(t)
		if got := eventCount("agent_update_failed"); got != 0 {
			t.Errorf("an uninstall during a trial must not cause a rollback event; got %d failed events", got)
		}
	})
}
