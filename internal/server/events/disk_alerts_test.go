package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/diskhealth"
	"github.com/DesyncTheThird/rIOt/internal/server/websocket"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

const (
	diskDevice = "dev-1"
	diskHost   = "nas"
)

var diskBase = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// diskHarness is a Generator on a fake clock with a fake registry, event store
// and dispatcher.
type diskHarness struct {
	t        *testing.T
	gen      *Generator
	events   *testutil.MockEventRepo
	rules    *testutil.MockAlertRuleRepo
	dispatch *testutil.MockDispatcher
	registry *testutil.MockDiskRegistryRepo
	now      time.Time
}

func newDiskHarness(t *testing.T, rules ...models.AlertRule) *diskHarness {
	t.Helper()
	h := &diskHarness{
		t:        t,
		events:   testutil.NewMockEventRepo(),
		rules:    testutil.NewMockAlertRuleRepo(),
		dispatch: testutil.NewMockDispatcher(),
		registry: testutil.NewMockDiskRegistryRepo(),
		now:      diskBase,
	}
	h.rules.Rules = rules
	hub := websocket.NewHub()
	go hub.Run()
	h.gen = NewGenerator(h.events, hub, h.rules, h.dispatch, testutil.NewMockCommandRepo())
	h.gen.SetClock(func() time.Time { return h.now })
	h.gen.SetDiskRegistry(h.registry)
	return h
}

// restart returns a generator with empty in-memory state over the same stores,
// like a server restart.
func (h *diskHarness) restart() {
	hub := websocket.NewHub()
	go hub.Run()
	h.gen = NewGenerator(h.events, hub, h.rules, h.dispatch, testutil.NewMockCommandRepo())
	h.gen.SetClock(func() time.Time { return h.now })
	h.gen.SetDiskRegistry(h.registry)
}

func (h *diskHarness) snapshot(drives ...models.DiskDrive) {
	h.t.Helper()
	h.gen.CheckDiskSmartAlerts(context.Background(), diskDevice, diskHost, drives)
}

func (h *diskHarness) advance(d time.Duration) { h.now = h.now.Add(d) }

func (h *diskHarness) eventsOf(eventType models.EventType) []models.Event {
	var out []models.Event
	for _, e := range h.events.Events {
		if e.Type == eventType {
			out = append(out, e)
		}
	}
	return out
}

func (h *diskHarness) label(serial, label string) {
	h.t.Helper()
	row, ok := h.registry.Row(diskDevice, serial)
	require.True(h.t, ok, "serial %s must be registered before it is labelled", serial)
	require.NoError(h.t, h.registry.SetLabel(context.Background(), diskDevice, row.ID, label))
}

func diskRule(id int64, metric, operator string, threshold float64, severity string, cooldown int, notify bool) models.AlertRule {
	return models.AlertRule{
		ID: id, Enabled: true, Metric: metric, Operator: operator, Threshold: threshold,
		Severity: severity, CooldownSeconds: cooldown, Notify: notify,
	}
}

func smartRule() models.AlertRule {
	return diskRule(1, diskhealth.MetricSmartHealth, "==", 1, "critical", 3600, true)
}
func sectorsRule() models.AlertRule {
	return diskRule(2, diskhealth.MetricBadSectors, ">", 0, "warning", 3600, true)
}
func missingRule() models.AlertRule {
	return diskRule(3, diskhealth.MetricMissing, "==", 1, "critical", 86400, true)
}

func healthyDrive(serial string) models.DiskDrive {
	return models.DiskDrive{Name: "sd" + strings.ToLower(serial), Model: "WDC WUH721414ALE6L4", Serial: serial, SmartAvailable: true, SmartHealth: "PASSED"}
}

func failedDrive(serial string) models.DiskDrive {
	d := healthyDrive(serial)
	d.SmartHealth = diskhealth.SmartHealthFailed
	return d
}

func sectorsDrive(serial string, reallocated, pending int64) models.DiskDrive {
	d := healthyDrive(serial)
	d.SmartReallocated, d.SmartPendingSector = &reallocated, &pending
	return d
}

func manyDrives(prefix string, n int, build func(string) models.DiskDrive) []models.DiskDrive {
	out := make([]models.DiskDrive, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, build(fmt.Sprintf("%s%03d", prefix, i)))
	}
	return out
}

func TestDISKHEALTH001_AC004_SmartFailedNotifiesThroughItsRuleOncePerCooldown(t *testing.T) {
	h := newDiskHarness(t, smartRule())

	h.snapshot(failedDrive("S1"))
	require.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "the event is stored")
	require.Len(t, h.dispatch.Alerts, 1, "gap 1: the failure reaches the notification channel")
	alert := h.dispatch.Alerts[0]
	assert.Equal(t, int64(1), alert.Rule.ID, "dispatched through the disk_smart_health rule")
	assert.Equal(t, diskDevice, alert.DeviceID)
	assert.Equal(t, models.SeverityCrit, h.eventsOf(models.EventDiskSmartFailing)[0].Severity)

	h.advance(time.Minute)
	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "inside the cooldown no second event")
	assert.Len(t, h.dispatch.Alerts, 1, "inside the cooldown no second notification")

	h.advance(time.Hour)
	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.dispatch.Alerts, 2, "after the cooldown the failure notifies again")
}

func TestDISKHEALTH001_AC004_SmartCooldownSurvivesARestart(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	h.snapshot(failedDrive("S1"))
	require.Len(t, h.dispatch.Alerts, 1)

	h.restart()
	h.advance(time.Minute)
	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.dispatch.Alerts, 1, "AD-014: the durable cooldown holds across a restart")
	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1)
}

func TestDISKHEALTH001_AC004_RuleCooldownAndScopeAreHonoured(t *testing.T) {
	scoped := smartRule()
	scoped.CooldownSeconds = 60
	scoped.IncludeDevices = "some-other-host"
	h := newDiskHarness(t, scoped)

	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.dispatch.Alerts, 0, "a rule scoped to another host does not match this device")
	require.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "the event is stored regardless")

	scoped.IncludeDevices = ""
	h.rules.Rules = []models.AlertRule{scoped}
	h.gen.InvalidateRulesCache()
	h.advance(time.Hour)
	h.snapshot(failedDrive("S1"))
	require.Len(t, h.dispatch.Alerts, 1)
	h.advance(61 * time.Second)
	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.dispatch.Alerts, 2, "the rule's own 60 s cooldown applies")
}

func TestDISKHEALTH001_AC004_RuleWithNotifyOffStoresButDoesNotDispatch(t *testing.T) {
	rule := smartRule()
	rule.Notify = false
	h := newDiskHarness(t, rule)

	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1)
	assert.Empty(t, h.dispatch.Alerts, "notify off means no dispatch")
}

func TestDISKHEALTH001_AC005_SmartFailedWithoutRuleStoresEventOnly(t *testing.T) {
	h := newDiskHarness(t)

	h.snapshot(failedDrive("S1"))
	events := h.eventsOf(models.EventDiskSmartFailing)
	require.Len(t, events, 1, "the event is stored with no rule")
	assert.Equal(t, models.SeverityCrit, events[0].Severity, "default severity without a rule")
	assert.Empty(t, h.dispatch.Alerts, "no rule, no dispatch")

	h.advance(time.Minute)
	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "the 1 h internal cooldown still applies")
	h.advance(time.Hour)
	h.snapshot(failedDrive("S1"))
	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 2, "and expires after an hour")
}

func TestDISKHEALTH001_AC004_WithoutARegistryTheSmartRuleStillNotifies(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	h.gen.SetDiskRegistry(nil)

	h.snapshot(failedDrive("S1"))
	h.advance(time.Minute)
	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 1, "in-memory cooldown on the registry-less path")
	assert.Len(t, h.dispatch.Alerts, 1, "gap 1 stays closed without a registry")
	assert.Equal(t, 0, h.registry.ApplyCalls, "nothing is persisted without a registry")
}

func TestDISKHEALTH001_AC004_RegistryLoadFailureStillReportsAFailingDrive(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	h.registry.ListErr = errors.New("db down")

	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.dispatch.Alerts, 1, "a DB hiccup must never hide a failing drive")
	assert.Equal(t, 0, h.registry.ApplyCalls, "no write is attempted after a failed load")
}

func TestDISKHEALTH001_RegistryWriteFailureDoesNotLoseTheEvent(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	h.registry.ApplyErr = errors.New("db down")

	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.dispatch.Alerts, 1)
	assert.Equal(t, 1, h.registry.ApplyCalls)
}

func TestDISKHEALTH001_AC006_BadSectorsRiseNotifiesWithTheIncrease(t *testing.T) {
	h := newDiskHarness(t, sectorsRule())

	h.snapshot(sectorsDrive("S1", 2, 1))
	assert.Empty(t, h.eventsOf(models.EventDiskBadSectors), "the first total (3) is a silent baseline")

	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 3, 2))
	events := h.eventsOf(models.EventDiskBadSectors)
	require.Len(t, events, 1, "3 -> 5 raises one event")
	assert.Equal(t, models.SeverityWarning, events[0].Severity)
	assert.Contains(t, events[0].Message, "from 3 to 5", "the message gives the old and new totals")
	require.Len(t, h.dispatch.Alerts, 1)
	assert.Equal(t, float64(2), h.dispatch.Alerts[0].Value, "the rule is evaluated with the increase")

	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 3, 1))
	assert.Len(t, h.eventsOf(models.EventDiskBadSectors), 1, "a lower total raises nothing")
	row, _ := h.registry.Row(diskDevice, "S1")
	require.NotNil(t, row.BadSectors)
	assert.Equal(t, int64(4), *row.BadSectors, "the lower total is recorded")
}

func TestDISKHEALTH001_AC006_SectorGrowthInsideCooldownIsStillRecorded(t *testing.T) {
	h := newDiskHarness(t, sectorsRule())
	h.snapshot(sectorsDrive("S1", 1, 0))
	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 2, 0))
	require.Len(t, h.dispatch.Alerts, 1)

	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 9, 0))

	assert.Len(t, h.dispatch.Alerts, 1, "the cooled-down growth is not notified")
	row, _ := h.registry.Row(diskDevice, "S1")
	assert.Equal(t, int64(9), *row.BadSectors, "but the new total is always recorded")
}

func TestDISKHEALTH001_AC006_SectorsWithoutARuleStoreAnEventOnly(t *testing.T) {
	h := newDiskHarness(t)
	h.snapshot(sectorsDrive("S1", 1, 0))

	h.advance(time.Minute)
	h.snapshot(sectorsDrive("S1", 4, 0))

	assert.Len(t, h.eventsOf(models.EventDiskBadSectors), 1)
	assert.Empty(t, h.dispatch.Alerts)
}

func TestDISKHEALTH001_AC007_MissingDriveReportedAfterGraceWithSerialAndLabel(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.label("S1", "parity")

	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	assert.Empty(t, h.eventsOf(models.EventDiskMissing), "the first absence is silent")
	row, _ := h.registry.Row(diskDevice, "S1")
	require.NotNil(t, row.MissingSince, "missing_since is set")

	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	events := h.eventsOf(models.EventDiskMissing)
	require.Len(t, events, 1, "after the grace period the drive is reported")
	assert.Contains(t, events[0].Message, "parity", "the message names the label")
	assert.Contains(t, events[0].Message, "serial S1", "the message names the serial")
	assert.Equal(t, models.SeverityCrit, events[0].Severity)
	require.Len(t, h.dispatch.Alerts, 1)
	assert.Equal(t, int64(3), h.dispatch.Alerts[0].Rule.ID)

	h.advance(time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1, "the 24 h rule cooldown holds, durably")
	h.restart()
	h.advance(time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1, "and survives a restart")

	h.advance(24 * time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 2, "it repeats once the cooldown has run")
}

func TestDISKHEALTH001_AC007_MissingWithoutARuleStoresOneEventPerDay(t *testing.T) {
	h := newDiskHarness(t)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	require.Len(t, h.eventsOf(models.EventDiskMissing), 1)
	assert.Empty(t, h.dispatch.Alerts, "no rule, no notification")

	h.advance(23 * time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 1, "default cooldown is 24 h")
	h.advance(2 * time.Hour)
	h.snapshot(healthyDrive("S2"))
	assert.Len(t, h.eventsOf(models.EventDiskMissing), 2)
}

func TestDISKHEALTH001_AC008_EmptySnapshotMarksNothingMissing(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(healthyDrive("S1"))

	h.advance(time.Hour)
	h.snapshot()

	assert.Empty(t, h.eventsOf(models.EventDiskMissing))
	row, _ := h.registry.Row(diskDevice, "S1")
	assert.Nil(t, row.MissingSince, "an empty list is a collection failure, not a removal")
}

func TestDISKHEALTH001_AC009_ReturnAfterAMissingEventIsInfoAndNeverNotified(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)
	h.snapshot(healthyDrive("S2"))
	require.Len(t, h.dispatch.Alerts, 1)

	h.advance(time.Minute)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))

	returned := h.eventsOf(models.EventDiskReturned)
	require.Len(t, returned, 1, "a returned event follows the missing event")
	assert.Equal(t, models.SeverityInfo, returned[0].Severity)
	assert.Len(t, h.dispatch.Alerts, 1, "returned is never notified")
	row, _ := h.registry.Row(diskDevice, "S1")
	assert.Nil(t, row.MissingSince, "missing_since is cleared")
}

func TestDISKHEALTH001_AC009_ReturnBeforeAnyMissingEventIsSilent(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))

	h.advance(time.Minute)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))

	assert.Empty(t, h.eventsOf(models.EventDiskReturned), "no missing event, no returned event")
	row, _ := h.registry.Row(diskDevice, "S1")
	assert.Nil(t, row.MissingSince)
}

func TestDISKHEALTH001_AC010_TemperatureMessageNamesTheDrive(t *testing.T) {
	temp := diskRule(4, "disk_smart_temp", ">", 50, "warning", 60, true)
	h := newDiskHarness(t, temp)
	hot := healthyDrive("S1")
	hot.Name, hot.Model = "sdc", "WDC"
	seven := 61
	hot.SmartTemp = &seven
	h.snapshot(hot)
	h.label("S1", "d3")

	h.advance(time.Hour)
	h.snapshot(hot)

	var messages []string
	for _, e := range h.eventsOf(models.EventDiskSmartTemp) {
		messages = append(messages, e.Message)
	}
	require.Len(t, messages, 2)
	assert.Equal(t, "Disk serial S1 (WDC, sdc) temperature at 61°C", messages[0], "unlabelled")
	assert.Equal(t, "Disk d3 (serial S1, WDC, sdc) temperature at 61°C", messages[1], "labelled")
}

func TestDISKHEALTH001_AC010_TemperatureOfASerialLessDriveKeepsNameAndModel(t *testing.T) {
	temp := diskRule(4, "disk_smart_temp", ">", 50, "warning", 60, true)
	h := newDiskHarness(t, temp)
	hot := models.DiskDrive{Name: "mmcblk0", Model: "SD", SmartAvailable: true}
	value := 70
	hot.SmartTemp = &value

	h.snapshot(hot)

	events := h.eventsOf(models.EventDiskSmartTemp)
	require.Len(t, events, 1)
	assert.Equal(t, "Disk mmcblk0 (SD) temperature at 70°C", events[0].Message)
}

func TestDISKHEALTH001_AC016_OnlyTheFirst64DrivesAreRegistered(t *testing.T) {
	h := newDiskHarness(t)

	h.snapshot(manyDrives("S", diskhealth.MaxDrivesPerSnapshot+20, healthyDrive)...)

	rows, err := h.registry.ListByDevice(context.Background(), diskDevice)
	require.NoError(t, err)
	assert.Len(t, rows, diskhealth.MaxDrivesPerSnapshot, "drives beyond 64 are ignored")
}

func TestDISKHEALTH001_RegistryCapEvictsNothingAndRegistersNoMore(t *testing.T) {
	h := newDiskHarness(t)
	for i := 0; i < diskhealth.MaxRegistryEntriesPerDevice/diskhealth.MaxDrivesPerSnapshot; i++ {
		batch := manyDrives(fmt.Sprintf("B%d-", i), diskhealth.MaxDrivesPerSnapshot, healthyDrive)
		h.snapshot(batch...)
	}
	rows, _ := h.registry.ListByDevice(context.Background(), diskDevice)
	require.Len(t, rows, diskhealth.MaxRegistryEntriesPerDevice, "the registry is full")

	h.snapshot(healthyDrive("ONE-MORE"))

	_, registered := h.registry.Row(diskDevice, "ONE-MORE")
	assert.False(t, registered, "AD-012: at the cap new serials are not registered")
	rows, _ = h.registry.ListByDevice(context.Background(), diskDevice)
	assert.Len(t, rows, diskhealth.MaxRegistryEntriesPerDevice, "and nothing is evicted")
}

func TestDISKHEALTH001_NotificationCapCombinesMissingDrives(t *testing.T) {
	h := newDiskHarness(t, missingRule())
	h.snapshot(append(manyDrives("M", 10, healthyDrive), healthyDrive("PRESENT"))...)
	h.advance(time.Minute)
	h.snapshot(healthyDrive("PRESENT"))
	h.advance(diskhealth.MissingGrace)

	h.snapshot(healthyDrive("PRESENT"))

	assert.Len(t, h.dispatch.Alerts, diskhealth.MaxDriveNotificationsPerSnapshot, "no more than 5 notifications per evaluation")
	missing := h.eventsOf(models.EventDiskMissing)
	require.Len(t, missing, diskhealth.MaxDriveNotificationsPerSnapshot, "4 individual events + 1 combined")
	combined := missing[len(missing)-1]
	assert.Contains(t, combined.Message, "6 drives missing on nas:", "the remainder is folded into one message")
	for i := 6; i < 10; i++ {
		assert.Contains(t, combined.Message, fmt.Sprintf("M%03d", i), "every folded drive is named")
	}
	for i := 0; i < 10; i++ {
		row, _ := h.registry.Row(diskDevice, fmt.Sprintf("M%03d", i))
		assert.True(t, row.MissingAlerted, "M%03d is recorded as reported", i)
	}

	h.advance(time.Minute)
	h.snapshot(healthyDrive("PRESENT"))
	assert.Len(t, h.dispatch.Alerts, diskhealth.MaxDriveNotificationsPerSnapshot, "the combined drives are cooled down too")
}

func TestDISKHEALTH001_NotificationCapStoresOverflowSmartEventsWithoutNotifying(t *testing.T) {
	h := newDiskHarness(t, smartRule())

	h.snapshot(manyDrives("F", 8, failedDrive)...)

	assert.Len(t, h.eventsOf(models.EventDiskSmartFailing), 8, "every failing drive has an event")
	assert.Len(t, h.dispatch.Alerts, diskhealth.MaxDriveNotificationsPerSnapshot, "only five are notified")
}

func TestDISKHEALTH001_NotificationCapReservesASlotForMissingDrives(t *testing.T) {
	h := newDiskHarness(t, smartRule(), missingRule())
	h.snapshot(append(manyDrives("F", 8, healthyDrive), healthyDrive("GONE"))...)
	h.advance(time.Minute)
	h.snapshot(manyDrives("F", 8, healthyDrive)...)
	h.advance(diskhealth.MissingGrace)

	h.snapshot(manyDrives("F", 8, failedDrive)...)

	assert.Len(t, h.dispatch.Alerts, diskhealth.MaxDriveNotificationsPerSnapshot)
	var missingNotified int
	for _, a := range h.dispatch.Alerts {
		if a.Event.Type == models.EventDiskMissing {
			missingNotified++
		}
	}
	assert.Equal(t, 1, missingNotified, "a missing drive is never starved by SMART notifications")
}

func TestDISKHEALTH001_AgentSuppliedTextIsSanitisedInMessages(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	d := failedDrive("S1")
	d.Model = "Evil\nINJECT‮"

	h.snapshot(d)

	events := h.eventsOf(models.EventDiskSmartFailing)
	require.Len(t, events, 1)
	assert.Equal(t, "Disk serial S1 (EvilINJECT, sds1) SMART health FAILED", events[0].Message, "control and bidi characters never reach a message")
}

func TestDISKHEALTH001_PruneKeepsCooldownsForSevenDays(t *testing.T) {
	h := newDiskHarness(t)
	h.gen.mu.Lock()
	h.gen.lastSent["recent"] = h.now.Add(-6 * 24 * time.Hour)
	h.gen.lastSent["stale"] = h.now.Add(-8 * 24 * time.Hour)
	h.gen.mu.Unlock()

	h.gen.pruneStaleEntries()

	h.gen.mu.Lock()
	defer h.gen.mu.Unlock()
	assert.Contains(t, h.gen.lastSent, "recent", "a 24 h cooldown must survive the prune (it used to be cut to about an hour)")
	assert.NotContains(t, h.gen.lastSent, "stale", "entries older than the retention are still pruned")
}

func TestDISKHEALTH001_SetDiskRegistryIgnoresATypedNilPointer(t *testing.T) {
	h := newDiskHarness(t, smartRule())
	var typedNil *testutil.MockDiskRegistryRepo

	h.gen.SetDiskRegistry(typedNil)
	h.snapshot(failedDrive("S1"))

	assert.Len(t, h.dispatch.Alerts, 1, "a typed nil must leave the generator on the registry-less path, not panic")
}

func TestDISKHEALTH001_AC010_MissingMessageShowsTimeInTheDisplayZone(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("tz database not available: %v", err)
	}
	h := newDiskHarness(t, missingRule())
	h.gen.SetDisplayZone(zone)
	h.snapshot(healthyDrive("S1"), healthyDrive("S2"))
	h.advance(time.Minute)
	h.snapshot(healthyDrive("S2"))
	h.advance(diskhealth.MissingGrace)

	h.snapshot(healthyDrive("S2"))

	events := h.eventsOf(models.EventDiskMissing)
	require.Len(t, events, 1)
	assert.Contains(t, events[0].Message, "since 2026-12-24 7:01 AM EST", "TIME-12H-001: 12-hour, zone-labelled, in the server display zone")
}
