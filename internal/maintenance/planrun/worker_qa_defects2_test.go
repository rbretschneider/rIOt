//go:build qadefects

package planrun

// Added by QA Engineer (PATCH-DASH-001 slice 9, round 2). These tests are RED on
// purpose: they state what FRD AC-049 and ADD 6.5 require of a failed verification and
// the worker does not do. They sit behind the build tag qadefects so that the normal
// run stays green. Run them with:
//   go test -tags qadefects -run QADefect ./internal/maintenance/planrun
// DEF-8 is the number in docs/qa/PATCH-DASH-001-s9-qa-report.md (round 2).

import (
	"context"
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Covers AC-049 and FR-051 (DEF-8): a result that differs from the plan is failed and
// its text names the difference. ADD 6.5: "Failed: the result differs from the plan:
// NAMES." The dashboard shows only the text of the result, so the names must be in it.
func TestRun_PD_AC049_QADefect_ADifferenceFromThePlanIsNamedInTheResultText(t *testing.T) {
	w := newWorld(t)
	w.afterInstall = rowsBefore // the command exited 0 but nothing changed
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil || rec.Step != models.PatchStepVerifyFailed || len(rec.Difference) == 0 {
		t.Fatalf("[AC-049] setup: step %q difference %v err %v", rec.Step, rec.Difference, err)
	}
	if !strings.Contains(rec.Summary, rec.Difference[0].Token) || !strings.Contains(rec.Summary, "differs from the plan") {
		t.Errorf("[AC-049] the text must say that the result differs from the plan and name %q: %q", rec.Difference[0].Token, rec.Summary)
	}
}

// Covers AC-049 and FR-051 (DEF-8): a check after the install that does not finish is
// failed with "The packages were installed, but the check afterwards did not finish."
// and the packages that were installed, named.
func TestRun_PD_AC049_QADefect_ACheckThatDoesNotFinishNamesWhatWasInstalled(t *testing.T) {
	w := newWorld(t)
	w.checkOut = maintenance.PlanOutput{TimedOut: true, Interrupted: true}
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil || rec.Step != models.PatchStepVerifyFailed {
		t.Fatalf("[AC-049] setup: result %q step %q err %v", rec.Result, rec.Step, err)
	}
	if !strings.Contains(rec.Summary, "were installed, but the check afterwards did not finish") || !strings.Contains(rec.Summary, "sec-a") {
		t.Errorf("[AC-049] the text must say the packages were installed, that the check did not finish, and name them: %q", rec.Summary)
	}
}
