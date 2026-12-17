//go:build linux

package maintenance

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// PATCH-DASH-001 S9-05 / C39: going back to v2.91.0, the release that Check now
// shipped in. That helper already has the records directory of the new actions and
// reads every entry in it strictly, so it does not know the fields that a Security
// only record carries. What a rollback does to it is documented in
// docs/ops/os-maintenance.md ("Going back a release"): Patch everything still
// works, Check now is refused until root deletes the records of the new directory.
// This test runs the real v2.91.0 binary through exactly that sequence. CI runs it
// in the step "Previous helper against the worst-case history" with the tag of the
// release that is deployed.
//
//	RIOT_PREVIOUS_HELPER           path of the v2.91.0 helper binary
//	RIOT_REQUIRE_PREVIOUS_HELPER=1 set by CI: a missing binary is a failure

// documentedStep is the command of the root procedure "Going back a release" in
// docs/ops/os-maintenance.md, step 3, without the sudo. TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns
// keeps the doc and this constant the same.
const documentedStep = "find /var/lib/riot-maintenance-plan -maxdepth 1 -type f -name '*.json' -exec grep -q '^{\"version\":4,' {} \\; -delete"

// checkKept is the id of the Check now record that the documented step must keep.
var checkKept = generatedID(2100)

func slicesIndex(list []string, want string) (int, bool) {
	for i, s := range list {
		if s == want {
			return i, true
		}
	}
	return -1, false
}

func runPreviousHelper(t *testing.T, prev string, uid, gid int, req any) (string, error) {
	t.Helper()
	request, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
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
	err = cmd.Run()
	return log.String(), err
}

func TestRollback_PD_AC071_V291AfterASecurityOnlyRecordPatchEverythingWorksAndCheckNowNeedsTheDocumentedStep(t *testing.T) {
	prev, uid, gid := rollbackFixture(t, false)
	for _, dir := range []string{StateDir, rollbackPlanDir} {
		for _, name := range mustReadDir(t, dir) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// What the new helper leaves behind after it ran Security only: one installed
	// record with its plan, and one run that never finished.
	plan, err := OpenPlanStoreAt(rollbackPlanDir, gid, existingDirHas(StateDir))
	if err != nil {
		t.Fatalf("open the new directory with the new code: %v", err)
	}
	defer plan.Close()
	plan.journal = nil
	chk := PlanRecord{Version: PlanVersionCheck, CommandID: checkKept, Mode: PlanModeCheck, StartedAt: historyNow.Add(-3 * time.Hour), UpdatedAt: historyNow.Add(-3 * time.Hour), Phase: planPhaseAccepted, Outcome: "running"}
	if err = plan.Begin(chk); err != nil {
		t.Fatal(err)
	}
	chkEnd := chk.StartedAt.Add(time.Minute)
	chk.UpdatedAt, chk.FinishedAt, chk.Phase, chk.Outcome, chk.Result, chk.Summary = chkEnd, &chkEnd, planPhaseFinished, "success", PlanResultRefreshed, "Lists refreshed, nothing installed."
	if err = plan.Finish(chk); err != nil {
		t.Fatal(err)
	}
	done := PlanRecord{Version: PlanVersionSecurityOnly, CommandID: generatedID(2101), Mode: PlanModeSecurityOnly, StartedAt: historyNow.Add(-2 * time.Hour), UpdatedAt: historyNow.Add(-2 * time.Hour), Phase: planPhaseAccepted, Outcome: "running"}
	if err = plan.Begin(done); err != nil {
		t.Fatal(err)
	}
	end := done.StartedAt.Add(time.Minute)
	done.UpdatedAt, done.FinishedAt, done.Phase, done.Outcome, done.Result, done.Summary = end, &end, planPhaseFinished, "success", PlanResultInstalled, "Installed 1 package: sec-a 1 -> 2."
	done.Plan = []PlanItem{{Token: "sec-a", Arch: "all", Before: "1", After: "2"}}
	if err = plan.Finish(done); err != nil {
		t.Fatal(err)
	}
	open := PlanRecord{Version: PlanVersionSecurityOnly, CommandID: generatedID(2102), Mode: PlanModeSecurityOnly, StartedAt: historyNow.Add(-time.Hour), UpdatedAt: historyNow.Add(-time.Hour), Phase: "install", Outcome: "running"}
	if err = plan.Begin(open); err != nil {
		t.Fatal(err)
	}
	before := planDirSnapshot(t)
	if len(before) != 3 {
		t.Fatalf("[AC-071] the fixture must hold a Check now record, a Security only record and running.json, got %v", before)
	}

	out, err := exec.Command(prev, "--capabilities").Output()
	if err != nil || !strings.HasPrefix(string(out), "request-versions=1,2,3\n") {
		t.Fatalf("[AC-071] the helper of the deployed release must announce versions 1,2,3: %q %v", out, err)
	}

	// 1. Patch everything still works.
	fullID := generatedID(2103)
	if log, rerr := runPreviousHelper(t, prev, uid, gid, Request{Version: 1, CommandID: fullID, Mode: "full"}); rerr != nil {
		t.Fatalf("[AC-071] Patch everything must still work after a Security only record: %v\n%s", rerr, log)
	}
	if data, rerr := os.ReadFile(filepath.Join(StateDir, fullID+".json")); rerr != nil {
		t.Fatalf("[AC-071] no archive for the old run: %v", rerr)
	} else if got, perr := parseRecord(data); perr != nil || got.Outcome != "success" {
		t.Fatalf("[AC-071] old run record %+v %v", got, perr)
	}

	// 2. Check now is refused, writes no record and leaves the directory as it was.
	checkID := generatedID(2104)
	checkReq := PlanRequest{Version: PlanVersionCheck, CommandID: checkID, Mode: PlanModeCheck}
	log, rerr := runPreviousHelper(t, prev, uid, gid, checkReq)
	// The directory order decides which entry v2.91.0 refuses first: a finished
	// Security only record (unknown field) or the unfinished one (version 4).
	if rerr == nil || !(strings.Contains(log, "unknown field") || strings.Contains(log, "unsupported plan request version or mode")) {
		t.Fatalf("[AC-071] v2.91.0 must refuse Check now beside a record it cannot read (err %v):\n%s", rerr, log)
	}
	after := planDirSnapshot(t)
	if len(after) != len(before) {
		t.Fatalf("[AC-071] the refused Check now changed the directory: %v -> %v", before, after)
	}
	for name, data := range before {
		if !bytes.Equal(after[name], data) {
			t.Errorf("[AC-071] the refused Check now changed %s", name)
		}
	}

	// 3. The documented step 3 (steps 1 and 2 are checks on a real host): only the
	// files of version 4 go (the finished record and the unfinished run's running.json);
	// the Check now record stays.
	out, rerr2 := exec.Command("sh", "-c", documentedStep).CombinedOutput()
	if rerr2 != nil {
		t.Fatalf("[AC-071] the documented step failed: %v\n%s", rerr2, out)
	}
	left := mustReadDir(t, rollbackPlanDir)
	if _, kept := slicesIndex(left, checkKept+".json"); !kept {
		t.Errorf("[AC-071] the documented step deleted a Check now record: %v", left)
	}
	if _, still := slicesIndex(left, "running.json"); still {
		t.Errorf("[AC-071] the documented step left the version 4 running.json: %v", left)
	}
	if _, gone := slicesIndex(left, generatedID(2101)+".json"); gone {
		t.Errorf("[AC-071] the documented step left the Security only record: %v", left)
	}
	if log, rerr = runPreviousHelper(t, prev, uid, gid, checkReq); rerr != nil {
		t.Fatalf("[AC-071] Check now must work after the documented step: %v\n%s", rerr, log)
	}
	data, err := os.ReadFile(filepath.Join(rollbackPlanDir, checkID+".json"))
	if err != nil || !bytes.Contains(data, []byte(`"result":"refreshed"`)) {
		t.Fatalf("[AC-071] no refreshed record for Check now after the documented step: %v\n%s", err, data)
	}
}

// The ops doc, README and CHANGELOG print the command of the documented step; this
// test keeps them the same as the command that the rollback test runs. It reads the
// files of the repository, so it is skipped where only the test binary is present.
func TestRollback_PD_AC071_TheDocumentedStepIsTheOneTheTestRuns(t *testing.T) {
	for _, path := range []string{"../../docs/ops/os-maintenance.md", "../../README.md", "../../CHANGELOG.md"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("the repository files are not here: %v", err)
		}
		if !strings.Contains(string(data), "sudo "+documentedStep) {
			t.Errorf("[AC-071] %s does not print the documented step exactly as the rollback test runs it", path)
		}
	}
}
