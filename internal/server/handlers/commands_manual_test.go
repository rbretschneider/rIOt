package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (e *pathEnv) devRepo() *testutil.MockDeviceRepo { return e.h.devices.(*testutil.MockDeviceRepo) }

const agentUpdateBody = `{"action":"agent_update","params":{}}`

func (e *pathEnv) sendCommand(deviceID, body string) (int, string) {
	e.t.Helper()
	rec := e.post("/api/v1/devices/{id}/commands", "/api/v1/devices/"+deviceID+"/commands", body, e.h.SendCommand)
	return rec.Code, rec.Body.String()
}

func TestAC029_ManualDeviceRefusesAgentUpdateWith422(t *testing.T) {
	for _, online := range []bool{true, false} {
		e := newPathEnv(t, online)
		d := e.devRepo().Devices["dev-1"]
		d.OSFamily = models.OSFamilyMacOS
		d.SelfUpdate, d.SelfUpdateReason = models.SelfUpdateNo, models.SelfUpdateReasonNoLauncher
		if !online {
			d.Status = models.DeviceStatusOffline
		}

		code, body := e.sendCommand("dev-1", agentUpdateBody)

		assert.Equal(t, http.StatusUnprocessableEntity, code, "online=%v body: %s", online, body)
		var got map[string]string
		require.NoError(t, json.Unmarshal([]byte(body), &got))
		assert.Equal(t, map[string]string{
			"error":  "This device cannot update its agent itself. Update it by hand with the install script of the new release.",
			"code":   "manual_update",
			"reason": "no_launcher",
		}, got, "the body is exactly the contract of 6.4")
		assert.Empty(t, e.commandsOf(models.ActionAgentUpdate), "online=%v: no command row may be created", online)
	}
}

func TestAC029_OldWindowsAgentWithoutReportIsManualWithEmptyReason(t *testing.T) {
	e := newPathEnv(t, true)
	e.devRepo().Devices["dev-1"].OSFamily = models.OSFamilyWindows

	code, body := e.sendCommand("dev-1", agentUpdateBody)

	assert.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Contains(t, body, `"reason":""`)
	assert.Empty(t, e.commandsOf(models.ActionAgentUpdate))
}

func TestAC029_UpdatableDevicesStillGetTheCommand(t *testing.T) {
	cases := map[string]func(d *models.Device){
		"linux, nothing reported":   func(d *models.Device) { d.OSFamily = models.OSFamilyLinux },
		"unknown system, no report": func(d *models.Device) {},
		"macos with launcher": func(d *models.Device) {
			d.OSFamily, d.SelfUpdate = models.OSFamilyMacOS, models.SelfUpdateYes
		},
	}
	for name, setup := range cases {
		e := newPathEnv(t, true)
		setup(e.devRepo().Devices["dev-1"])

		code, body := e.sendCommand("dev-1", agentUpdateBody)

		assert.Equal(t, http.StatusCreated, code, "%s: %s", name, body)
		assert.Len(t, e.commandsOf(models.ActionAgentUpdate), 1, name)
	}
}

func TestAC029_ManualRuleDoesNotTouchOtherActions(t *testing.T) {
	e := newPathEnv(t, true)
	d := e.devRepo().Devices["dev-1"]
	d.OSFamily, d.SelfUpdate = models.OSFamilyMacOS, models.SelfUpdateNo

	code, body := e.sendCommand("dev-1", `{"action":"reboot","params":{}}`)

	assert.Equal(t, http.StatusCreated, code, body)
}

func TestAC029_ConflictStays409(t *testing.T) {
	e := newPathEnv(t, true)
	e.devRepo().Devices["dev-1"].OSFamily = models.OSFamilyLinux
	first, _ := e.sendCommand("dev-1", agentUpdateBody)
	require.Equal(t, http.StatusCreated, first)

	code, body := e.sendCommand("dev-1", agentUpdateBody)

	assert.Equal(t, http.StatusConflict, code, body)
}
