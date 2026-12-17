package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6).

// Covers AC-039 and FR-046 as AMENDED on 2026-12-16: "The server counts ... whatever its result, also
// when the agent or the root side refused it." A Check the agent refused holds the next one back; the
// server must not rest its limit on a step that the agent reports. (Before the amendment FR-046 said
// the opposite; the implementation follows the amended text on this point.)
func TestSendCommand_PD_AC039_ACheckTheAgentRefusedStillLimitsTheNextOne(t *testing.T) {
	for _, step := range []string{
		models.RefusedPatchingOff, models.RefusedHelperTooOld, models.RefusedNotApt, models.RefusedRunLimit, models.RefusedBusy,
	} {
		t.Run("[AC-039] agent step "+step, func(t *testing.T) {
			f := newCheckNowFixture(t, checkReadyUpdates(), "online")
			f.repo.Seed(&models.Command{ID: "refused-" + strconv.Itoa(len(step)), DeviceID: "dev-1", Action: models.ActionOSCheckUpdates,
				Status: "failed", Step: step, CreatedAt: updatesNow.Add(-time.Minute)})
			rec := postCommand(t, f.h, checkBody)
			assert.Equal(t, http.StatusTooManyRequests, rec.Code, "got %d %s", rec.Code, rec.Body.String())
		})
	}
}

// Covers AC-039: the window does not cross hosts. A check on another device never limits this one.
func TestSendCommand_PD_AC039_AnotherHostsCheckDoesNotLimitThisOne(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	f.repo.Seed(&models.Command{ID: "x1", DeviceID: "dev-2", Action: models.ActionOSCheckUpdates, Status: "succeeded", Step: "refreshed", CreatedAt: updatesNow.Add(-time.Minute)})
	assert.Equal(t, http.StatusCreated, postCommand(t, f.h, checkBody).Code)
}

// Covers AC-039: a run of Patch everything (os_update) is not a Check now and never limits one.
func TestSendCommand_PD_AC039_APatchRunDoesNotLimitCheckNow(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	f.repo.Seed(&models.Command{ID: "p1", DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: "succeeded", Step: "installed", CreatedAt: updatesNow.Add(-time.Minute)})
	assert.Equal(t, http.StatusCreated, postCommand(t, f.h, checkBody).Code)
}

// Covers AC-039: a Check now that failed or timed out DID run its refresh and counts ("including
// failed ones", FR-046).
func TestSendCommand_PD_AC039_AFailedOrTimedOutCheckCounts(t *testing.T) {
	for _, status := range []string{"failed", "timed_out", "succeeded"} {
		t.Run("[AC-039] status "+status, func(t *testing.T) {
			f := newCheckNowFixture(t, checkReadyUpdates(), "online")
			f.repo.Seed(&models.Command{ID: "c-" + status, DeviceID: "dev-1", Action: models.ActionOSCheckUpdates, Status: status, Step: "refresh_failed", CreatedAt: updatesNow.Add(-time.Minute)})
			assert.Equal(t, http.StatusTooManyRequests, postCommand(t, f.h, checkBody).Code)
		})
	}
}

// Covers NFR-003, AC-039: a fault reading the facts that decide Check now must refuse. It answers
// 500 and creates no command; it never lets the request through unchecked.
func TestSendCommand_PD_AC039_AFaultReadingTheFactsRefusesAndCreatesNothing(t *testing.T) {
	t.Run("[NFR-003] the host facts cannot be read", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		f.tel.Err = errors.New("database unavailable")
		rec := postCommand(t, f.h, checkBody)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
		assertNoCommandCreated(t, f.repo, "[NFR-003] unreadable host facts")
	})
	t.Run("[NFR-003] the recent commands cannot be read", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		f.repo.FailOn("RecentUpdateCommands", errors.New("database unavailable"))
		rec := postCommand(t, f.h, checkBody)
		assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
		assertNoCommandCreated(t, f.repo, "[NFR-003] unreadable recent commands")
	})
}
