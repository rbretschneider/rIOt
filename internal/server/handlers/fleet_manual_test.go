package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (e *pathEnv) addDevice(id, family, selfUpdate string, status models.DeviceStatus) {
	e.devRepo().Devices[id] = &models.Device{ID: id, Hostname: id, Status: status, AgentVersion: "1.0.0",
		OSFamily: family, SelfUpdate: selfUpdate}
}

func TestAC027_BulkUpdateCountsManualDevicesAndSendsNoCommandToThem(t *testing.T) {
	e := newPathEnv(t, true)
	e.devRepo().Devices["dev-1"].OSFamily = models.OSFamilyLinux
	e.addDevice("lin-2", models.OSFamilyLinux, "", models.DeviceStatusOnline)
	e.addDevice("off-3", models.OSFamilyLinux, "", models.DeviceStatusOffline)
	e.addDevice("mac-1", models.OSFamilyMacOS, "", models.DeviceStatusOnline)
	e.addDevice("win-1", models.OSFamilyWindows, models.SelfUpdateNo, models.DeviceStatusOffline)

	rec := e.post("/api/v1/fleet/bulk-update", "/api/v1/fleet/bulk-update", `{"version":"1.0.0"}`, e.h.BulkUpdateAgents)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got map[string]int
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, 2, got["manual"], "mac-1 and the offline win-1 are manual, online or not")
	assert.Equal(t, 1, got["skipped"], "only the offline updatable device is skipped; manual ones are not")
	assert.Equal(t, 5, got["total"], "total includes the manual devices")
	assert.Equal(t, 2, got["sent"]+got["queued"], "the two online updatable devices get a command")
	for _, c := range e.commandsOf(models.ActionAgentUpdate) {
		assert.NotContains(t, []string{"mac-1", "win-1"}, c.DeviceID, "a manual device must get no command")
	}
}

func TestAC027_BulkUpdateWithOnlyManualDevicesSendsNothing(t *testing.T) {
	e := newPathEnv(t, true)
	e.devRepo().Devices["dev-1"].SelfUpdate = models.SelfUpdateNo
	e.addDevice("mac-1", models.OSFamilyMacOS, "", models.DeviceStatusOnline)

	rec := e.post("/api/v1/fleet/bulk-update", "/api/v1/fleet/bulk-update", `{"version":"1.0.0"}`, e.h.BulkUpdateAgents)

	var got map[string]int
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, map[string]int{"sent": 0, "queued": 0, "skipped": 0, "conflicts": 0, "total": 2, "manual": 2}, got)
	assert.Empty(t, e.commandsOf(models.ActionAgentUpdate))
}

func TestAC027_AgentVersionSummaryCarriesManualPerVersion(t *testing.T) {
	e := newPathEnv(t, true)
	e.addDevice("mac-1", models.OSFamilyMacOS, "", models.DeviceStatusOnline)
	e.addDevice("mac-2", models.OSFamilyMacOS, models.SelfUpdateYes, models.DeviceStatusOnline)

	rec := e.post("/api/v1/fleet/agent-versions", "/api/v1/fleet/agent-versions", ``, e.h.AgentVersionSummary)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got []map[string]interface{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got, 1)
	assert.EqualValues(t, 3, got[0]["count"], "count stays the total")
	assert.EqualValues(t, 1, got[0]["manual"], "only mac-1 is manual")
}

func TestAC026_ListDevicesCarriesComputedFields(t *testing.T) {
	e := newPathEnv(t, true)
	e.addDevice("mac-1", models.OSFamilyMacOS, models.SelfUpdateNo, models.DeviceStatusOnline)
	e.devRepo().Devices["mac-1"].SelfUpdateReason = models.SelfUpdateReasonUnsafeFolder

	rec := e.post("/api/v1/devices", "/api/v1/devices", ``, e.h.ListDevices)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got []map[string]interface{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	byID := map[string]map[string]interface{}{}
	for _, d := range got {
		byID[d["id"].(string)] = d
	}
	assert.Equal(t, true, byID["mac-1"]["manual_update"])
	assert.Equal(t, "unsafe_folder", byID["mac-1"]["manual_update_reason"])
	assert.Equal(t, false, byID["dev-1"]["manual_update"], "an unreported device of unknown system is updatable")
	_, hasConn := byID["mac-1"]["agent_connected"]
	assert.True(t, hasConn, "the embedding must not hide the outer fields")
}
