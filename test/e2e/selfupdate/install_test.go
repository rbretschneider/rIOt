//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func localLauncherName() string {
	if runtime.GOOS == "windows" {
		return "riot-launcher-windows-amd64.exe"
	}
	return "riot-launcher-darwin-" + runtime.GOARCH
}

func localAgentName() string { return "riot-agent-" + assetSuffix() + exeExt }

func appendComment(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("\n# changed after signing\n"); err != nil {
		t.Fatal(err)
	}
}

// formerState is everything a failed install must leave as it was.
func formerState() string {
	return snapshotTree(lay.rootDir, lay.launcherDir, lay.backupDir, lay.oldAgent, lay.config, lay.idFile)
}

// assertFailedAfterStart checks that a script run failed for the right reason:
// exactly exit 1 (not a refusal such as 3, 4 or 6), after the launcher and the
// new start entry were in place, and that the former state was put back.
func assertFailedAfterStart(t *testing.T, res scriptResult, what string) {
	t.Helper()
	if res.code != 1 {
		t.Fatalf("%s: the script must exit exactly 1 (a failed trial); got %d", what, res.code)
	}
	for _, want := range []string{"Writing the start entry and starting it", "Waiting for the agent trial", "Putting the former state back"} {
		if !strings.Contains(res.out, want) {
			t.Fatalf("%s: the failure did not come after the launcher was started; %q is missing in:\n%s", what, want, tail(res.out, 40))
		}
	}
}

func assertFormerEntry(t *testing.T, what string) {
	t.Helper()
	def := entryDefinition()
	if !strings.Contains(strings.ToLower(def), strings.ToLower(lay.oldAgent)) || strings.Contains(def, "riot-launcher") {
		t.Errorf("%s: the former start entry must be back and the new one gone; entry is:\n%s", what, def)
	}
	if rootFileExists(lay.launcher) {
		t.Errorf("%s: the new layout must be removed, but %s exists", what, lay.launcher)
	}
}

// phaseInstall covers AC-032, AC-033, AC-035 (E parts), AC-031, AC-034, AC-036.
func phaseInstall(t *testing.T) {
	defer dumpOnFailure(t)
	rel1 := buildRelease(t, spec{version: "9.0.1"})
	oldBinary := filepath.Join(rel1.Dir, localAgentName())

	step(t, "building today's layout with agent 9.0.1")
	installOldLayout(t, oldBinary)
	waitRegistered(t, 4*time.Minute)
	reg := w.stub.Registrations()[0]
	if reg.SelfUpdate == nil || reg.SelfUpdate.Supported || reg.SelfUpdate.Reason != "no_launcher" {
		t.Errorf("an agent without a launcher must register self_update {false, no_launcher}; got %+v", reg.SelfUpdate)
	}
	time.Sleep(15 * time.Second) // let the agent finish rewriting its config once
	deviceID := w.stub.DeviceID()
	cfgHash, idHash := fileSHA(t, lay.config), fileSHA(t, lay.idFile)
	oldPIDs := agentPIDs()
	older := buildRelease(t, spec{version: "9.0.0"})
	phaseSafety(t, rel1, older)
	before, entryBefore := formerState(), entryDefinition()

	t.Run("AC-033: a changed file is refused before any change", func(t *testing.T) {
		defer dumpOnFailure(t)
		for _, name := range []string{localLauncherName(), localAgentName(), "checksums.txt.sig", "checksums.txt"} {
			cp := copyRelease(t, rel1, "changed-"+strings.ReplaceAll(name, ".", "-"))
			flipByte(t, filepath.Join(cp.Dir, name))
			res := runInstall(t, cp, installArgs(cp))
			if res.code != 3 {
				t.Errorf("changed %s: exit %d; want 3 (verification failed)", name, res.code)
			}
		}
		cp := copyRelease(t, rel1, "changed-script")
		appendComment(t, filepath.Join(cp.Dir, scriptName))
		if res := runInstall(t, cp, installArgs(cp)); res.code != 3 {
			t.Errorf("changed script: exit %d; want 3", res.code)
		}
		// The repository copy was never published: it is not stamped.
		name, argv := scriptCommand(filepath.Join(w.repo, "scripts", scriptName), installArgs(rel1))
		if out, code := runCmd(2*time.Minute, w.repo, name, argv...); code != 2 {
			t.Errorf("unstamped repository script: exit %d; want 2\n%s", code, out)
		}
		if after := formerState(); after != before || entryDefinition() != entryBefore {
			t.Errorf("AC-033: the machine changed although every run was refused\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	t.Run("AC-035: an older release and missing rights change nothing, no key in output", func(t *testing.T) {
		defer dumpOnFailure(t)

		keyArg := "--key"
		if runtime.GOOS == "windows" {
			keyArg = "-Key"
		}
		res := runInstall(t, older, installArgs(older, keyArg, keyMarker+"-direct"))
		if res.code != 6 {
			t.Errorf("older release: exit %d; want 6", res.code)
		}
		if name, argv := scriptUnprivileged(filepath.Join(rel1.Dir, scriptName), installArgs(rel1)); name != "" {
			out, code := runCmd(2*time.Minute, rel1.Dir, name, argv...)
			if code != 2 {
				t.Errorf("without root: exit %d; want 2\n%s", code, out)
			}
			if strings.Contains(out, keyMarker) {
				t.Errorf("the output without root contains the key")
			}
		}
		if after := formerState(); after != before {
			t.Errorf("AC-035: the machine changed\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	t.Run("AC-032: a launcher that does not come up restores the former agent", func(t *testing.T) {
		defer dumpOnFailure(t)
		bad := buildRelease(t, spec{version: "9.0.1", badWait: "10", label: "badlauncher"})
		res := runInstall(t, bad, installArgs(bad))
		assertFailedAfterStart(t, res, "bad launcher")
		assertFormerEntry(t, "bad launcher")
		must(t, "the former agent to run again", 3*time.Minute, func() bool { return len(agentPIDs()) == 1 && runningVersion() == "9.0.1" })
	})

	t.Run("AC-032: a first agent that crashes restores the former agent", func(t *testing.T) {
		defer dumpOnFailure(t)
		crash := buildRelease(t, spec{version: "9.0.1", agentMode: "crash", label: "crashfirst"})
		res := runInstall(t, crash, installArgs(crash))
		assertFailedAfterStart(t, res, "crashing first agent")
		assertFormerEntry(t, "crashing first agent")
		must(t, "the former agent to run again", 3*time.Minute, func() bool { return len(agentPIDs()) == 1 && runningVersion() == "9.0.1" })
	})

	t.Run("AC-031 and AC-034: the move, killed halfway, then finished", func(t *testing.T) {
		defer dumpOnFailure(t)
		cmd := startInstall(t, rel1, installArgs(rel1))
		waitFor(t, "the new start entry to be written", 6*time.Minute, func() bool {
			return strings.Contains(entryDefinition(), "riot-launcher")
		})
		step(t, "killing the script")
		killScripts(t)
		_ = cmd.Wait()
		res := runInstall(t, rel1, installArgs(rel1))
		if res.code != 0 {
			t.Fatalf("the second run must finish or restore and then succeed; exit %d", res.code)
		}
		must(t, "a managed agent", 4*time.Minute, func() bool {
			regs := w.stub.Registrations()
			return len(regs) > 1 && regs[len(regs)-1].SelfUpdate != nil && regs[len(regs)-1].SelfUpdate.Supported && runningVersion() == "9.0.1"
		})
		if got := w.stub.DeviceID(); got != deviceID {
			t.Errorf("AC-031: the device ID changed from %s to %s", deviceID, got)
		}
		if got := fileSHA(t, lay.config); got != cfgHash {
			t.Errorf("AC-031: the configuration changed (sha %s, was %s)", got, cfgHash)
		}
		if got := fileSHA(t, lay.idFile); got != idHash {
			t.Errorf("AC-031: the identity file changed")
		}
		if rootFileExists(lay.oldAgent) {
			t.Errorf("AC-031: the old agent file %s must be gone", lay.oldAgent)
		}
		if def := entryDefinition(); !strings.Contains(def, "riot-launcher") || strings.Contains(strings.ToLower(def), strings.ToLower(lay.oldAgent)) {
			t.Errorf("AC-031: only the new start entry may be active:\n%s", def)
		}
		for _, p := range oldPIDs {
			for _, q := range agentPIDs() {
				if p == q {
					t.Errorf("AC-031: the old agent process %d still runs", p)
				}
			}
		}
		if len(launcherPIDs()) != 1 || len(agentPIDs()) != 1 {
			t.Errorf("exactly one launcher and one agent must run; launcher=%v agent=%v", launcherPIDs(), agentPIDs())
		}
		if out, code := asRoot(2*time.Minute, lay.launcher, "check"); code != 0 {
			t.Errorf("AC-030/AC-031: riot-launcher check exit %d\n%s", code, out)
		}

		step(t, "AC-034: running the script again with nothing to do")
		treeBefore, entry1, lp, ap := snapshotTree(lay.programDir), entryDefinition(), launcherPIDs(), agentPIDs()
		if res := runInstall(t, rel1, installArgs(rel1)); res.code != 0 {
			t.Fatalf("AC-034: a second run on a finished installation must exit 0; got %d", res.code)
		}
		if treeAfter := snapshotTree(lay.programDir); treeAfter != treeBefore {
			t.Errorf("AC-034: program folder changed\nbefore:\n%s\nafter:\n%s", treeBefore, treeAfter)
		}
		if entryDefinition() != entry1 {
			t.Errorf("AC-034: the start entry changed")
		}
		if got := launcherPIDs(); len(got) != 1 || got[0] != lp[0] {
			t.Errorf("AC-034: the launcher process changed from %v to %v", lp, got)
		}
		if got := agentPIDs(); len(got) != 1 || got[0] != ap[0] {
			t.Errorf("AC-034: the agent process changed from %v to %v", ap, got)
		}
	})

	t.Run("AC-036: an older launcher is upgraded and the identity stays", func(t *testing.T) {
		defer dumpOnFailure(t)
		rel2 := buildRelease(t, spec{version: "9.0.2"})
		res := runInstall(t, rel2, installArgs(rel2))
		if res.code != 0 {
			t.Fatalf("the upgrade must succeed; exit %d", res.code)
		}
		waitVersion(t, "9.0.2", 4*time.Minute)
		if got, want := fileSHA(t, lay.launcher), sha256File(t, filepath.Join(rel2.Dir, localLauncherName())); got != want {
			t.Errorf("the installed launcher is not the 9.0.2 launcher (sha %s, want %s)", got, want)
		}
		if got := w.stub.DeviceID(); got != deviceID {
			t.Errorf("the device ID changed from %s to %s", deviceID, got)
		}
		if got := fileSHA(t, lay.config); got != cfgHash {
			t.Errorf("the configuration changed during the upgrade")
		}
		if len(launcherPIDs()) != 1 || len(agentPIDs()) != 1 {
			t.Errorf("exactly one launcher and one agent must run; launcher=%v agent=%v", launcherPIDs(), agentPIDs())
		}
	})

	// Review item 1: once the start entry is stopped and the new launcher is in
	// place, EVERY failure must bring the old launcher and agent back, and the
	// script must keep its own exit code.
	for _, c := range []struct {
		name string
		code string
		want int
	}{
		{"the full check fails (exit 1)", "1", 1},
		{"the full check finds an unsafe folder (exit 4)", "4", 4},
	} {
		c := c
		t.Run("a failed launcher upgrade restores the old launcher and agent: "+c.name, func(t *testing.T) {
			defer dumpOnFailure(t)
			wantLauncher := fileSHA(t, lay.launcher)
			wantEntry := entryDefinition()
			wantConfig := fileSHA(t, lay.config)
			bad := buildRelease(t, spec{version: "9.0.3", badCheck: c.code, label: "badcheck" + c.code})
			res := runInstall(t, bad, installArgs(bad))
			if res.code != c.want {
				t.Fatalf("the script must exit %d, the code of the failure; got %d", c.want, res.code)
			}
			for _, want := range []string{"Installing the launcher", "Putting the former state back"} {
				if !strings.Contains(res.out, want) {
					t.Fatalf("the failure did not come after the new launcher was installed; %q is missing in:\n%s", want, tail(res.out, 40))
				}
			}
			if got := fileSHA(t, lay.launcher); got != wantLauncher {
				t.Errorf("the old launcher must be back (sha %s, want %s)", got, wantLauncher)
			}
			if got := entryDefinition(); got != wantEntry {
				t.Errorf("the start entry must be the old one\nwant:\n%s\ngot:\n%s", wantEntry, got)
			}
			if rootFileExists(lay.backupDir) {
				t.Errorf("the backup folder %s must be gone after a successful restore", lay.backupDir)
			}
			if got := fileSHA(t, lay.config); got != wantConfig {
				t.Errorf("the configuration changed")
			}
			must(t, "the old launcher and agent to run", 3*time.Minute, func() bool {
				return len(launcherPIDs()) == 1 && len(agentPIDs()) == 1 && entryActive()
			})
		})
	}
}
