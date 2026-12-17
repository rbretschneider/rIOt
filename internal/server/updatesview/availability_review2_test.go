package updatesview

import (
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6, second round).

// Covers AC-039, FR-046 (clock set back): the cap of a last end that lies ahead of the clock is exactly
// the 10 minutes of the rule, the same as root's rule. 9:59 ahead blocks (until 10 minutes after that
// end), 10:00 ahead and more does not.
func TestComputeActions_PD_AC039_TheFutureEndCapIsExactlyTenMinutes(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	apt := ActionInput{DeviceStatus: "online", PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck)}
	for _, tc := range []struct {
		ahead time.Duration
		ok    bool
		text  string
	}{
		{10*time.Minute - time.Second, false, "Checked recently. Try again in 20 minutes."},
		{10 * time.Minute, true, ""},
		{10*time.Minute + time.Second, true, ""},
		{time.Hour, true, ""},
		{24 * 365 * time.Hour, true, ""},
	} {
		in := apt
		last := now.Add(tc.ahead)
		in.LastCheckAt = &last
		got := ComputeActions(in, now).Check
		if got.Available != tc.ok || got.Message != tc.text {
			t.Errorf("[AC-039] end %v ahead: available=%v message=%q, want %v %q", tc.ahead, got.Available, got.Message, tc.ok, tc.text)
		}
	}
}
