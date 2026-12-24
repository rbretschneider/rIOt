package diskhealth

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

var t0 = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func i64(v int64) *int64 { return &v }

// drive builds a healthy, SMART-readable drive with the given serial.
func drive(serial string) models.DiskDrive {
	return models.DiskDrive{Name: "sd" + serial, Model: "WDC WUH721414ALE6L4", Serial: serial, SmartAvailable: true, SmartHealth: "PASSED"}
}

func withSectors(d models.DiskDrive, reallocated, pending, offline int64) models.DiskDrive {
	d.SmartReallocated, d.SmartPendingSector, d.SmartOfflineUncorrectable = i64(reallocated), i64(pending), i64(offline)
	return d
}

func entry(serial string) models.DiskDriveRegistryEntry {
	return models.DiskDriveRegistryEntry{ID: 1, Serial: serial, Model: "WDC", LastName: "sda", FirstSeenAt: t0.Add(-time.Hour), LastSeenAt: t0.Add(-time.Minute)}
}

func evaluate(drives []models.DiskDrive, entries []models.DiskDriveRegistryEntry, now time.Time) Plan {
	return Evaluate(EvaluateInput{Drives: drives, Entries: entries, Now: now})
}

func kinds(p Plan) []FindingKind {
	out := make([]FindingKind, 0, len(p.Findings))
	for _, f := range p.Findings {
		out = append(out, f.Kind)
	}
	return out
}

func writeOf(t *testing.T, p Plan, serial string) models.DiskDriveRegistryEntry {
	t.Helper()
	for _, w := range p.Writes {
		if w.Serial == serial {
			return w
		}
	}
	require.Failf(t, "no write", "plan has no write for serial %q", serial)
	return models.DiskDriveRegistryEntry{}
}

func TestDISKHEALTH001_AC003_FirstSnapshotRegistersEligibleDrives(t *testing.T) {
	removable := drive("USB1")
	removable.Removable = true
	noSerial := drive("")
	noSerial.Name = "mmcblk0"
	blankSerial := drive("   ")

	plan := evaluate([]models.DiskDrive{drive("S1"), drive("S2"), removable, noSerial, blankSerial}, nil, t0)

	require.Len(t, plan.Writes, 2, "only the two non-removable drives with serials are registered")
	assert.Equal(t, "S1", plan.Writes[0].Serial)
	assert.Equal(t, "S2", plan.Writes[1].Serial)
	assert.Equal(t, t0, plan.Writes[0].FirstSeenAt, "first_seen_at is the evaluation time")
	assert.Equal(t, "WDC WUH721414ALE6L4", plan.Writes[0].Model)
	assert.Equal(t, "sdS1", plan.Writes[0].LastName)
	assert.Empty(t, plan.Findings, "registration is silent")
}

func TestDISKHEALTH001_AC003_ExistingEntryIsRefreshedNotReRegistered(t *testing.T) {
	e := entry("S1")
	d := drive("S1")
	d.Name, d.Model = "sdq", "NEWMODEL"

	plan := evaluate([]models.DiskDrive{d}, []models.DiskDriveRegistryEntry{e}, t0)

	w := writeOf(t, plan, "S1")
	assert.Equal(t, "sdq", w.LastName, "the kernel name follows the drive")
	assert.Equal(t, "NEWMODEL", w.Model)
	assert.Equal(t, e.FirstSeenAt, w.FirstSeenAt, "first_seen_at never moves")
	assert.Equal(t, t0, w.LastSeenAt)
}

func TestDISKHEALTH001_AC006_BadSectorBaselineGrowthAndDecline(t *testing.T) {
	baseline := evaluate([]models.DiskDrive{withSectors(drive("S1"), 2, 1, 0)}, nil, t0)
	assert.Empty(t, baseline.Findings, "the first total (3) is a silent baseline")
	w := writeOf(t, baseline, "S1")
	require.NotNil(t, w.BadSectors)
	assert.Equal(t, int64(3), *w.BadSectors, "baseline recorded")

	grown := evaluate([]models.DiskDrive{withSectors(drive("S1"), 3, 2, 0)}, []models.DiskDriveRegistryEntry{w}, t0.Add(time.Minute))
	require.Equal(t, []FindingKind{FindingBadSectorsRose}, kinds(grown), "5 > 3 is a finding")
	assert.Equal(t, int64(3), grown.Findings[0].OldTotal)
	assert.Equal(t, int64(5), grown.Findings[0].NewTotal)
	assert.Equal(t, int64(2), grown.Findings[0].Increase(), "the alert value is the increase")
	grownEntry := writeOf(t, grown, "S1")
	assert.Equal(t, int64(5), *grownEntry.BadSectors, "the new total is always recorded")

	declined := evaluate([]models.DiskDrive{withSectors(drive("S1"), 3, 1, 0)}, []models.DiskDriveRegistryEntry{grownEntry}, t0.Add(2*time.Minute))
	assert.Empty(t, declined.Findings, "a lower total (pending cleared) raises nothing")
	assert.Equal(t, int64(4), *writeOf(t, declined, "S1").BadSectors, "the lower total is recorded")
}

func TestDISKHEALTH001_AC006_OfflineUncorrectableCountsTowardTotal(t *testing.T) {
	e := entry("S1")
	e.BadSectors = i64(3)

	plan := evaluate([]models.DiskDrive{withSectors(drive("S1"), 3, 0, 4)}, []models.DiskDriveRegistryEntry{e}, t0)

	require.Equal(t, []FindingKind{FindingBadSectorsRose}, kinds(plan))
	assert.Equal(t, int64(7), plan.Findings[0].NewTotal, "attribute 198 is part of the total")
}

func TestDISKHEALTH001_AC006_NoSmartReadingLeavesTheBaselineAlone(t *testing.T) {
	e := entry("S1")
	e.BadSectors = i64(9)
	d := drive("S1")
	d.SmartAvailable = false

	plan := evaluate([]models.DiskDrive{d}, []models.DiskDriveRegistryEntry{e}, t0)

	assert.Empty(t, plan.Findings)
	assert.Equal(t, int64(9), *writeOf(t, plan, "S1").BadSectors, "a drive without SMART data must not reset the total")

	registered := evaluate([]models.DiskDrive{d}, nil, t0)
	assert.Nil(t, writeOf(t, registered, "S1").BadSectors, "baseline stays NULL until the first SMART reading")
}

func TestDISKHEALTH001_AC006_CountersAreClampedBeforeSumming(t *testing.T) {
	cases := []struct {
		name string
		d    models.DiskDrive
		want int64
	}{
		{"missing counters are zero", drive("S"), 0},
		{"negative is treated as absent", withSectors(drive("S"), -5, 2, 0), 2},
		{"each counter clamps to the maximum", withSectors(drive("S"), MaxSectorCounter+1, 0, 0), MaxSectorCounter},
		{"huge values cannot overflow the sum", withSectors(drive("S"), 1<<62, 1<<62, 1<<62), 3 * MaxSectorCounter},
		{"plain sum", withSectors(drive("S"), 1, 2, 3), 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, BadSectorTotal(tc.d))
		})
	}
}

func TestDISKHEALTH001_SmartFailedIsAFindingEachSnapshot(t *testing.T) {
	failed := drive("S1")
	failed.SmartHealth = "FAILED"
	unavailable := drive("S2")
	unavailable.SmartHealth, unavailable.SmartAvailable = "FAILED", false

	plan := evaluate([]models.DiskDrive{failed, unavailable}, nil, t0)

	require.Equal(t, []FindingKind{FindingSmartFailed}, kinds(plan), "cooldown is the caller's job; a drive without SMART data cannot fail")
	assert.Equal(t, "S1", plan.Findings[0].Drive.Serial)
}

func TestDISKHEALTH001_AC007_AbsentDriveIsMarkedThenReportedAfterGrace(t *testing.T) {
	present := drive("S2")
	entries := []models.DiskDriveRegistryEntry{entry("S1"), entry("S2")}

	first := evaluate([]models.DiskDrive{present}, entries, t0)
	assert.Empty(t, first.Findings, "the first absence only starts the clock")
	gone := writeOf(t, first, "S1")
	require.NotNil(t, gone.MissingSince, "missing_since is set on the first absence")
	assert.Equal(t, t0, *gone.MissingSince)

	beforeGrace := evaluate([]models.DiskDrive{present}, []models.DiskDriveRegistryEntry{gone, entry("S2")}, t0.Add(MissingGrace-time.Second))
	assert.Empty(t, beforeGrace.Findings, "inside the grace period nothing is reported")

	atGrace := evaluate([]models.DiskDrive{present}, []models.DiskDriveRegistryEntry{gone, entry("S2")}, t0.Add(MissingGrace))
	require.Equal(t, []FindingKind{FindingMissing}, kinds(atGrace), "exactly at the grace boundary the drive is reported")
	assert.Equal(t, "S1", atGrace.Findings[0].Drive.Serial)
}

func TestDISKHEALTH001_AC007_MissingFindingKeepsLabelAndLastKnownIdentity(t *testing.T) {
	gone := entry("S1")
	gone.Label, gone.Model, gone.LastName = "parity", "WDC X", "sdc"
	since := t0.Add(-time.Hour)
	gone.MissingSince = &since

	plan := evaluate([]models.DiskDrive{drive("S2")}, []models.DiskDriveRegistryEntry{gone}, t0)

	require.Equal(t, []FindingKind{FindingMissing}, kinds(plan))
	assert.Equal(t, "parity (serial S1, WDC X, sdc)", DriveLabel(plan.Findings[0].Drive), "a missing drive is named by its last known identity")
}

func TestDISKHEALTH001_AC008_EmptyOrIneligibleSnapshotMarksNothingMissing(t *testing.T) {
	removable := drive("USB")
	removable.Removable = true
	cases := map[string][]models.DiskDrive{
		"empty list":                     {},
		"nil list":                       nil,
		"only removable and no serial":   {removable, drive("")},
		"serial only whitespace/control": {drive(" \x00\t ")},
	}
	for name, drives := range cases {
		t.Run(name, func(t *testing.T) {
			known := entry("S1")
			since := t0.Add(-time.Hour)
			alreadyMissing := entry("S2")
			alreadyMissing.MissingSince = &since

			plan := evaluate(drives, []models.DiskDriveRegistryEntry{known, alreadyMissing}, t0)

			assert.Empty(t, plan.Findings, "no drive may be reported missing")
			assert.Empty(t, plan.Writes, "no drive may be marked missing")
		})
	}
}

func TestDISKHEALTH001_AC009_ReturnIsReportedOnlyAfterAMissingEvent(t *testing.T) {
	since := t0.Add(-time.Hour)
	alerted := entry("S1")
	alerted.MissingSince, alerted.MissingAlerted = &since, true
	quiet := entry("S2")
	quiet.MissingSince = &since

	plan := evaluate([]models.DiskDrive{drive("S1"), drive("S2")}, []models.DiskDriveRegistryEntry{alerted, quiet}, t0)

	require.Equal(t, []FindingKind{FindingReturned}, kinds(plan), "only the drive whose absence raised an event returns noisily")
	assert.Equal(t, "S1", plan.Findings[0].Drive.Serial)
	for _, serial := range []string{"S1", "S2"} {
		w := writeOf(t, plan, serial)
		assert.Nil(t, w.MissingSince, "%s: missing_since is cleared", serial)
		assert.False(t, w.MissingAlerted, "%s: missing_alerted is reset", serial)
	}
}

func TestDISKHEALTH001_AC009_RecordEmittedMarksMissingAlertedAndCooldown(t *testing.T) {
	since := t0.Add(-time.Hour)
	gone := entry("S1")
	gone.MissingSince = &since
	plan := evaluate([]models.DiskDrive{drive("S2")}, []models.DiskDriveRegistryEntry{gone}, t0)
	require.Equal(t, []FindingKind{FindingMissing}, kinds(plan))
	require.Len(t, plan.Writes, 1, "an already-missing drive needs no write until an event is raised")
	assert.Equal(t, "S2", plan.Writes[0].Serial, "only the drive that is present is written")

	plan.RecordEmitted(plan.Findings[0], t0)

	w := writeOf(t, plan, "S1")
	assert.True(t, w.MissingAlerted, "an event was raised for this absence")
	require.NotNil(t, w.MissingNotifiedAt)
	assert.Equal(t, t0, *w.MissingNotifiedAt, "the durable cooldown marker")
	require.NotNil(t, w.MissingSince, "the absence continues")
}

func TestDISKHEALTH001_AC009_RecordEmittedMarksSmartCooldown(t *testing.T) {
	failed := drive("S1")
	failed.SmartHealth = "FAILED"
	plan := evaluate([]models.DiskDrive{failed}, nil, t0)

	plan.RecordEmitted(plan.Findings[0], t0)

	require.Len(t, plan.Writes, 1, "the existing write is updated, not duplicated")
	require.NotNil(t, plan.Writes[0].SmartNotifiedAt)
	assert.Equal(t, t0, *plan.Writes[0].SmartNotifiedAt)
}

func TestDISKHEALTH001_AC010_DriveLabelFormat(t *testing.T) {
	cases := []struct {
		name string
		e    models.DiskDriveRegistryEntry
		want string
	}{
		{"labelled", models.DiskDriveRegistryEntry{Label: "d3", Serial: "ABC123", Model: "WDC WUH721414ALE6L4", LastName: "sdc"}, "d3 (serial ABC123, WDC WUH721414ALE6L4, sdc)"},
		{"unlabelled", models.DiskDriveRegistryEntry{Serial: "ABC123", Model: "WDC WUH721414ALE6L4", LastName: "sdc"}, "serial ABC123 (WDC WUH721414ALE6L4, sdc)"},
		{"unlabelled without model", models.DiskDriveRegistryEntry{Serial: "ABC123", LastName: "sdc"}, "serial ABC123 (sdc)"},
		{"unlabelled with only a serial", models.DiskDriveRegistryEntry{Serial: "ABC123"}, "serial ABC123"},
		{"labelled with only a serial", models.DiskDriveRegistryEntry{Label: "d3", Serial: "ABC123"}, "d3 (serial ABC123)"},
		{"no serial falls back to name and model", models.DiskDriveRegistryEntry{LastName: "sdc", Model: "WDC"}, "sdc (WDC)"},
		{"no serial and no model", models.DiskDriveRegistryEntry{LastName: "sdc"}, "sdc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, DriveLabel(tc.e))
		})
	}
}

func TestDISKHEALTH001_AC010_DescribeDriveUsesRegistryLabelOrFallback(t *testing.T) {
	labelled := entry("S1")
	labelled.Label = "parity"
	d1 := drive("S1")
	d1.Name, d1.Model = "sdc", "WDC"
	noSerial := models.DiskDrive{Name: "mmcblk0", Model: "SD"}
	plan := evaluate([]models.DiskDrive{d1, noSerial}, []models.DiskDriveRegistryEntry{labelled}, t0)

	assert.Equal(t, "parity (serial S1, WDC, sdc)", plan.DescribeDrive(d1), "registered drive carries its operator label")
	assert.Equal(t, "mmcblk0 (SD)", plan.DescribeDrive(noSerial), "a serial-less drive keeps the name (model) fallback")
	assert.Equal(t, "serial S9 (WDC, sdz)", DescribeUnregistered(models.DiskDrive{Serial: "S9", Model: "WDC", Name: "sdz"}, ""),
		"an unregistered drive with a serial still names its serial")
}

func TestDISKHEALTH001_AC016_OnlyTheFirst64DrivesAreProcessed(t *testing.T) {
	drives := make([]models.DiskDrive, 0, MaxDrivesPerSnapshot+10)
	for i := 0; i < MaxDrivesPerSnapshot+10; i++ {
		drives = append(drives, drive(fmt.Sprintf("S%03d", i)))
	}

	plan := evaluate(drives, nil, t0)

	require.Len(t, plan.Writes, MaxDrivesPerSnapshot, "drives beyond 64 are ignored")
	assert.Equal(t, "S000", plan.Writes[0].Serial)
	assert.Equal(t, fmt.Sprintf("S%03d", MaxDrivesPerSnapshot-1), plan.Writes[MaxDrivesPerSnapshot-1].Serial)
}

func TestDISKHEALTH001_AC016_TruncatedSnapshotMarksNothingMissing(t *testing.T) {
	drives := make([]models.DiskDrive, 0, MaxDrivesPerSnapshot+1)
	for i := 0; i < MaxDrivesPerSnapshot+1; i++ {
		drives = append(drives, drive(fmt.Sprintf("S%03d", i)))
	}
	beyond := entry("S-registered-but-beyond-the-cut")

	plan := evaluate(drives, []models.DiskDriveRegistryEntry{beyond}, t0)

	assert.Empty(t, plan.Findings)
	for _, w := range plan.Writes {
		assert.NotEqual(t, beyond.Serial, w.Serial, "a drive that may simply be past the cut is not marked missing")
	}
}

func TestDISKHEALTH001_RegistryCapRegistersNoNewSerialAndEvictsNothing(t *testing.T) {
	entries := make([]models.DiskDriveRegistryEntry, 0, MaxRegistryEntriesPerDevice)
	for i := 0; i < MaxRegistryEntriesPerDevice; i++ {
		entries = append(entries, entry(fmt.Sprintf("OLD%03d", i)))
	}

	plan := evaluate([]models.DiskDrive{drive("OLD000"), drive("NEW")}, entries, t0)

	assert.True(t, plan.CapReached, "the cap must be reported")
	for _, w := range plan.Writes {
		assert.NotEqual(t, "NEW", w.Serial, "a new serial is not registered at the cap")
	}
	assert.NotNil(t, writeOf(t, plan, "OLD000"), "an existing drive keeps being maintained at the cap")
}

func TestDISKHEALTH001_BelowTheCapIsNotFlagged(t *testing.T) {
	plan := evaluate([]models.DiskDrive{drive("S1")}, nil, t0)
	assert.False(t, plan.CapReached)
}

func TestDISKHEALTH001_DuplicateSerialsInOneSnapshotKeepTheFirst(t *testing.T) {
	first, second := drive("DUP"), drive("DUP")
	first.Name, second.Name = "sda", "sdb"
	padded := drive("DUP ​")

	plan := evaluate([]models.DiskDrive{first, second, padded}, nil, t0)

	require.Len(t, plan.Writes, 1, "a batched upsert must never see the same key twice")
	assert.Equal(t, "sda", plan.Writes[0].LastName, "the first drive wins")
}

func TestDISKHEALTH001_AgentStringsAreSanitisedAndCapped(t *testing.T) {
	d := drive("S‮1\x00 ")
	d.Model = "Mod\x1b[31mel\né"
	d.Name = "sd a"

	plan := evaluate([]models.DiskDrive{d}, nil, t0)

	w := writeOf(t, plan, "S1")
	assert.Equal(t, "Mod[31mel"+"é", w.Model, "control characters are dropped")
	assert.Equal(t, "sda", w.LastName, "line separators are dropped")
}
