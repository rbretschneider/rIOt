package collectors

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// smartctlAtaFixture is smartctl --json output of an ATA drive carrying
// attributes 5 (reallocated), 197 (pending) and 198 (offline uncorrectable).
const smartctlAtaFixture = `{
  "smartctl": {"exit_status": 0},
  "smart_status": {"passed": true},
  "temperature": {"current": 38},
  "power_on_time": {"hours": 1200},
  "ata_smart_attributes": {"table": [
    {"id": 5,   "name": "Reallocated_Sector_Ct",  "value": 100, "raw": {"value": 3}},
    {"id": 9,   "name": "Power_On_Hours",         "value": 99,  "raw": {"value": 1200}},
    {"id": 197, "name": "Current_Pending_Sector", "value": 100, "raw": {"value": 2}},
    {"id": 198, "name": "Offline_Uncorrectable",  "value": 100, "raw": {"value": 7}}
  ]}
}`

const smartctlAtaWithout198Fixture = `{
  "smartctl": {"exit_status": 0},
  "smart_status": {"passed": true},
  "ata_smart_attributes": {"table": [
    {"id": 5,   "name": "Reallocated_Sector_Ct",  "value": 100, "raw": {"value": 3}}
  ]}
}`

func int64Ptr(v int64) *int64 { return &v }

func TestDISKHEALTH001_AC001_AgentParsesOfflineUncorrectable(t *testing.T) {
	t.Run("reads attribute 198 beside 5 and 197", func(t *testing.T) {
		var d models.DiskDrive
		require.True(t, applySmartctlJSON(&d, []byte(smartctlAtaFixture)), "valid smartctl JSON must parse")

		require.NotNil(t, d.SmartOfflineUncorrectable, "attribute 198 must populate smart_offline_uncorrectable")
		assert.Equal(t, int64(7), *d.SmartOfflineUncorrectable, "attribute 198 raw value")
		require.NotNil(t, d.SmartReallocated)
		assert.Equal(t, int64(3), *d.SmartReallocated, "attribute 5 is still read")
		require.NotNil(t, d.SmartPendingSector)
		assert.Equal(t, int64(2), *d.SmartPendingSector, "attribute 197 is still read")
	})

	t.Run("leaves the field nil when the drive reports no attribute 198", func(t *testing.T) {
		var d models.DiskDrive
		require.True(t, applySmartctlJSON(&d, []byte(smartctlAtaWithout198Fixture)))
		assert.Nil(t, d.SmartOfflineUncorrectable, "an absent attribute must stay absent, not become 0")
	})

	t.Run("invalid JSON leaves the drive untouched", func(t *testing.T) {
		var d models.DiskDrive
		assert.False(t, applySmartctlJSON(&d, []byte("not json")), "garbage must be reported as unparsed")
		assert.False(t, d.SmartAvailable, "an unparsed run must not mark SMART available")
	})
}

func TestDISKHEALTH001_AC002_ThrottleOverlayKeepsOfflineUncorrectable(t *testing.T) {
	cached := models.DiskDrive{
		Name:                      "sda",
		SmartAvailable:            true,
		SmartHealth:               "PASSED",
		SmartReallocated:          int64Ptr(3),
		SmartPendingSector:        int64Ptr(2),
		SmartOfflineUncorrectable: int64Ptr(7),
	}
	fresh := models.DiskDrive{Name: "sda", Serial: "SER1"}

	overlaySMART(&fresh, &cached)

	require.NotNil(t, fresh.SmartOfflineUncorrectable, "the overlay must carry smart_offline_uncorrectable between smartctl runs")
	assert.Equal(t, int64(7), *fresh.SmartOfflineUncorrectable)
	assert.Equal(t, "SER1", fresh.Serial, "sysfs fields of the fresh drive are kept")
	assert.Equal(t, "PASSED", fresh.SmartHealth, "existing SMART fields are still overlaid")
	assert.Equal(t, int64(3), *fresh.SmartReallocated)
	assert.Equal(t, int64(2), *fresh.SmartPendingSector)
}
