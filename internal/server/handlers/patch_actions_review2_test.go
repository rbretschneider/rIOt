package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6, second round).

// Covers AC-039, ADD S6-04: a Check that is queued, dispatched or running ends "now", so the page
// and the endpoint both refuse a second one for the whole window. The page (FleetUpdates) must read
// the facts with the same clock as the endpoint (SendCommand).
func TestFleetUpdates_PD_AC039_AnUnfinishedCheckBlocksThePageForTheWholeWindow(t *testing.T) {
	for _, status := range []string{"queued", "dispatched", "running"} {
		t.Run("[AC-039] "+status, func(t *testing.T) {
			f := newFleetUpdatesFixture(t)
			f.tel.FleetUpdateInputs[0].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
			f.cmds.Seed(&models.Command{ID: "u1", DeviceID: "dev-a", Action: "os_check_updates", Status: status,
				CreatedAt: updatesNow.Add(-25 * time.Minute)})
			_, resp := f.get(t, "")
			check := hostByID(t, resp, "dev-a").Actions.Check
			assert.False(t, check.Available, "[AC-039] an unfinished check blocks")
			assert.Equal(t, 600, check.RetryAfterS, "[AC-039] it ends now: the whole 10 minutes")
		})
	}
}

// Covers AC-039: a check that waited 25 minutes in the queue and ended 3 minutes ago: the endpoint
// refuses with 429 and 7 minutes, and a root start (8 minutes ago at the latest) is inside root's window as well.
func TestSendCommand_PD_AC039_ACheckQueued25MinutesCountsFromItsEnd(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	end := updatesNow.Add(-3 * time.Minute)
	f.repo.Seed(&models.Command{ID: "q25", DeviceID: "dev-1", Action: models.ActionOSCheckUpdates, Status: "succeeded",
		CreatedAt: updatesNow.Add(-29 * time.Minute), FinishedAt: &end})
	rec := postCommand(t, f.h, checkBody)
	require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
	assert.Equal(t, "420", rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), "Try again in 7 minutes.")

	f2 := newCheckNowFixture(t, checkReadyUpdates(), "online")
	end2 := updatesNow.Add(-10 * time.Minute)
	f2.repo.Seed(&models.Command{ID: "q26", DeviceID: "dev-1", Action: models.ActionOSCheckUpdates, Status: "succeeded",
		CreatedAt: updatesNow.Add(-36 * time.Minute), FinishedAt: &end2})
	assert.Equal(t, http.StatusCreated, postCommand(t, f2.h, checkBody).Code, "[AC-039] exactly 10:00 after the end it is accepted")
}

// Covers AC-039, clock set back by an hour: the end of the last check lies an hour ahead, so it does
// not block; the endpoint accepts.
func TestSendCommand_PD_AC039_AServerClockSetBackByAnHourDoesNotBlock(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	end := updatesNow.Add(time.Hour - 2*time.Minute)
	f.repo.Seed(&models.Command{ID: "cb", DeviceID: "dev-1", Action: models.ActionOSCheckUpdates, Status: "succeeded",
		CreatedAt: updatesNow.Add(time.Hour - 5*time.Minute), FinishedAt: &end})
	assert.Equal(t, http.StatusCreated, postCommand(t, f.h, checkBody).Code)
}
