//go:build linux

package maintenance

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"
)

// Covers AC-053, ADD 12.4 S6-06 and S6-12: InspectPlanDirectory as the agent's own account, which
// is not root in production. The test runs in the root job and switches the rights of one OS
// thread, so it needs no helper process and no installed user. It does not skip silently: where
// it is not root it says so and stops.

const agentUID, agentGID = 4242, 4242

// asAgent runs fn on a locked thread whose user and group are the agent's. The thread is
// restored to root and unlocked at the end, so its rights reach no other test.
func asAgent(t *testing.T, fn func()) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs the root job: it switches to the agent account itself")
	}
	done := make(chan struct{})
	var setupErr error
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if err := unix.Setgroups(nil); err != nil {
			setupErr = err
			return
		}
		if err := unix.Setresgid(agentGID, agentGID, agentGID); err != nil {
			setupErr = err
			return
		}
		// The saved user stays root, so the thread can return to root before it is unlocked.
		if err := unix.Setresuid(agentUID, agentUID, 0); err != nil {
			setupErr = err
			return
		}
		defer func() {
			_ = unix.Setresuid(0, 0, 0)
			_ = unix.Setresgid(0, 0, 0)
			runtime.UnlockOSThread()
		}()
		fn()
	}()
	<-done
	if setupErr != nil {
		t.Fatalf("cannot switch to the agent account: %v", setupErr)
	}
}

func agentDir(t *testing.T) string {
	t.Helper()
	_, dir := planDirs(t)
	if err := os.Chown(dir, 0, agentGID); err != nil {
		t.Fatal(err)
	}
	// t.TempDir makes its directories 0700: the agent account must be able to walk to the records.
	for p := filepath.Dir(dir); p != filepath.Dir(os.TempDir()) && p != os.TempDir() && p != "/"; p = filepath.Dir(p) {
		if err := os.Chmod(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func agentFile(t *testing.T, dir string, mode os.FileMode) PlanRecord {
	t.Helper()
	rec := finishedCheck(newCheckRecord(planClock), PlanResultRefreshed)
	p := writeEntry(t, dir, rec.CommandID+".json", rec, mode)
	if err := os.Chown(p, 0, agentGID); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestInspectPlanDirectory_PD_AC053_TheAgentAccountReadsAUsableDirectory(t *testing.T) {
	dir := agentDir(t)
	agentFile(t, dir, 0640)
	agentFile(t, dir, 0640)
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirUsable || rep.Records != 2 {
			t.Errorf("[AC-053] want usable with 2 records, got %+v", rep)
		}
	})
}

func TestInspectPlanDirectory_PD_AC053_ADirectoryTheAgentAccountCannotListIsUnreadable(t *testing.T) {
	dir := agentDir(t)
	agentFile(t, dir, 0640)
	// Group of another account: the agent has no right on the directory at all.
	if err := os.Chown(dir, 0, 0); err != nil {
		t.Fatal(err)
	}
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirUnreadable {
			t.Errorf("[AC-053] a permission error on the directory must leave the decision to root, got %+v", rep)
		}
	})
}

// S6-12: one file the account may not read is not a fault of the file (mutants M61, M72).
func TestInspectPlanDirectory_PD_AC053_AFileTheAgentAccountCannotReadIsUnreadableNotUnsafe(t *testing.T) {
	dir := agentDir(t)
	agentFile(t, dir, 0640)
	hidden := agentFile(t, dir, 0600)
	if err := os.Chown(filepath.Join(dir, hidden.CommandID+".json"), 0, 0); err != nil {
		t.Fatal(err)
	}
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirUnreadable {
			t.Errorf("[AC-053] a file the account may not read must give unreadable, not unsafe; got %+v", rep)
		}
		if rep.Detail == "" {
			t.Errorf("[AC-053] the reason must name the file")
		}
	})
}

// A file that is readable but wrong stays unsafe for the same account.
func TestInspectPlanDirectory_PD_AC078_AReadableFaultIsStillUnsafeForTheAgentAccount(t *testing.T) {
	dir := agentDir(t)
	rec := agentFile(t, dir, 0640)
	if err := os.Chmod(filepath.Join(dir, rec.CommandID+".json"), 0644); err != nil {
		t.Fatal(err)
	}
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirUnsafe {
			t.Errorf("[AC-078] a mode above 0640 is a fault whoever looks, got %+v", rep)
		}
	})
}

// A file that disappears while it is read starts one second pass (mutant M62). It then finds
// the directory usable without that file.
func TestInspectPlanDirectory_PD_AC053_AFileThatVanishesStartsOneSecondPass(t *testing.T) {
	dir := agentDir(t)
	for i := 0; i < 3; i++ {
		agentFile(t, dir, 0640)
	}
	removed := 0
	planDirBeforeRead = func(name string) {
		if removed < 1 {
			removed++
			removeAsRoot(dir, name)
		}
	}
	t.Cleanup(func() { planDirBeforeRead = nil })
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirUsable || rep.Records != 2 {
			t.Errorf("[AC-053] the second pass must find 2 records and be usable, got %+v", rep)
		}
	})
}

// A file that vanishes in both passes is "in use, run doctor again", never usable or unsafe.
func TestInspectPlanDirectory_PD_AC053_AFileThatVanishesInBothPassesIsInUse(t *testing.T) {
	dir := agentDir(t)
	for i := 0; i < 3; i++ {
		agentFile(t, dir, 0640)
	}
	removed := 0
	planDirBeforeRead = func(name string) {
		if removed < 2 {
			removed++
			removeAsRoot(dir, name)
		}
	}
	t.Cleanup(func() { planDirBeforeRead = nil })
	asAgent(t, func() {
		rep := inspectPlanDirAt(dir, agentGID)
		if rep.State != PlanDirInUse {
			t.Errorf("[AC-053] want in use, got %+v", rep)
		}
	})
}

// removeAsRoot deletes a file from the hook, which runs on the thread of the agent account. The
// account may not write the directory, so the thread is root for this one call (its saved user is
// root) and then the agent again.
func removeAsRoot(dir, name string) {
	_ = unix.Setresuid(0, 0, 0)
	os.Remove(filepath.Join(dir, name))
	_ = unix.Setresuid(agentUID, agentUID, 0)
}
