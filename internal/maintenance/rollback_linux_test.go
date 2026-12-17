//go:build linux

package maintenance

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// PATCH-DASH-001 C25 / AC-071: going back to the previous release.
//
// The previous release's real helper binary (built from the pinned tag by the CI
// step "Previous helper against the worst-case history", or by hand) runs three
// `full` runs against a history that the new code has left at its worst case.
// The binary is not changed: it runs from its own fixed paths, so the test
// replaces the package tools in the DISPOSABLE container with stand-ins and
// refuses to run anywhere else.
//
//	RIOT_PREVIOUS_HELPER           path of the previous helper binary
//	RIOT_REQUIRE_PREVIOUS_HELPER=1 set by CI: a missing binary or fixture is a
//	                               failure, not a skip
const (
	rollbackHelperEnv  = "RIOT_PREVIOUS_HELPER"
	rollbackRequireEnv = "RIOT_REQUIRE_PREVIOUS_HELPER"
	rollbackPlanDir    = "/var/lib/riot-maintenance-plan"
	rollbackLimitDir   = "/etc/riot-maintenance"
)

// rollbackStubs are the only tools the old helper may run in a `full` run. They
// change nothing and report an apt that has nothing to do.
var rollbackStubs = map[string]string{
	"/usr/bin/apt-get": `#!/bin/sh
if [ "$1" = --version ]; then echo 'apt 2.6.1 (amd64)'; exit 0; fi
for a in "$@"; do
  case "$a" in
    upgrade|dist-upgrade) echo 'Reading package lists...'; echo 'Calculating upgrade...'; echo '0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.'; exit 0;;
  esac
done
exit 0
`,
	"/usr/bin/apt-mark":              "#!/bin/sh\nexit 0\n",
	"/usr/bin/dpkg-query":            "#!/bin/sh\nexit 0\n",
	"/usr/bin/dpkg":                  "#!/bin/sh\nexit 0\n",
	"/usr/bin/systemctl":             "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'systemd 252'; fi\nexit 0\n",
	"/usr/bin/apt-config":            "#!/bin/sh\nexit 0\n",
	"/usr/bin/needrestart":           "#!/bin/sh\nexit 0\n",
	"/usr/bin/apt-cache":             "#!/bin/sh\nexit 0\n",
	"/usr/bin/apt":                   "#!/bin/sh\nexit 0\n",
	"/usr/lib/apt/apt.systemd.daily": "#!/bin/sh\nexit 0\n",
}

func rollbackUnmet(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv(rollbackRequireEnv) == "1" {
		t.Fatalf("[AC-071] the rollback fixture is required here but cannot run: "+format, args...)
	}
	t.Skipf("[AC-071] rollback fixture not run: "+format+" (set "+rollbackHelperEnv+" in a disposable root container; CI sets "+rollbackRequireEnv+"=1)", args...)
}

// sizedRecord returns rec padded with one version change until its JSON is about
// size bytes (never more).
func sizedRecord(t *testing.T, rec Record, size int) Record {
	t.Helper()
	rec.VersionChanges = []VersionChange{{Package: "p", Before: "1", After: "2"}}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= size {
		return rec
	}
	rec.VersionChanges[0].Package = "p" + strings.Repeat("x", size-len(data)-64)
	return rec
}

func TestRollback_PD_AC071_FullHistoryThreeOldRuns(t *testing.T) {
	prev, uid, gid := rollbackFixture(t, true)
	// 3. The worst case that the new code leaves: 15 patch records at 6 MiB, 12
	// quiet records at 2 MiB, and the run's own record at the size of the
	// largest allowed (2 MiB), all through the new Store.
	store, err := OpenStoreAt(StateDir, gid)
	if err != nil {
		t.Fatalf("open the history with the new code: %v", err)
	}
	defer store.Close()
	var logged []string
	store.journal = func(line string) error { logged = append(logged, line); return nil }
	for i := 0; i < HistoryPatchRecords; i++ {
		rec := sizedRecord(t, historyOpts{id: i, startedAgo: hours(400 - i)}.record(), HistoryPatchBytes/HistoryPatchRecords-1024)
		writeRollbackRecord(t, rec, gid)
	}
	for i := 0; i < HistoryQuietRecords; i++ {
		// A quiet record must carry no version change, so its size comes from its output.
		opts := historyOpts{id: 100 + i, quiet: true, startedAgo: hours(200 - i)}
		base, err := json.Marshal(opts.record())
		if err != nil {
			t.Fatal(err)
		}
		opts.pad = HistoryQuietBytes/HistoryQuietRecords - 1024 - len(base) - 16
		rec := opts.record()
		writeRollbackRecord(t, rec, gid)
	}
	own := Record{Version: 1, CommandID: generatedID(900), Mode: "full", StartedAt: historyNow, UpdatedAt: historyNow, Phase: "accepted", Outcome: "running"}
	if err = store.Begin(own); err != nil {
		t.Fatalf("the new helper's own start was refused: %v", err)
	}
	finished := historyNow.Add(time.Minute)
	own.UpdatedAt, own.FinishedAt, own.Phase, own.Outcome, own.Summary = finished, &finished, "finished", "success", SuccessSummary
	own.Output = quietSteps
	own = sizedRecord(t, own, MaxRecordBytes-1024)
	if err = store.Finish(own); err != nil {
		t.Fatalf("the new helper's own finish failed: %v", err)
	}
	if len(logged) != 0 {
		t.Fatalf("the worst case needed no deletion, but the new code deleted: %v", logged)
	}
	records, bytesBefore := archiveTotals(t)
	t.Logf("history left by the new code: %d records, %d bytes (limit after a run: %d records, %d bytes)", records, bytesBefore, HistoryRecordsAfterRun, HistoryBytesAfterRun)
	if records != HistoryRecordsAfterRun {
		t.Fatalf("the fixture holds %d records, want the worst case of %d", records, HistoryRecordsAfterRun)
	}
	if bytesBefore > HistoryBytesAfterRun || bytesBefore < HistoryBytesAfterRun-512<<10 {
		t.Fatalf("the fixture holds %d bytes, want just under %d", bytesBefore, HistoryBytesAfterRun)
	}

	// 4. A run-limit.json and a leftover running.json, as AC-071 says. Neither
	// is known to the previous helper.
	if err = os.WriteFile(filepath.Join(rollbackLimitDir, "run-limit.json"), DefaultRunLimitBytes(), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(rollbackPlanDir, "running.json"), []byte(`{"version":3,"mode":"check"`), 0640); err != nil {
		t.Fatal(err)
	}

	// 5. Three full runs with the real previous helper.
	for run := 1; run <= 3; run++ {
		id := generatedID(1000 + run)
		request, _ := json.Marshal(Request{Version: 1, CommandID: id, Mode: "full"})
		inbox := InboxPath
		if err = os.WriteFile(inbox, request, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chown(inbox, uid, gid); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(prev)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err = cmd.Run(); err != nil {
			t.Fatalf("[AC-071] previous helper run %d of 3 failed: %v\n%s", run, err, out.String())
		}
		data, err := os.ReadFile(filepath.Join(StateDir, id+".json"))
		if err != nil {
			t.Fatalf("[AC-071] previous helper run %d left no archive: %v\n%s", run, err, out.String())
		}
		got, err := parseRecord(data)
		if err != nil || got.Outcome != "success" || got.CommandID != id {
			t.Fatalf("[AC-071] previous helper run %d: record %+v err %v\n%s", run, got, err, out.String())
		}
		n, total := archiveTotals(t)
		t.Logf("after old run %d: %d records, %d bytes, outcome %s", run, n, total, got.Outcome)
		if n != HistoryRecordsAfterRun+run {
			t.Fatalf("[AC-071] after old run %d the history holds %d records, want %d", run, n, HistoryRecordsAfterRun+run)
		}
	}
	// 6. The extra files were not touched by the old helper.
	if data, err := os.ReadFile(filepath.Join(rollbackLimitDir, "run-limit.json")); err != nil || !bytes.Equal(data, DefaultRunLimitBytes()) {
		t.Errorf("the previous helper changed the run limit setting: %q %v", data, err)
	}
}

// rollbackFixture checks that this is the disposable root container, puts the
// package stand-ins and the directories in place and returns the previous helper,
// the uid and the gid of riot. It is the first part of the worst-case test, moved
// here unchanged so that a second test can use it.
func rollbackFixture(t *testing.T, wantEmpty bool) (prev string, uid, gid int) {
	t.Helper()
	prev = os.Getenv(rollbackHelperEnv)
	switch {
	case prev == "":
		rollbackUnmet(t, "%s is not set", rollbackHelperEnv)
	case os.Geteuid() != 0:
		rollbackUnmet(t, "not root")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		rollbackUnmet(t, "this host is not a Docker container; the fixture replaces /usr/bin/apt-get and more")
	}
	if info, err := os.Stat(prev); err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		rollbackUnmet(t, "%s is not an executable file (%v)", prev, err)
	}

	// 1. The package tools: stand-ins, root-owned, 0755, like the real ones.
	for path, body := range rollbackStubs {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(path)
		if err := os.WriteFile(path, []byte(body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	// 2. The agent's account and the directories the helper expects.
	_ = exec.Command("useradd", "--system", "--no-create-home", "--shell", "/usr/sbin/nologin", "riot").Run()
	riot, err := user.Lookup("riot")
	if err != nil {
		t.Fatalf("no riot user: %v", err)
	}
	uid, _ = strconv.Atoi(riot.Uid)
	gid, _ = strconv.Atoi(riot.Gid)
	for _, d := range []struct {
		path string
		mode os.FileMode
		uid  int
		gid  int
	}{
		{"/var/lib/riot", 0750, uid, gid},
		{StateDir, 0750, 0, gid},
		{rollbackPlanDir, 0750, 0, gid},
		{rollbackLimitDir, 0755, 0, 0},
		{"/run/lock", 0755, 0, 0},
		{"/var/lib/apt/lists", 0755, 0, 0},
		{"/var/lib/apt/periodic", 0755, 0, 0},
	} {
		if err = os.MkdirAll(d.path, d.mode); err != nil {
			t.Fatal(err)
		}
		if err = os.Chown(d.path, d.uid, d.gid); err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(d.path, d.mode); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(StateDir)
	if wantEmpty && (err != nil || len(entries) != 0) {
		t.Fatalf("the history directory must start empty in a fresh container: %v %v", entries, err)
	}

	return prev, uid, gid
}

func writeRollbackRecord(t *testing.T, rec Record, gid int) {
	t.Helper()
	if err := rec.Validate(); err != nil {
		t.Fatalf("fixture record %s is invalid: %v", rec.CommandID, err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(StateDir, rec.CommandID+".json")
	if err = os.WriteFile(path, data, 0640); err != nil {
		t.Fatal(err)
	}
	if err = os.Chown(path, 0, gid); err != nil {
		t.Fatal(err)
	}
}

// archiveTotals counts the <uuid>.json records of the history and their bytes.
func archiveTotals(t *testing.T) (int, int64) {
	t.Helper()
	entries, err := os.ReadDir(StateDir)
	if err != nil {
		t.Fatal(err)
	}
	count, total := 0, int64(0)
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".json")
		if e.Name() == "current.json" || e.Name() == "update.json" || !ValidCommandID(id) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		count++
		total += info.Size()
	}
	return count, total
}

// TestRollback_PD_AC071_PreviousHelperNeverSeesARealCheckRecord is the mix of a
// new helper that ran Check now and a previous helper that runs afterwards (a
// rollback of the binary only). The records are written by the real PlanStore
// of this build, the unfinished run included. The previous helper must run a
// `full` request to success, must not touch one byte of the new directory, and
// must not announce version 3 (so a new agent sends no Check now to it).
func TestRollback_PD_AC071_PreviousHelperNeverSeesARealCheckRecord(t *testing.T) {
	prev, uid, gid := rollbackFixture(t, false)
	for _, dir := range []string{StateDir, rollbackPlanDir} {
		for _, name := range mustReadDir(t, dir) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan, err := OpenPlanStoreAt(rollbackPlanDir, gid, existingDirHas(StateDir))
	if err != nil {
		t.Fatalf("open the new directory with the new code: %v", err)
	}
	defer plan.Close()
	plan.journal = nil
	done := PlanRecord{Version: PlanVersionCheck, CommandID: generatedID(2001), Mode: PlanModeCheck, StartedAt: historyNow.Add(-2 * time.Hour), UpdatedAt: historyNow.Add(-2 * time.Hour), Phase: planPhaseAccepted, Outcome: "running"}
	if err = plan.Begin(done); err != nil {
		t.Fatal(err)
	}
	end := done.StartedAt.Add(time.Minute)
	done.UpdatedAt, done.FinishedAt, done.Phase, done.Outcome, done.Result, done.Summary = end, &end, planPhaseFinished, "success", PlanResultRefreshed, "Lists refreshed, nothing installed."
	if err = plan.Finish(done); err != nil {
		t.Fatal(err)
	}
	open := PlanRecord{Version: PlanVersionCheck, CommandID: generatedID(2002), Mode: PlanModeCheck, StartedAt: historyNow.Add(-time.Hour), UpdatedAt: historyNow.Add(-time.Hour), Phase: planPhaseRefresh, Outcome: "running"}
	if err = plan.Begin(open); err != nil {
		t.Fatal(err)
	}
	before := planDirSnapshot(t)
	if len(before) != 2 {
		t.Fatalf("[AC-071] the fixture must hold one finished record and running.json, got %v", before)
	}

	out, err := exec.Command(prev, "--capabilities").Output()
	if err != nil || !strings.HasPrefix(string(out), "request-versions=1,2\n") {
		t.Fatalf("[AC-071] the previous helper must announce versions 1,2 only: %q %v", out, err)
	}

	id := generatedID(2003)
	request, _ := json.Marshal(Request{Version: 1, CommandID: id, Mode: "full"})
	if err = os.WriteFile(InboxPath, request, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chown(InboxPath, uid, gid); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(prev)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err = cmd.Run(); err != nil {
		t.Fatalf("[AC-071] the previous helper failed with real new records beside its directory: %v\n%s", err, log.String())
	}
	if data, rerr := os.ReadFile(filepath.Join(StateDir, id+".json")); rerr != nil {
		t.Fatalf("[AC-071] no archive for the old run: %v", rerr)
	} else if got, perr := parseRecord(data); perr != nil || got.Outcome != "success" {
		t.Fatalf("[AC-071] old run record %+v %v", got, perr)
	}
	after := planDirSnapshot(t)
	if len(after) != len(before) {
		t.Fatalf("[AC-071] the previous helper changed the new directory: %v -> %v", before, after)
	}
	for name, data := range before {
		if !bytes.Equal(after[name], data) {
			t.Errorf("[AC-071] the previous helper changed %s in the new directory", name)
		}
	}
	for _, e := range mustReadDir(t, StateDir) {
		if strings.HasPrefix(e, "running") || e == generatedID(2001)+".json" || e == generatedID(2002)+".json" {
			t.Errorf("[AC-071] an entry of the new kind appeared in the old directory: %s", e)
		}
	}
}

// TestRollback_PD_AC071_PreviousHelperNeverSeesASecurityOnlyRecord is the same mix
// for slice 9: a new helper that ran Security only (an installed record with its
// plan, and an unfinished run), then the previous helper runs a `full` request after
// a rollback of the binary only. It must run to success, leave the new directory
// byte for byte as it was, and not announce version 4 (so a new agent sends no
// Security only to it).
func TestRollback_PD_AC071_PreviousHelperNeverSeesASecurityOnlyRecord(t *testing.T) {
	prev, uid, gid := rollbackFixture(t, false)
	for _, dir := range []string{StateDir, rollbackPlanDir} {
		for _, name := range mustReadDir(t, dir) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan, err := OpenPlanStoreAt(rollbackPlanDir, gid, existingDirHas(StateDir))
	if err != nil {
		t.Fatalf("open the new directory with the new code: %v", err)
	}
	defer plan.Close()
	plan.journal = nil
	done := PlanRecord{Version: PlanVersionSecurityOnly, CommandID: generatedID(2011), Mode: PlanModeSecurityOnly, StartedAt: historyNow.Add(-2 * time.Hour), UpdatedAt: historyNow.Add(-2 * time.Hour), Phase: planPhaseAccepted, Outcome: "running"}
	if err = plan.Begin(done); err != nil {
		t.Fatal(err)
	}
	end := done.StartedAt.Add(time.Minute)
	done.UpdatedAt, done.FinishedAt, done.Phase, done.Outcome, done.Result, done.Summary = end, &end, planPhaseFinished, "success", PlanResultInstalled, "Installed 1 security update."
	done.Plan = []PlanItem{{Token: "sec-a", Arch: "all", Before: "1", After: "2"}}
	if err = plan.Finish(done); err != nil {
		t.Fatal(err)
	}
	open := PlanRecord{Version: PlanVersionSecurityOnly, CommandID: generatedID(2012), Mode: PlanModeSecurityOnly, StartedAt: historyNow.Add(-time.Hour), UpdatedAt: historyNow.Add(-time.Hour), Phase: "install", Outcome: "running"}
	if err = plan.Begin(open); err != nil {
		t.Fatal(err)
	}
	before := planDirSnapshot(t)
	if len(before) != 2 {
		t.Fatalf("[AC-071] the fixture must hold one finished record and running.json, got %v", before)
	}

	out, err := exec.Command(prev, "--capabilities").Output()
	if err != nil || !strings.HasPrefix(string(out), "request-versions=1,2\n") {
		t.Fatalf("[AC-071] the previous helper must announce versions 1,2 only: %q %v", out, err)
	}

	id := generatedID(2013)
	request, _ := json.Marshal(Request{Version: 1, CommandID: id, Mode: "full"})
	if err = os.WriteFile(InboxPath, request, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chown(InboxPath, uid, gid); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(prev)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err = cmd.Run(); err != nil {
		t.Fatalf("[AC-071] the previous helper failed with real new records beside its directory: %v\n%s", err, log.String())
	}
	if data, rerr := os.ReadFile(filepath.Join(StateDir, id+".json")); rerr != nil {
		t.Fatalf("[AC-071] no archive for the old run: %v", rerr)
	} else if got, perr := parseRecord(data); perr != nil || got.Outcome != "success" {
		t.Fatalf("[AC-071] old run record %+v %v", got, perr)
	}
	after := planDirSnapshot(t)
	if len(after) != len(before) {
		t.Fatalf("[AC-071] the previous helper changed the new directory: %v -> %v", before, after)
	}
	for name, data := range before {
		if !bytes.Equal(after[name], data) {
			t.Errorf("[AC-071] the previous helper changed %s in the new directory", name)
		}
	}
	for _, e := range mustReadDir(t, StateDir) {
		if strings.HasPrefix(e, "running") || e == generatedID(2011)+".json" || e == generatedID(2012)+".json" {
			t.Errorf("[AC-071] an entry of the new kind appeared in the old directory: %s", e)
		}
	}
}

func planDirSnapshot(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, name := range mustReadDir(t, rollbackPlanDir) {
		data, err := os.ReadFile(filepath.Join(rollbackPlanDir, name))
		if err != nil {
			t.Fatal(err)
		}
		out[name] = data
	}
	return out
}

func mustReadDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
