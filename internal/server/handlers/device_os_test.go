package handlers

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTelemetry_DEVICE_OS_001_StoresOSAndKeepsLastKnown(t *testing.T) {
	h, _, devRepo := newHeartbeatTestHandlers(t)
	devRepo.Devices["dev-1"] = &models.Device{ID: "dev-1", Hostname: "node-1"}
	osOf := func() (string, string) {
		d, err := devRepo.GetByID(t.Context(), "dev-1")
		require.NoError(t, err)
		return d.OSFamily, d.OSName
	}

	ts := time.Now().UTC().Format(time.RFC3339Nano)
	rec := postTelemetry(t, h, "dev-1", fmt.Sprintf(`{"timestamp":%q,"data":{"os":{"id":"darwin","name":"darwin 15.6.1"}}}`, ts))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Eventually(t, func() bool { f, _ := osOf(); return f != "" }, 5*time.Second, 10*time.Millisecond)

	// A report without an OS, or with one rIOt does not recognise, keeps the value.
	for _, data := range []models.FullTelemetryData{{}, {OS: &models.OSInfo{ID: "freebsd", Name: "freebsd 14"}}} {
		h.processTelemetryPostWork("dev-1", models.TelemetrySnapshot{Data: data}, nil, nil, false, false)
	}
	// So does a stale report.
	stale := models.FullTelemetryData{OS: &models.OSInfo{ID: "debian", Name: "debian 13"}}
	h.processTelemetryPostWork("dev-1", models.TelemetrySnapshot{Data: stale}, nil, nil, true, false)

	family, name := osOf()
	assert.Equal(t, models.OSFamilyMacOS, family)
	assert.Equal(t, "darwin 15.6.1", name)
}
