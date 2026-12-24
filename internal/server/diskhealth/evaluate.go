package diskhealth

import (
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// EvaluateInput is everything Evaluate decides from. Now is an input: the
// package never reads a clock.
type EvaluateInput struct {
	Drives  []models.DiskDrive
	Entries []models.DiskDriveRegistryEntry
	Now     time.Time
}

// Evaluate applies the drive-health rules of DISK-HEALTH-001 to one telemetry
// snapshot and returns the registry writes and findings. It has no side
// effects; the caller persists the writes and emits the findings.
func Evaluate(in EvaluateInput) Plan {
	ev := newEvaluation(in)

	drives := in.Drives
	truncated := len(drives) > MaxDrivesPerSnapshot
	if truncated {
		drives = drives[:MaxDrivesPerSnapshot]
	}
	for _, d := range drives {
		ev.observe(d)
	}
	// A truncated list cannot prove a drive is absent (AD-018); an empty
	// eligible list is a collection failure, not a mass removal (AD-007).
	if !truncated && ev.eligible > 0 {
		ev.markAbsentDrives()
	}
	return ev.finish()
}

// evaluation is the working state of one Evaluate call.
type evaluation struct {
	now      time.Time
	entries  map[string]*models.DiskDriveRegistryEntry // by serial
	order    []string                                  // serials in registry order
	seen     map[string]bool
	eligible int // drives with a usable serial that are not removable
	plan     Plan
}

func newEvaluation(in EvaluateInput) *evaluation {
	ev := &evaluation{
		now:     in.Now,
		entries: make(map[string]*models.DiskDriveRegistryEntry, len(in.Entries)),
		seen:    make(map[string]bool),
	}
	ev.plan.labels = make(map[string]string, len(in.Entries))
	for i := range in.Entries {
		entry := in.Entries[i]
		ev.entries[entry.Serial] = &entry
		ev.order = append(ev.order, entry.Serial)
		ev.plan.labels[entry.Serial] = entry.Label
	}
	return ev
}

func (ev *evaluation) finish() Plan {
	return ev.plan
}

// observe applies one snapshot drive: registration, return, health, sectors.
func (ev *evaluation) observe(d models.DiskDrive) {
	serial := Sanitize(d.Serial, MaxSerialLen)
	if serial == "" || d.Removable {
		ev.checkUnregisteredHealth(d, serial)
		return
	}
	if ev.seen[serial] {
		return
	}
	ev.seen[serial] = true
	ev.eligible++

	entry := ev.entryFor(serial)
	if entry == nil {
		ev.checkUnregisteredHealth(d, serial)
		return
	}
	entry.Model = Sanitize(d.Model, MaxModelLen)
	entry.LastName = Sanitize(d.Name, MaxNameLen)
	entry.LastSeenAt = ev.now

	ev.checkReturn(entry)
	ev.checkHealth(entry, d)
	ev.checkSectors(entry, d)
	ev.plan.addWrite(*entry)
}

// entryFor returns the registry entry of the serial, registering it when new.
// It returns nil, and flags the plan, when the registry cap blocks a new serial.
func (ev *evaluation) entryFor(serial string) *models.DiskDriveRegistryEntry {
	if entry, ok := ev.entries[serial]; ok {
		return entry
	}
	if len(ev.entries) >= MaxRegistryEntriesPerDevice {
		ev.plan.CapReached = true
		return nil
	}
	entry := &models.DiskDriveRegistryEntry{Serial: serial, FirstSeenAt: ev.now}
	ev.entries[serial] = entry
	ev.order = append(ev.order, serial)
	return entry
}

// checkReturn clears a missing mark; a drive whose absence raised an event
// produces a returned finding (FR-017).
func (ev *evaluation) checkReturn(entry *models.DiskDriveRegistryEntry) {
	if entry.MissingSince == nil {
		return
	}
	wasAlerted := entry.MissingAlerted
	entry.MissingSince = nil
	entry.MissingAlerted = false
	if wasAlerted {
		ev.plan.Findings = append(ev.plan.Findings, Finding{Kind: FindingReturned, Drive: *entry})
	}
}

// checkUnregisteredHealth reports SMART FAILED for a drive that is not
// registered (no usable serial, removable, or registry full) from the sanitised
// snapshot values alone: no registration, baseline or missing logic.
func (ev *evaluation) checkUnregisteredHealth(d models.DiskDrive, serial string) {
	if !d.SmartAvailable || d.SmartHealth != SmartHealthFailed {
		return
	}
	drive := models.DiskDriveRegistryEntry{
		Serial:   serial,
		Model:    Sanitize(d.Model, MaxModelLen),
		LastName: Sanitize(d.Name, MaxNameLen),
	}
	ev.plan.Findings = append(ev.plan.Findings, Finding{Kind: FindingSmartFailed, Drive: drive, Unregistered: true})
}

func (ev *evaluation) checkHealth(entry *models.DiskDriveRegistryEntry, d models.DiskDrive) {
	if d.SmartAvailable && d.SmartHealth == SmartHealthFailed {
		ev.plan.Findings = append(ev.plan.Findings, Finding{Kind: FindingSmartFailed, Drive: *entry})
	}
}

// checkSectors records the bad-sector total. The first reading is a silent
// baseline, a higher one is a finding, a lower one is recorded silently.
func (ev *evaluation) checkSectors(entry *models.DiskDriveRegistryEntry, d models.DiskDrive) {
	if !d.SmartAvailable {
		return
	}
	total := BadSectorTotal(d)
	previous := entry.BadSectors
	entry.BadSectors = &total
	if previous != nil && total > *previous {
		ev.plan.Findings = append(ev.plan.Findings, Finding{
			Kind: FindingBadSectorsRose, Drive: *entry, OldTotal: *previous, NewTotal: total,
		})
	}
}

// markAbsentDrives starts the absence of every registered drive missing from
// the snapshot and reports the ones absent for at least MissingGrace.
func (ev *evaluation) markAbsentDrives() {
	for _, serial := range ev.order {
		entry := ev.entries[serial]
		if ev.seen[serial] {
			continue
		}
		if entry.MissingSince == nil {
			since := ev.now
			entry.MissingSince = &since
			ev.plan.addWrite(*entry)
			continue
		}
		if ev.now.Sub(*entry.MissingSince) >= MissingGrace {
			ev.plan.Findings = append(ev.plan.Findings, Finding{Kind: FindingMissing, Drive: *entry})
		}
	}
}

// BadSectorTotal is reallocated + pending + offline-uncorrectable sectors.
// Each counter is clamped to [0, MaxSectorCounter] first (a missing counter is
// 0), so the int64 sum cannot overflow (AD-017).
func BadSectorTotal(d models.DiskDrive) int64 {
	return clampCounter(d.SmartReallocated) + clampCounter(d.SmartPendingSector) + clampCounter(d.SmartOfflineUncorrectable)
}

func clampCounter(v *int64) int64 {
	if v == nil || *v < 0 {
		return 0
	}
	if *v > MaxSectorCounter {
		return MaxSectorCounter
	}
	return *v
}
