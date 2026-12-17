package updatesview

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6).

// Covers AC-026, NFR-003: a host record that has a report time but whose report could not be
// decoded (Updates nil) counts as no report. It must not panic and must refuse as "not apt".
func TestActionInputFor_PD_AC026_AReportWithoutBodyIsNoReport(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	in := ActionInputFor(HostInput{DeviceID: "d", Status: "online", UpdatesAt: &at, Updates: nil})
	got := ComputeActions(in, at).Check
	assert.False(t, got.Available)
	assert.Equal(t, CodeNotApt, got.Code)
}

// Covers AC-026: a report body without a report time is no report either (the stored pair is
// read together; one half alone must never decide).
func TestActionInputFor_PD_AC026_AReportWithoutTimeIsNoReport(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	u := &models.UpdateInfo{PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck)}
	in := ActionInputFor(HostInput{DeviceID: "d", Status: "online", UpdatesAt: nil, Updates: u})
	got := ComputeActions(in, at).Check
	assert.False(t, got.Available)
	assert.Equal(t, CodeNotApt, got.Code)
}

// Covers AC-039, FR-046 (clock steps): the 10-minute rule on the server has no upper bound on how far
// ahead of the clock the last check may lie. Root treats a start 10 minutes or more ahead as not
// counting (InCheckWindow); the server does not. After a server clock that was corrected backwards,
// the owner reads "Try again in 191 minutes" and cannot check until the clock catches up.
// Was note QA6-N2 (fixed): before the cap this test failed.
func TestComputeActions_PD_AC039_ACheckStartedFarAheadOfTheClockDoesNotBlockForHours(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	apt := ActionInput{DeviceStatus: "online", PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck)}
	for _, ahead := range []time.Duration{10 * time.Minute, time.Hour, 3 * time.Hour, 24 * 365 * time.Hour} {
		in := apt
		last := now.Add(ahead)
		in.LastCheckAt = &last
		got := ComputeActions(in, now).Check
		if !got.Available && got.RetryAfterS > int((2*CheckInterval).Seconds()) {
			t.Errorf("[AC-039] a check %v ahead of the clock blocks for %d s; the wait must never exceed the 10 minutes of the rule", ahead, got.RetryAfterS)
		}
	}
}

// Covers AC-039: both sides of the 10 minutes at one-second resolution, with the message text.
func TestComputeActions_PD_AC039_BoundaryAndWords(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	apt := ActionInput{DeviceStatus: "online", PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck)}
	for _, tc := range []struct {
		ago  time.Duration
		ok   bool
		text string
	}{
		{10*time.Minute - time.Second, false, "Checked recently. Try again in 1 minute."},
		{9 * time.Minute, false, "Checked recently. Try again in 1 minute."},
		{8*time.Minute + 59*time.Second, false, "Checked recently. Try again in 2 minutes."},
		{time.Second, false, "Checked recently. Try again in 10 minutes."},
		{0, false, "Checked recently. Try again in 10 minutes."},
		{10 * time.Minute, true, ""},
	} {
		in := apt
		last := now.Add(-tc.ago)
		in.LastCheckAt = &last
		got := ComputeActions(in, now).Check
		if got.Available != tc.ok || got.Message != tc.text {
			t.Errorf("[AC-039] %v ago: available=%v message=%q, want %v %q", tc.ago, got.Available, got.Message, tc.ok, tc.text)
		}
	}
}
