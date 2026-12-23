package handlers

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 9: POST /api/v1/devices/{id}/commands with os_update and
// mode security_only.

const securityOnlyBody = `{"action":"os_update","params":{"mode":"security_only"}}`

func securityReadyUpdates() *models.UpdateInfo {
	u := freshApt(2, 1)
	u.PatchActions = models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly)
	return u
}

func TestSendCommand_PD_AC029_SecurityOnlyIsStoredWithItsModeAloneAndNoRebootDecision(t *testing.T) {
	f := newCheckNowFixture(t, securityReadyUpdates(), "online")
	rec := postCommand(t, f.h, securityOnlyBody)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	cmd := onlyCommand(t, f.repo)
	assert.Equal(t, models.ActionOSUpdate, cmd.Action)
	assert.Equal(t, map[string]interface{}{"mode": "security_only"}, map[string]interface{}(cmd.Params),
		"[AC-029] the stored parameters are the mode alone: no reboot key, no include_reboot_class, no extra-updater budget")
	assert.Equal(t, []string{models.TargetKeyHost}, cmd.TargetKeys, "[AC-029] it holds the host key like every host action")
}

func TestSendCommand_PD_AC029_SecurityOnlyRefusalsHaveTheirCodesAndNameTheOldSide(t *testing.T) {
	with := func(mut func(u *models.UpdateInfo)) *models.UpdateInfo {
		u := securityReadyUpdates()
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
		{"R5 offline", securityReadyUpdates(), "offline", "refused_offline", 422},
		{"R4 not apt", with(func(u *models.UpdateInfo) { u.PackageManager = "dnf" }), "online", "refused_not_apt", 422},
		{"R2 a slice 6 agent with a version 3 helper", with(func(u *models.UpdateInfo) { u.PatchActions = models.NewPatchActionList("check") }), "online", "refused_agent_too_old", 422},
		{"R2 an agent from before the actions", with(func(u *models.UpdateInfo) { u.PatchActions = nil }), "online", "refused_agent_too_old", 422},
		{"R3 a new agent with a version 3 helper", with(func(u *models.UpdateInfo) {
			u.PatchActions = models.NewPatchActionList("check", "agent_security_only")
		}), "online", "refused_helper_too_old", 422},
		{"R3 an old helper", with(func(u *models.UpdateInfo) { u.PatchActions = models.NewPatchActionList() }), "online", "refused_helper_too_old", 422},
		{"R1 patching off", with(func(u *models.UpdateInfo) { u.AllowPatching = boolPtr(false) }), "online", "refused_patching_off", 403},
	}
	for _, tc := range cases {
		t.Run("[AC-029] "+tc.name, func(t *testing.T) {
			f := newCheckNowFixture(t, tc.updates, tc.status)
			rec := postCommand(t, f.h, securityOnlyBody)
			require.Equal(t, tc.http, rec.Code, rec.Body.String())
			assert.Equal(t, tc.code, errorCode(t, rec))
			assertNoCommandCreated(t, f.repo, "[AC-029] "+tc.name)
		})
	}
}

func TestSendCommand_PD_AC068_SecurityOnlyBodyIsClosed(t *testing.T) {
	for name, body := range map[string]string{
		"a reboot key":           `{"action":"os_update","params":{"mode":"security_only","reboot_if_required":true}}`,
		"include_reboot_class":   `{"action":"os_update","params":{"mode":"security_only","include_reboot_class":true}}`,
		"an extra-updater key":   `{"action":"os_update","params":{"mode":"security_only","exclude_extra_updaters":true}}`,
		"packages":               `{"action":"os_update","params":{"mode":"security_only","packages":["curl"]}}`,
		"a top-level mode":       `{"action":"os_update","mode":"security_only"}`,
		"an unknown top key":     `{"action":"os_update","params":{"mode":"security_only"},"packages":["curl"]}`,
		"a mode of another case": `{"action":"os_update","params":{"mode":"Security_Only"}}`,
		"selected":               `{"action":"os_update","params":{"mode":"selected"}}`,
	} {
		t.Run("[AC-068] "+name, func(t *testing.T) {
			f := newCheckNowFixture(t, securityReadyUpdates(), "online")
			rec := postCommand(t, f.h, body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "invalid_request", errorCode(t, rec))
			assertNoCommandCreated(t, f.repo, "[AC-068] "+name)
		})
	}
}

func TestSendCommand_PD_AC068_AFullPatchStillStampsNothingNewAndSecurityOnlyIsNeverBulk(t *testing.T) {
	f := newCheckNowFixture(t, securityReadyUpdates(), "online")
	rec := postCommand(t, f.h, `{"action":"os_update","params":{"mode":"full"}}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestSendCommand_PD_AC029_SecurityOnlyForAnUnknownDeviceIs404(t *testing.T) {
	f := newCheckNowFixture(t, securityReadyUpdates(), "online")
	f.tel.FleetUpdateInputs = nil
	rec := postCommand(t, f.h, securityOnlyBody)
	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
	assertNoCommandCreated(t, f.repo, "[AC-029] unknown device")
}
