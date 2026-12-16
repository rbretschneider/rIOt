package handlers

import (
	"net/http"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAC041_RegistrationStoresReportedSelfUpdate(t *testing.T) {
	cases := []struct {
		name, body          string
		state, reason       string
		manualOnMacOS       bool
		manualReasonOnMacOS string
	}{
		{"old body without the field", `{"hostname":"m1","arch":"arm64"}`, "", "", true, ""},
		{"supported", `{"hostname":"m1","arch":"arm64","self_update":{"supported":true}}`, "yes", "", false, ""},
		{"no launcher", `{"hostname":"m1","arch":"arm64","self_update":{"supported":false,"reason":"no_launcher"}}`, "no", "no_launcher", true, "no_launcher"},
		{"reason outside the list", `{"hostname":"m1","arch":"arm64","self_update":{"supported":false,"reason":"../../etc"}}`, "no", "unknown", true, "unknown"},
	}
	for _, c := range cases {
		f := newRegisterFixture(t, true, false)

		rec := f.post(t, c.body, "", nil)

		require.Equal(t, http.StatusCreated, rec.Code, "%s: %s", c.name, rec.Body.String())
		d := f.dev.Devices[decodeRegResp(t, rec).DeviceID]
		require.NotNil(t, d, c.name)
		assert.Equal(t, c.state, d.SelfUpdate, c.name)
		assert.Equal(t, c.reason, d.SelfUpdateReason, c.name)
		d.OSFamily = models.OSFamilyMacOS
		d.ComputeManualUpdate()
		assert.Equal(t, c.manualOnMacOS, d.ManualUpdate, c.name)
		assert.Equal(t, c.manualReasonOnMacOS, d.ManualUpdateReason, c.name)
	}
}

func TestAC041_ReRegistrationOverwritesTheCapability(t *testing.T) {
	f := newRegisterFixture(t, true, false)
	f.seedDevice(regTestD1, "m1", models.DeviceStatusOnline, nil)
	f.seedKey(regTestPresentedK, regTestD1)
	f.dev.Devices[regTestD1].SelfUpdate = models.SelfUpdateNo
	f.dev.Devices[regTestD1].SelfUpdateReason = models.SelfUpdateReasonNoLauncher

	rec := f.post(t, regBody(regTestD1, "m1", nil), regTestPresentedK, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "", f.dev.Devices[regTestD1].SelfUpdate, "an agent that stops reporting goes back to not reported")
	assert.Equal(t, "", f.dev.Devices[regTestD1].SelfUpdateReason)

	body := `{"hostname":"m1","arch":"arm64","device_id":"` + regTestD1 + `","self_update":{"supported":true}}`
	rec = f.post(t, body, regTestPresentedK, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "yes", f.dev.Devices[regTestD1].SelfUpdate)
}
