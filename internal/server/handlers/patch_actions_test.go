package handlers

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/updatesview"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

// PATCH-DASH-001 slice 6: POST /api/v1/devices/{id}/commands with os_check_updates.

const checkBody = `{"action":"os_check_updates","params":{}}`

func checkReadyUpdates() *models.UpdateInfo {
	u := freshApt(2, 1)
	u.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	return u
}

type checkNowFixture struct {
	h    *Handlers
	repo *testutil.MockCommandRepo
	tel  *testutil.MockTelemetryRepo
}

func newCheckNowFixture(t *testing.T, updates *models.UpdateInfo, status string) *checkNowFixture {
	t.Helper()
	h, repo, tel := newAuthTestHandlers(t, nil)
	h.now = func() time.Time { return updatesNow }
	tel.FleetUpdateInputs = []db.FleetUpdateInput{{DeviceID: "dev-1", Hostname: "alpha", Status: status, OSFamily: "linux",
		UpdatesAt: timePtr(updatesNow.Add(-time.Minute)), Updates: updates}}
	if updates == nil {
		tel.FleetUpdateInputs[0].UpdatesAt = nil
	}
	return &checkNowFixture{h: h, repo: repo, tel: tel}
}

func TestSendCommand_PD_AC038_CheckNowIsAcceptedAndStoredWithNoParams(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	rec := postCommand(t, f.h, checkBody)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	cmd := onlyCommand(t, f.repo)
	assert.Equal(t, models.ActionOSCheckUpdates, cmd.Action)
	assert.Empty(t, cmd.Params, "[AC-038] a Check now stores no parameters")
	assert.Equal(t, []string{models.TargetKeyHost}, cmd.TargetKeys, "[AC-038] it holds the host key like every host action")
	assert.EqualValues(t, int((15 * time.Minute).Seconds()), cmd.ExecDeadlineS, "[AC-070] the default class's server deadline")

	t.Run("[AC-038] a body with no params key is the same", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		rec := postCommand(t, f.h, `{"action":"os_check_updates"}`)
		assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	})
}

func TestSendCommand_PD_AC038_CheckNowTakesNoParametersAndNoExtraKeys(t *testing.T) {
	for name, body := range map[string]string{
		"a mode":               `{"action":"os_check_updates","params":{"mode":"security_only"}}`,
		"an unknown parameter": `{"action":"os_check_updates","params":{"x":1}}`,
		"include_reboot_class": `{"action":"os_check_updates","params":{"include_reboot_class":true}}`,
		"a top-level mode":     `{"action":"os_check_updates","mode":"full"}`,
		"a capital Params key": `{"action":"os_check_updates","Params":{"x":1}}`,
		"an unknown top key":   `{"action":"os_check_updates","params":{},"packages":["curl"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newCheckNowFixture(t, checkReadyUpdates(), "online")
			rec := postCommand(t, f.h, body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "invalid_request", errorCode(t, rec))
			assertNoCommandCreated(t, f.repo, "[AC-038] "+name)
		})
	}
}

func TestSendCommand_PD_AC026_CheckNowRefusalsHaveTheirCodesAndStatuses(t *testing.T) {
	apt := func(mut func(u *models.UpdateInfo)) *models.UpdateInfo {
		u := checkReadyUpdates()
		mut(u)
		return u
	}
	cases := []struct {
		name    string
		updates *models.UpdateInfo
		status  string
		code    string
		http    int
	}{
		{"R5 offline", checkReadyUpdates(), "offline", "refused_offline", 422},
		{"R4 not apt", apt(func(u *models.UpdateInfo) { u.PackageManager = "dnf" }), "online", "refused_not_apt", 422},
		{"R4 no report at all", nil, "online", "refused_not_apt", 422},
		{"R2 old agent", apt(func(u *models.UpdateInfo) { u.PatchActions = nil }), "online", "refused_agent_too_old", 422},
		{"R3 old helper", apt(func(u *models.UpdateInfo) { u.PatchActions = models.NewPatchActionList() }), "online", "refused_helper_too_old", 422},
		{"R1 patching off", apt(func(u *models.UpdateInfo) { u.AllowPatching = boolPtr(false) }), "online", "refused_patching_off", 403},
		{"R5 before R4", apt(func(u *models.UpdateInfo) { u.PackageManager = "dnf" }), "offline", "refused_offline", 422},
		{"R3 before R1", apt(func(u *models.UpdateInfo) {
			u.PatchActions = models.NewPatchActionList()
			u.AllowPatching = boolPtr(false)
		}), "online", "refused_helper_too_old", 422},
	}
	for _, tc := range cases {
		t.Run("[AC-026] "+tc.name, func(t *testing.T) {
			f := newCheckNowFixture(t, tc.updates, tc.status)
			rec := postCommand(t, f.h, checkBody)
			require.Equal(t, tc.http, rec.Code, rec.Body.String())
			assert.Equal(t, tc.code, errorCode(t, rec))
			assert.Contains(t, rec.Body.String(), `"error":"`+models.RefusalMessage(tc.code, 0, nil)+`"`, "the message is the FRD text")
			assertNoCommandCreated(t, f.repo, "[AC-026] "+tc.name)
		})
	}
}

func TestSendCommand_PD_AC026_AnOldAgentIsNotToldToRunTheInstaller(t *testing.T) {
	u := checkReadyUpdates()
	u.PatchActions = nil
	f := newCheckNowFixture(t, u, "online")
	rec := postCommand(t, f.h, checkBody)
	assert.NotContains(t, rec.Body.String(), "install.sh", "[AC-026] only the agent is old: the installer is not the remedy")
	assert.Contains(t, rec.Body.String(), "The agent must be updated")
}

func TestSendCommand_PD_AC039_CheckNowTenMinuteRuleOnTheServer(t *testing.T) {
	seed := func(f *checkNowFixture, age time.Duration, status, step string) {
		f.repo.Seed(&models.Command{ID: "old-" + strconv.Itoa(len(f.repo.Commands)), DeviceID: "dev-1", Action: models.ActionOSCheckUpdates,
			Status: status, Step: step, CreatedAt: updatesNow.Add(-age)})
	}
	t.Run("[AC-039] 9:59 ago is refused with Retry-After", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		seed(f, 10*time.Minute-time.Second, "succeeded", "refreshed")
		before := len(f.repo.Commands)
		rec := postCommand(t, f.h, checkBody)
		require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
		assert.Equal(t, "refused_check_too_soon", errorCode(t, rec))
		assert.Equal(t, "1", rec.Header().Get("Retry-After"))
		assert.Contains(t, rec.Body.String(), "Checked recently. Try again in 1 minute.")
		assert.Len(t, f.repo.Commands, before, "no command is created")
	})
	t.Run("[AC-039] 10:00 ago is accepted", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		seed(f, 10*time.Minute, "succeeded", "refreshed")
		assert.Equal(t, http.StatusCreated, postCommand(t, f.h, checkBody).Code)
	})
	t.Run("[AC-039] the limit does not rest on the step the agent reports", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		seed(f, time.Minute, "failed", "refused_whatever")
		assert.Equal(t, http.StatusTooManyRequests, postCommand(t, f.h, checkBody).Code, "an agent that writes refused_ must not lift the limit")
	})
	t.Run("[AC-039] a cancelled or expired check does not count", func(t *testing.T) {
		f := newCheckNowFixture(t, checkReadyUpdates(), "online")
		seed(f, time.Minute, "cancelled", "")
		seed(f, time.Minute, "expired", "")
		assert.Equal(t, http.StatusCreated, postCommand(t, f.h, checkBody).Code)
	})
}

func TestSendCommand_PD_AC026_PageAndEndpointAgree(t *testing.T) {
	for name, mut := range map[string]func(u *models.UpdateInfo){
		"ready":   func(u *models.UpdateInfo) {},
		"no list": func(u *models.UpdateInfo) { u.PatchActions = nil },
		"old":     func(u *models.UpdateInfo) { u.PatchActions = models.NewPatchActionList() },
		"off":     func(u *models.UpdateInfo) { u.AllowPatching = boolPtr(false) },
		"dnf":     func(u *models.UpdateInfo) { u.PackageManager = "dnf" },
	} {
		t.Run(name, func(t *testing.T) {
			u := checkReadyUpdates()
			mut(u)
			f := newCheckNowFixture(t, u, "online")
			host := updatesview.HostInput{DeviceID: "dev-1", Status: "online", UpdatesAt: timePtr(updatesNow), Updates: u}
			page := updatesview.ComputeActions(updatesview.ActionInputFor(host), updatesNow).Check
			rec := postCommand(t, f.h, checkBody)
			if page.Available {
				assert.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
				return
			}
			assert.Equal(t, page.Code, errorCode(t, rec), "[AC-026] the endpoint refuses with the code the page shows")
		})
	}
}

func TestSendCommand_PD_AC038_CheckNowForAnUnknownDeviceIs404(t *testing.T) {
	f := newCheckNowFixture(t, checkReadyUpdates(), "online")
	f.tel.FleetUpdateInputs = nil
	rec := postCommand(t, f.h, checkBody)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "device_not_found", errorCode(t, rec))
}

// Covers AC-039 (ADD S6-04): the window counts from the END of the last check, so a check that waited
// in the queue does not open the button before root's own window has passed.
func TestSendCommand_PD_AC039_CheckNowCountsFromTheEndOfTheLastOne(t *testing.T) {
	seed := func(f *checkNowFixture, created time.Duration, status string, end *time.Duration) {
		c := &models.Command{ID: "old-" + strconv.Itoa(len(f.repo.Commands)), DeviceID: "dev-1", Action: models.ActionOSCheckUpdates,
			Status: status, CreatedAt: updatesNow.Add(-created)}
		if end != nil {
			at := updatesNow.Add(-*end)
			c.FinishedAt, c.UpdatedAt = &at, at
		}
		f.repo.Seed(c)
	}
	dur := func(d time.Duration) *time.Duration { return &d }
	for _, tc := range []struct {
		name string
		made time.Duration
		st   string
		end  *time.Duration
		want int
	}{
		{"created 40 minutes ago, ended 9:59 ago", 40 * time.Minute, "succeeded", dur(10*time.Minute - time.Second), http.StatusTooManyRequests},
		{"created 40 minutes ago, ended 10:00 ago", 40 * time.Minute, "succeeded", dur(10 * time.Minute), http.StatusCreated},
		{"queued", 20 * time.Minute, "queued", nil, http.StatusTooManyRequests},
		{"dispatched", 20 * time.Minute, "dispatched", nil, http.StatusTooManyRequests},
		{"running", 20 * time.Minute, "running", nil, http.StatusTooManyRequests},
		{"timed out a minute ago", 20 * time.Minute, "timed_out", dur(time.Minute), http.StatusTooManyRequests},
	} {
		t.Run("[AC-039] "+tc.name, func(t *testing.T) {
			f := newCheckNowFixture(t, checkReadyUpdates(), "online")
			seed(f, tc.made, tc.st, tc.end)
			assert.Equal(t, tc.want, postCommand(t, f.h, checkBody).Code)
		})
	}
}
