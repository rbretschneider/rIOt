package handlers

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

// Added by QA Engineer: PATCH-DASH-001 slice 4, endpoint gaps found by mutation
// checks.

// Covers AC-026 (R1): allow_patching false in the stored report reaches the
// answer. Every other fixture sets it to true.
func TestFleetUpdates_PD_AC026_QA_PatchingOffInTheReportRefusesTheActions(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[0].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly, models.PatchActionSelected)
	f.tel.FleetUpdateInputs[0].Updates.AllowPatching = boolPtr(false)
	f.tel.FleetUpdateInputs[1].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly, models.PatchActionSelected)

	_, resp := f.get(t, "")
	a := hostByID(t, resp, "dev-a").Actions
	assert.Equal(t, "refused_patching_off", a.Check.Code, "[AC-026] R1 from the report")
	assert.Equal(t, "refused_patching_off", a.SecurityOnly.Code)
	assert.Equal(t, "refused_patching_off", a.Selected.Code)
	assert.True(t, hostByID(t, resp, "dev-b").Actions.Check.Available, "[AC-026] a host with patching on is not refused")
}

// Covers AC-010: only an enabled server mode turns auto_patch on. An empty or
// unknown stored mode (a damaged setting) must read as off, never as on.
func TestFleetUpdates_PD_AC010_QA_UnknownAutomationModeIsOff(t *testing.T) {
	for _, mode := range []string{"", "bogus", "Anytime", "disabled"} {
		f := newFleetUpdatesFixture(t)
		f.tel.FleetUpdateInputs[0].AutoPatch = true
		f.setAutoPatchMode(t, mode)
		_, resp := f.get(t, "")
		assert.False(t, hostByID(t, resp, "dev-a").AutoPatch, "[AC-010] mode %q is not an enabled mode", mode)
	}
	for _, mode := range []string{"anytime", "window"} {
		f := newFleetUpdatesFixture(t)
		f.tel.FleetUpdateInputs[0].AutoPatch = true
		f.setAutoPatchMode(t, mode)
		_, resp := f.get(t, "")
		assert.True(t, hostByID(t, resp, "dev-a").AutoPatch, "[AC-010] mode %q is enabled", mode)
	}
}

// Covers AC-039: the handler asks for Check now commands of the last 10 minutes
// and not for older ones. A check 11 minutes old does not limit the next one.
func TestFleetUpdates_PD_AC039_QA_CheckOlderThanTheWindowDoesNotLimit(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[0].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	f.cmds.Seed(&models.Command{ID: "c1", DeviceID: "dev-a", Action: "os_check_updates", Status: "succeeded",
		CreatedAt: updatesNow.Add(-11 * time.Minute)})
	_, resp := f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-a").Actions.Check.Available, "[AC-039] a check 11 minutes ago no longer limits")

	f.cmds.Seed(&models.Command{ID: "c2", DeviceID: "dev-a", Action: "os_check_updates", Status: "succeeded",
		CreatedAt: updatesNow.Add(-9 * time.Minute)})
	_, resp = f.get(t, "")
	assert.False(t, hostByID(t, resp, "dev-a").Actions.Check.Available, "[AC-039] a check 9 minutes ago does")
}

// Covers AC-018/AC-019: odd device IDs are plain data. They are 404 when no such
// device exists, never an error body that repeats the request text.
func TestFleetUpdates_PD_AC019_QA_OddDeviceIdsAreNotFoundWithoutEchoingTheRequest(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	for _, id := range []string{"x' OR '1'='1", "../../etc/passwd", "<script>alert(1)</script>", "dev-a%00", "dev-A", "‮dev-a", " dev-a"} {
		rec, _ := f.get(t, "?device="+urlEscape(id))
		assert.Equal(t, http.StatusNotFound, rec.Code, "[AC-019] %q is not a device", id)
		assert.JSONEq(t, `{"error":"device not found","code":"device_not_found"}`, rec.Body.String(), "[AC-019] the body never contains the request text")
	}
}

func urlEscape(s string) string { return url.QueryEscape(s) }

// deadlineSpy records the deadline of the context that reaches the query.
type deadlineSpy struct {
	*testutil.MockTelemetryRepo
	deadline time.Time
	has      bool
}

func (s *deadlineSpy) GetFleetUpdateInputs(ctx context.Context, deviceID string) ([]db.FleetUpdateInput, error) {
	s.deadline, s.has = ctx.Deadline()
	return s.MockTelemetryRepo.GetFleetUpdateInputs(ctx, deviceID)
}

// Covers AC-017/AC-056: the query runs under a deadline of 5 seconds, so a slow
// database ends in a 500 and cannot hold the request for ever.
func TestFleetUpdates_PD_AC056_QA_QueryRunsUnderAFiveSecondDeadline(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	spy := &deadlineSpy{MockTelemetryRepo: f.tel}
	f.h.telemetry = spy
	start := time.Now()
	rec, _ := f.get(t, "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, spy.has, "[AC-056] the query context has a deadline")
	left := spy.deadline.Sub(start)
	assert.Greater(t, left, 4*time.Second, "[AC-056] about 5 seconds")
	assert.LessOrEqual(t, left, 5*time.Second+time.Second)
}
