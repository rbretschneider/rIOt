package events

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/diskhealth"
)

// Added by QA Engineer (DISK-HEALTH-001).

// Covers AC-003: a serial made only of control characters is ineligible, so the
// drive is not registered and cannot make its neighbours look missing.
func TestDISKHEALTH001_QA_ControlOnlySerialIsNotRegistered(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	junk := healthyDrive("x")
	junk.Serial = "\x00\x01‮\n\t "

	h.snapshot(junk)
	_, ok := h.registry.Row(diskDevice, "")
	assert.False(t, ok, "nothing registered from a control-only serial")

	h.snapshot(junk, healthyDrive("S1"))
	h.advance(time.Minute)
	h.snapshot(junk)
	h.advance(time.Hour)
	h.snapshot(junk)
	assert.Empty(t, h.eventsOf(models.EventDiskMissing), "an ineligible-only snapshot marks nothing missing")
	row, ok := h.registry.Row(diskDevice, "S1")
	require.True(t, ok)
	assert.Nil(t, row.MissingSince)
}

// Covers AC-003 / AD-015: duplicate serials in one snapshot give one SMART event
// and one notification (the first drive wins).
func TestDISKHEALTH001_QA_DuplicateSerialsInOneSnapshot(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	a, b := failedDrive("DUP"), failedDrive("DUP")
	b.Name = "sdz"

	h.snapshot(a, b)

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1)
	assert.Len(t, h.dispatch.Alerts, 1)
}

// Covers AC-007 / AC-009 / C-3: a drive that returns after a missing alert and
// vanishes again inside the cooldown does not notify twice.
func TestDISKHEALTH001_QA_MissingReturnsThenVanishesInsideCooldown(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	require.Len(t, h.dispatch.Alerts, 1)

	h.advance(time.Minute)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	require.Len(t, h.eventsOf(models.EventDiskReturned), 1)

	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	h.advance(time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.dispatch.Alerts, 1, "a flapping drive cannot notify more often than the rule cooldown")
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1)
}

// Covers AC-006 / FR-011: the first snapshot after deploy on a host that already
// has bad sectors is a silent baseline, even with a matching rule.
func TestDISKHEALTH001_QA_FirstSnapshotWithExistingSectorsIsSilent(t *testing.T) {
	h := newDiskHarness(t, sectorsRule())
	h.snapshot(sectorsDrive("S1", 120, 8))
	assert.Empty(t, h.eventsOf(models.EventDiskBadSectors))
	assert.Empty(t, h.dispatch.Alerts)
	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 120, 8))
	assert.Empty(t, h.dispatch.Alerts, "unchanged total stays silent")
	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 120, 9))
	assert.Len(t, h.dispatch.Alerts, 1)
}

// Covers FR-015 / FR-022: a disabled disk_missing rule stores the event and
// dispatches nothing.
func TestDISKHEALTH001_QA_DisabledMissingRuleStoresEventOnly(t *testing.T) {
	rule := missingRule()
	rule.Enabled = false
	h := newDiskHarness(t, rule)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1)
	assert.Empty(t, h.dispatch.Alerts)
}

// Covers FR-022: a device excluded from the rule scope stores the event, no dispatch.
func TestDISKHEALTH001_QA_ExcludedDeviceMissingStoresEventOnly(t *testing.T) {
	rule := missingRule()
	rule.ExcludeDevices = diskHost
	h := newDiskHarness(t, rule)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1)
	assert.Empty(t, h.dispatch.Alerts)
}

// Covers FR-008 / FR-005. KNOWN DEFECT QA-1: before this story a SMART FAILED
// drive always produced an event, including drives without a serial. Now such a
// drive is never evaluated, so the failure is silently dropped. The body fails
// red when the skip is removed.
func TestDISKHEALTH001_QA_SerialLessFailedDriveStillStoresAnEvent(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	d := failedDrive("x")
	d.Serial = ""
	h.snapshot(d)
	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1)
}

func TestDISKHEALTH001_QA1_SerialLessFailedDriveNotifiesOncePerCooldown(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	d := failedDrive("x")
	d.Serial = ""

	h.snapshot(d)
	h.advance(time.Minute)
	h.snapshot(d)

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "in-memory cooldown keyed by drive name")
	assert.Len(t, h.dispatch.Alerts, 1, "notified through the disk_smart_health rule")
	assert.Equal(t, 0, len(h.registry.Rows), "an unregistered drive is never written to the registry")
}

func TestDISKHEALTH001_QA1_RemovableFailedDriveStillStoresAnEvent(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	d := failedDrive("USB1")
	d.Removable = true

	h.snapshot(d)

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1)
	assert.Len(t, h.dispatch.Alerts, 1)
	assert.Empty(t, h.registry.Rows, "removable drives are not registered")
}

func TestDISKHEALTH001_QA1_FailedDriveAtTheRegistryCapStillStoresAnEvent(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	for i := 0; i < diskhealth.MaxRegistryEntriesPerDevice/diskhealth.MaxDrivesPerSnapshot; i++ {
		h.snapshot(manyDrives(fmt.Sprintf("B%d-", i), diskhealth.MaxDrivesPerSnapshot, healthyDrive)...)
	}

	h.snapshot(failedDrive("OVERFLOW"))

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "N-1: a failing drive is reported even when it cannot be registered")
	_, registered := h.registry.Row(diskDevice, "OVERFLOW")
	assert.False(t, registered)
}
