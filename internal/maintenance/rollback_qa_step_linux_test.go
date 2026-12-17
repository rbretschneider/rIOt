//go:build linux

package maintenance

// Added by QA Engineer (PATCH-DASH-001 slice 9, round 3). Covers AC-071 and S9-15: the
// documented rollback step deletes exactly the records of version 4 and nothing else.
// It runs in the same disposable container as the rollback tests (rollbackFixture
// refuses to run anywhere else) and needs only the path of any executable file in
// RIOT_PREVIOUS_HELPER, because it never starts the helper.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRollback_PD_AC071_QA_TheDocumentedStepRemovesAVersion4RunningJsonAndKeepsCheckRecordsAndTheRunLimitHistory(t *testing.T) {
	_, _, gid := rollbackFixture(t, false)
	for _, dir := range []string{StateDir, rollbackPlanDir} {
		for _, name := range mustReadDir(t, dir) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan, err := OpenPlanStoreAt(rollbackPlanDir, gid, existingDirHas(StateDir))
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	plan.journal = nil
	finish := func(rec PlanRecord, result, summary string) {
		if result == PlanResultInstalled {
			rec.Plan = []PlanItem{{Token: "sec-a", Arch: "all", Before: "1", After: "2"}}
		}
		end := rec.StartedAt.Add(time.Minute)
		rec.UpdatedAt, rec.FinishedAt, rec.Phase, rec.Outcome, rec.Result, rec.Summary = end, &end, planPhaseFinished, "success", result, summary
		if err := plan.Finish(rec); err != nil {
			t.Fatal(err)
		}
	}
	begin := func(version int, mode string, n int, ago time.Duration) PlanRecord {
		rec := PlanRecord{Version: version, CommandID: generatedID(n), Mode: mode, StartedAt: historyNow.Add(-ago), UpdatedAt: historyNow.Add(-ago), Phase: planPhaseAccepted, Outcome: "running"}
		if err := plan.Begin(rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	// Two Security only archives (one of them nothing-to-do with a long summary), a Check
	// now archive whose text contains the very bytes the step looks for, and a run that
	// has not finished (running.json).
	finish(begin(PlanVersionSecurityOnly, PlanModeSecurityOnly, 3001, 5*time.Hour), PlanResultInstalled, "Installed 1 package: sec-a 1 -> 2.")
	finish(begin(PlanVersionSecurityOnly, PlanModeSecurityOnly, 3002, 4*time.Hour), PlanResultNothing, "Nothing to do. No security updates are available.")
	finish(begin(PlanVersionCheck, PlanModeCheck, 3003, 3*time.Hour), PlanResultRefreshed, `{"version":4, is only text here`)
	begin(PlanVersionSecurityOnly, PlanModeSecurityOnly, 3004, 2*time.Hour)

	// The run limit history of the old directory and a temp file that must stay.
	history := filepath.Join(StateDir, generatedID(3005)+".json")
	if err := os.WriteFile(history, []byte(`{"version":4,"note":"old directory, not ours to delete"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(rollbackPlanDir, ".record-00000000000000000000000000000001")
	if err := os.WriteFile(temp, []byte(`{"version":4,"x":1}`), 0o640); err != nil {
		t.Fatal(err)
	}
	before := planDirSnapshot(t)
	if _, ok := before["running.json"]; !ok || len(before) < 5 {
		t.Fatalf("[AC-071] fixture: %v", before)
	}
	historyBefore, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}

	if out, rerr := execSh(documentedStep); rerr != nil {
		t.Fatalf("[AC-071] the documented step failed: %v\n%s", rerr, out)
	}

	after := planDirSnapshot(t)
	if _, ok := after["running.json"]; ok {
		t.Errorf("[AC-071] the documented step must remove the version 4 running.json of an unfinished Security only run")
	}
	if _, ok := after[generatedID(3003)+".json"]; !ok {
		t.Errorf("[AC-071] the documented step deleted a Check now record whose text contains the searched bytes")
	}
	for _, n := range []int{3001, 3002} {
		if _, ok := after[generatedID(n)+".json"]; ok {
			t.Errorf("[AC-071] the Security only record %d is still there", n)
		}
	}
	if got, ok := after[filepath.Base(temp)]; !ok || !bytes.Equal(got, []byte(`{"version":4,"x":1}`)) {
		t.Errorf("[AC-071] a file that is not a .json record was touched")
	}
	if now, rerr := os.ReadFile(history); rerr != nil || !bytes.Equal(now, historyBefore) {
		t.Errorf("[AC-071] the run limit history of the old directory was touched: %v", rerr)
	}
	for name, data := range before {
		if strings.HasPrefix(string(data), `{"version":4,`) && strings.HasSuffix(name, ".json") {
			if _, ok := after[name]; ok {
				t.Errorf("[AC-071] %s starts with the version 4 bytes and was not deleted", name)
			}
		}
	}
}

func execSh(script string) (string, error) {
	out, err := exec.Command("sh", "-c", script).CombinedOutput()
	return string(out), err
}

// Covers AC-071 and S9-15: a running.json of version 3 (an unfinished Check now) is not
// a Security only file and stays.
func TestRollback_PD_AC071_QA_TheDocumentedStepKeepsAVersion3RunningJson(t *testing.T) {
	_, _, gid := rollbackFixture(t, false)
	for _, dir := range []string{StateDir, rollbackPlanDir} {
		for _, name := range mustReadDir(t, dir) {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan, err := OpenPlanStoreAt(rollbackPlanDir, gid, existingDirHas(StateDir))
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	plan.journal = nil
	rec := PlanRecord{Version: PlanVersionCheck, CommandID: generatedID(3011), Mode: PlanModeCheck, StartedAt: historyNow.Add(-time.Hour), UpdatedAt: historyNow.Add(-time.Hour), Phase: planPhaseAccepted, Outcome: "running"}
	if err = plan.Begin(rec); err != nil {
		t.Fatal(err)
	}
	before := planDirSnapshot(t)
	if out, rerr := execSh(documentedStep); rerr != nil {
		t.Fatalf("[AC-071] the documented step failed: %v\n%s", rerr, out)
	}
	after := planDirSnapshot(t)
	if got, ok := after["running.json"]; !ok || !bytes.Equal(got, before["running.json"]) {
		t.Errorf("[AC-071] the documented step touched the running.json of a Check now run")
	}
}
