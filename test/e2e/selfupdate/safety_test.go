//go:build e2e_selfupdate && (darwin || windows)

package selfupdate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// phaseSafety runs the attacks of the security review (SEC-001, SEC-002,
// SEC-003) and the first Windows step (D-01). They run before the real move, so
// each ends quickly: the older release stops at exit 6 once the folder check
// has passed, and the refused runs stop at exit 4.
//
// On Windows the first real run on today's layout must exit 4 and change
// nothing. The commands the script prints are then run exactly as printed, and
// the same probe must pass the folder check.
func phaseSafety(t *testing.T, rel1, older release) {
	t.Run("D-01: today's Windows layout is refused with exact commands, which fix it", func(t *testing.T) {
		defer dumpOnFailure(t)
		if runtime.GOOS != "windows" {
			t.Skip("a hand-made data folder is a Windows case")
		}
		before, entryBefore := formerState(), entryDefinition()
		res := runInstall(t, rel1, installArgs(rel1))
		if res.code != 4 {
			t.Fatalf("the first run on today's layout must exit 4 (the folder inherits rights for users); got %d", res.code)
		}
		if !strings.Contains(res.out, "icacls") || !strings.Contains(res.out, "/setowner") {
			t.Fatalf("the exit-4 text must print the commands; output:\n%s", res.out)
		}
		if after := formerState(); after != before || entryDefinition() != entryBefore {
			t.Errorf("the refused run changed the machine\nbefore:\n%s\nafter:\n%s", before, after)
		}
		for round := 0; round < 4; round++ {
			if n := applyPrintedCommands(t, res.out); n == 0 {
				t.Fatalf("no command was printed in:\n%s", res.out)
			}
			// The older release stops with exit 6 after a passed check, so
			// no change is made while this proves the fix.
			res = runInstall(t, older, installArgs(older))
			if res.code == 6 {
				return
			}
			if res.code != 4 {
				t.Fatalf("after the printed commands the folder check must pass (exit 6 of the older release) or name the next folder (exit 4); got %d\n%s", res.code, res.out)
			}
		}
		t.Fatalf("the printed commands did not make the folders pass the check")
	})

	t.Run("SEC-002: programs and modules planted first in the search path never run", func(t *testing.T) {
		defer dumpOnFailure(t)
		marker := filepath.Join(w.work, "fake-tool-ran")
		_ = os.Remove(marker)
		before := formerState()
		res := runInstallEnv(t, older, installArgs(older), fakeToolEnv(t, marker))
		if res.code != 6 {
			t.Errorf("exit %d; want 6 (the check passed and the older release was refused)", res.code)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Errorf("SEC-002: a fake tool from the search path ran")
		}
		if after := formerState(); after != before {
			t.Errorf("the machine changed")
		}
	})

	t.Run("SEC-003: a temporary folder of another user is not used", func(t *testing.T) {
		defer dumpOnFailure(t)
		foreign, err := os.MkdirTemp(w.work, "foreign-tmp-")
		if err != nil {
			t.Fatal(err)
		}
		before := formerState()
		res := runInstallEnv(t, older, installArgs(older), tempEnv(foreign))
		if res.code != 6 {
			t.Errorf("exit %d; want 6", res.code)
		}
		entries, err := os.ReadDir(foreign)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			t.Errorf("SEC-003: the script used the other temporary folder: %v", names)
		}
		if after := formerState(); after != before {
			t.Errorf("the machine changed")
		}
	})

	t.Run("SEC-001: a data folder owned by an ordinary user with a planted install-backup is refused", func(t *testing.T) {
		defer dumpOnFailure(t)
		restore := foreignOwnedData(t)
		defer restore()
		before, entryBefore := formerState(), entryDefinition()
		res := runInstall(t, rel1, installArgs(rel1))
		if res.code != 4 {
			t.Errorf("exit %d; want 4 (the folder is not safe)", res.code)
		}
		if strings.Contains(res.out, "interrupted") {
			t.Errorf("SEC-001: the planted install-backup was read before the check")
		}
		if after := formerState(); after != before || entryDefinition() != entryBefore {
			t.Errorf("the refused run changed the machine\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}
