//go:build linux && qadefects

package maintenance

// Added by QA Engineer (PATCH-DASH-001 slice 9, round 3). RED on purpose, behind the tag
// qadefects. Build with go test -c -tags qadefects ./internal/maintenance and run it in
// the disposable rollback container with RIOT_PREVIOUS_HELPER set to a v2.91.0 helper
// and -test.run QADefect.

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Covers AC-071 and S9-15 (DEF-10, RED on purpose): a Security only run that never finished
// leaves running.json. The documented procedure says: step 2, Patch everything first, then
// step 3. Run exactly so with the real v2.91.0 helper, Check now is still refused naming
// running.json, because Patch everything does not settle a plan running.json and step 3
// keeps it. After the documented steps Check now must work.
func TestRollback_PD_AC071_QADefect_AnUnfinishedRunIsSettledByTheDocumentedSteps(t *testing.T) {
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
		t.Fatal(err)
	}
	plan.journal = nil
	open := PlanRecord{Version: PlanVersionSecurityOnly, CommandID: generatedID(3101), Mode: PlanModeSecurityOnly, StartedAt: historyNow.Add(-time.Hour), UpdatedAt: historyNow.Add(-time.Hour), Phase: "install", Outcome: "running"}
	if err = plan.Begin(open); err != nil {
		t.Fatal(err)
	}
	plan.Close()
	check := func(n int) (string, error) {
		return runPreviousHelper(t, prev, uid, gid, PlanRequest{Version: PlanVersionCheck, CommandID: generatedID(n), Mode: PlanModeCheck})
	}

	// Step 2, then step 3, then Check now twice.
	if log, rerr := runPreviousHelper(t, prev, uid, gid, Request{Version: 1, CommandID: generatedID(3103), Mode: "full"}); rerr != nil {
		t.Fatalf("[AC-071] Patch everything (step 2): %v\n%s", rerr, log)
	}
	if out, rerr := execSh(documentedStep); rerr != nil {
		t.Fatalf("[AC-071] the documented step failed: %v\n%s", rerr, out)
	}
	for i, n := range []int{3104} {
		log, rerr := check(n)
		if rerr != nil {
			t.Fatalf("[AC-071] Check now number %d after steps 2 and 3: %v\n%s\nthe directory holds %v", i+1, rerr, log, mustReadDir(t, rollbackPlanDir))
		}
		data, rderr := os.ReadFile(filepath.Join(rollbackPlanDir, generatedID(n)+".json"))
		if rderr != nil || !bytes.Contains(data, []byte(`"result":"refreshed"`)) {
			t.Fatalf("[AC-071] no refreshed record for Check now number %d: %v\n%s", i+1, rderr, data)
		}
	}
}
