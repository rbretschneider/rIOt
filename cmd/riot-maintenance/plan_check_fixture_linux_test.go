//go:build linux && aptfixture

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6). Real apt, disposable container, root, no network:
//
//	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -tags aptfixture ./cmd/riot-maintenance
//	docker run --rm --network none -e RIOT_APT_FIXTURE=1 -v ...:/t:ro debian:trixie-slim /t/riot-maintenance.test -test.run TestApt_
//
// The worker is the real PlanWorker with the real PlanExecRunner, the real PlanStore (a temporary
// directory with the rights of the installer) and the production list-age wiring.

const checkFixtureID = "3db2d182-61f4-4a4a-b515-243000c0ffee"

type countingPlanRunner struct {
	inner maintenance.PlanRunner
	calls [][]string
}

func (c *countingPlanRunner) RunQuiet(ctx context.Context, path string, args []string) (maintenance.CommandResult, error) {
	c.calls = append(c.calls, append([]string{path}, args...))
	return c.inner.RunQuiet(ctx, path, args)
}

func newRealCheckWorker(t *testing.T) (*maintenance.PlanWorker, *countingPlanRunner, *maintenance.PlanStore, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "plan")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	store, err := maintenance.OpenPlanStoreAt(dir, os.Getegid(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	runner := &countingPlanRunner{inner: maintenance.PlanExecRunner{}}
	w := &maintenance.PlanWorker{Store: store, Runner: runner, TouchLists: touchAptLists, ListTimes: readAptListAge, RestoreListTimes: restoreAptListAge}
	return w, runner, store, dir
}

func checkRequestFor(id string) maintenance.PlanRequest {
	return maintenance.PlanRequest{Version: maintenance.PlanVersionCheck, CommandID: id, Mode: maintenance.PlanModeCheck}
}

// hostFingerprint is everything that Check now must leave alone: installed packages with versions,
// holds, extended states, and every file under /etc/apt.
func hostFingerprint(t *testing.T) string {
	t.Helper()
	h := sha256.New()
	for _, c := range [][]string{
		{"dpkg-query", "-W", "-f", "${Package} ${Version} ${Architecture} ${db:Status-Abbrev}\\n"},
		{"apt-mark", "showhold"},
	} {
		out, err := exec.Command(c[0], c[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", c, err, out)
		}
		h.Write(out)
	}
	if data, err := os.ReadFile("/var/lib/apt/extended_states"); err == nil {
		h.Write(data)
	}
	var files []string
	_ = filepath.WalkDir("/etc/apt", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, p := range files {
		data, _ := os.ReadFile(p)
		h.Write([]byte(p))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func candidateVersion(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("apt-cache", "policy", fixturePackage).CombinedOutput()
	if err != nil {
		t.Fatalf("apt-cache policy: %v %s", err, out)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Candidate: "); ok {
			return v
		}
	}
	return ""
}

// Covers AC-038, FR-044: a successful Check now refreshes the lists (the candidate moves to the new
// version) and changes no installed package, no hold and no file of /etc/apt. It runs exactly one
// apt command, and the list age moves to now.
func TestApt_PD_AC038_CheckNowRefreshesAndChangesNothingElse(t *testing.T) {
	f := newAptFixture(t)
	f.writeConf(fixtureHookFile, stockStampHook)
	f.setOldListAge(true)
	f.publish(2)
	if v := candidateVersion(t); v != "1" {
		t.Fatalf("setup: candidate before the check is %q, want 1", v)
	}
	before := hostFingerprint(t)
	w, runner, _, _ := newRealCheckWorker(t)

	rec, err := w.Run(context.Background(), checkRequestFor(checkFixtureID))
	if err != nil || rec.Result != maintenance.PlanResultRefreshed || rec.Outcome != "success" {
		t.Fatalf("[AC-038] want a refreshed success, got %+v, %v\n%s", rec, err, rec.Output)
	}
	if len(runner.calls) != 1 || runner.calls[0][1] != "-o" || runner.calls[0][len(runner.calls[0])-1] != "update" {
		t.Errorf("[AC-038] exactly the strict refresh must run, got %v", runner.calls)
	}
	if got := hostFingerprint(t); got != before {
		t.Errorf("[AC-038] packages, holds or /etc/apt changed during Check now")
	}
	if v := f.installedVersion(); v != "1" {
		t.Errorf("[AC-038] %s is %q after Check now, want 1 (nothing installed)", fixturePackage, v)
	}
	if v := candidateVersion(t); v != "2" {
		t.Errorf("[AC-038] the lists were not refreshed: candidate %q, want 2", v)
	}
	if _, later := agentListAge(t); !within(later, time.Now(), 5*time.Minute) {
		t.Errorf("[AC-038] a complete refresh must move the list age to now, got %v", later)
	}
}

// Covers AC-040, FR-047: with one unreachable repository Check now reports failure, installs nothing
// and does not reset the list age, with and without apt's success hook and with and without a stamp.
func TestApt_PD_AC040_CheckNowWithAnUnreachableRepositoryFailsAndKeepsTheListAge(t *testing.T) {
	for _, tc := range []struct {
		name      string
		hook      bool
		withStamp bool
	}{{"no hook, stamp", false, true}, {"no hook, no stamp", false, false}, {"stock hook, stamp", true, true}, {"stock hook, no stamp", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAptFixture(t)
			if tc.hook {
				f.writeConf(fixtureHookFile, stockStampHook)
			}
			old := f.setOldListAge(tc.withStamp)
			f.publish(2)
			f.writeSources(true)
			before := hostFingerprint(t)
			w, _, _, _ := newRealCheckWorker(t)

			rec, err := w.Run(context.Background(), checkRequestFor(checkFixtureID))
			if err == nil || rec.Result != maintenance.PlanResultFailed || rec.Outcome != "error" || rec.ExitCode == 0 {
				t.Fatalf("[AC-040] want a failed record and an error, got %+v, %v\n%s", rec, err, rec.Output)
			}
			if !strings.Contains(rec.Output, "list age not reset") {
				t.Errorf("[AC-040] the record must say the list age was kept:\n%s", rec.Output)
			}
			age, later := agentListAge(t)
			if !within(age.Dir, old, time.Millisecond) || !within(later, old, time.Millisecond) {
				t.Errorf("[AC-040] the list age moved: dir %v, later %v, want %v", age.Dir, later, old)
			}
			if got := hostFingerprint(t); got != before {
				t.Errorf("[AC-040] packages, holds or /etc/apt changed")
			}
			if v := f.installedVersion(); v != "1" {
				t.Errorf("[AC-040] installed version %q, want 1", v)
			}
		})
	}
}

// Covers AC-039: the second Check within 10 minutes is refused by root before any apt command, and
// the refused one does not count for the next; both sides of the window with the real store.
func TestApt_PD_AC039_RootRefusesASecondCheckAndRunsNoCommand(t *testing.T) {
	f := newAptFixture(t)
	f.publish(2)
	w, runner, store, _ := newRealCheckWorker(t)
	if rec, err := w.Run(context.Background(), checkRequestFor(checkFixtureID)); err != nil || rec.Result != maintenance.PlanResultRefreshed {
		t.Fatalf("setup: %+v %v", rec, err)
	}
	runner.calls = nil
	rec, err := w.Run(context.Background(), checkRequestFor("3db2d182-61f4-4a4a-b515-243000c0ffe2"))
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != "refused_check_too_soon" {
		t.Fatalf("[AC-039] want R7, got %+v, %v", rec, err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("[AC-039] a refused check runs no command: %v", runner.calls)
	}
	starts, _ := store.CheckStarts()
	if len(starts) != 1 {
		t.Errorf("[AC-039] the refused check must not count: %d starts", len(starts))
	}
}

// Covers FR-047 and the edge "apt lock held by another process": the lists lock is taken by this
// process (a POSIX lock, as apt takes it). Check now must fail, change nothing and keep the list age.
// The words of the record are printed so the report can state what an owner reads (QA).
func TestApt_PD_AC040_CheckNowWhileAnotherProgramHoldsTheListsLock(t *testing.T) {
	f := newAptFixture(t)
	old := f.setOldListAge(true)
	f.publish(2)
	lock, err := os.OpenFile("/var/lib/apt/lists/lock", os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.FcntlFlock(lock.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0}); err != nil {
		t.Fatal(err)
	}
	before := hostFingerprint(t)
	w, _, _, _ := newRealCheckWorker(t)
	start := time.Now()
	rec, err := w.Run(context.Background(), checkRequestFor(checkFixtureID))
	t.Logf("took %v; result=%q outcome=%q summary=%q\n--- output ---\n%s", time.Since(start), rec.Result, rec.Outcome, rec.Summary, rec.Output)
	if err == nil || rec.Result == maintenance.PlanResultRefreshed {
		t.Fatalf("[FR-047] a refresh that could not take the lock must not read as refreshed: %+v %v", rec, err)
	}
	if _, later := agentListAge(t); !within(later, old, time.Millisecond) {
		t.Errorf("[FR-047] the list age moved although the refresh did not happen: %v", later)
	}
	if got := hostFingerprint(t); got != before {
		t.Errorf("packages, holds or /etc/apt changed")
	}
}

// Covers NFR-005 and the edge "disk full" with real files: the archive of the result cannot be
// written after the refresh (file size limit of this process). Check now must report an error, leave
// running.json for the next start to archive as interrupted, and the next Check after the window
// must work. No command may run when the first record cannot be written.
func TestApt_PD_AC078_DiskFullAtTheStartAndAtTheEnd(t *testing.T) {
	signalIgnoreXFSZ()
	f := newAptFixture(t)
	f.publish(2)
	w, runner, _, dir := newRealCheckWorker(t)

	setFsizeLimit(t, 64)
	_, err := w.Run(context.Background(), checkRequestFor(checkFixtureID))
	setFsizeLimit(t, ^uint64(0))
	if err == nil {
		t.Fatal("[NFR-003] a run whose record cannot be written must fail")
	}
	if len(runner.calls) != 0 {
		t.Errorf("[NFR-003] no apt command may run when the record cannot be begun: %v", runner.calls)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "running.json" && !strings.HasPrefix(e.Name(), ".") {
			t.Errorf("unexpected entry %s after a failed begin", e.Name())
		}
	}
	// A later run, with room, succeeds: the damaged start must not lock the host out.
	if rec, err := w.Run(context.Background(), checkRequestFor("3db2d182-61f4-4a4a-b515-243000c0ffe3")); err != nil || rec.Result != maintenance.PlanResultRefreshed {
		t.Errorf("[AC-078] the run after the disk problem must work: %+v %v", rec, err)
	}
}

func signalIgnoreXFSZ() { signal.Ignore(syscall.SIGXFSZ) }

// setFsizeLimit sets the soft and hard file size limit of this process; ^uint64(0) is unlimited.
func setFsizeLimit(t *testing.T, n uint64) {
	t.Helper()
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: n, Max: ^uint64(0)}); err != nil {
		t.Fatalf("setrlimit: %v", err)
	}
}
