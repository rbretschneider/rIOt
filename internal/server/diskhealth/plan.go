package diskhealth

import (
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// FindingKind is what Evaluate found about one drive.
type FindingKind string

const (
	// FindingSmartFailed: the drive reports SMART health FAILED.
	FindingSmartFailed FindingKind = "smart_failed"
	// FindingBadSectorsRose: the bad-sector total is higher than the recorded one.
	FindingBadSectorsRose FindingKind = "bad_sectors_rose"
	// FindingMissing: a registered drive has been absent for at least MissingGrace.
	FindingMissing FindingKind = "missing"
	// FindingReturned: a drive reported missing is back.
	FindingReturned FindingKind = "returned"
)

// Finding is one drive condition the caller turns into an event. Drive is the
// registry state after this evaluation, before any notification is recorded;
// its notified-at timestamps drive the caller's durable cooldowns.
type Finding struct {
	Kind FindingKind
	// Unregistered marks a finding about a drive with no registry entry; it has
	// no durable cooldown and RecordEmitted ignores it.
	Unregistered bool
	// Drive carries serial, label, model, last name and the notified-at columns.
	Drive models.DiskDriveRegistryEntry
	// OldTotal and NewTotal are the bad-sector totals of FindingBadSectorsRose.
	OldTotal int64
	NewTotal int64
}

// Increase is the bad-sector growth of a FindingBadSectorsRose.
func (f Finding) Increase() int64 {
	return f.NewTotal - f.OldTotal
}

// Plan is the outcome of one Evaluate: the registry state to persist, the
// findings to turn into events, and whether the registry cap blocked a drive.
type Plan struct {
	// Writes is the telemetry-maintained state of every entry that changed or
	// was seen. Writing it never touches the operator label.
	Writes   []models.DiskDriveRegistryEntry
	Findings []Finding
	// CapReached is true when a new serial was not registered because the
	// device already holds MaxRegistryEntriesPerDevice entries.
	CapReached bool

	writeIndex map[string]int // serial -> index in Writes
	labels     map[string]string
}

// RecordEmitted notes that the caller raised an event for f at the given time.
// A missing finding sets missing_alerted (so a later return is reported) and
// missing_notified_at; a SMART finding sets smart_notified_at. These are the
// durable cooldown markers (ADD AD-014).
func (p *Plan) RecordEmitted(f Finding, at time.Time) {
	if f.Unregistered {
		return
	}
	entry := p.writeFor(f.Drive)
	switch f.Kind {
	case FindingMissing:
		entry.MissingAlerted = true
		entry.MissingNotifiedAt = &at
	case FindingSmartFailed:
		entry.SmartNotifiedAt = &at
	}
}

// DescribeDrive returns the text that names a snapshot drive in a message:
// the registry description when the drive is registered, else the plain
// "<name> (<model>)" fallback built from the sanitised snapshot values.
func (p *Plan) DescribeDrive(d models.DiskDrive) string {
	return DescribeUnregistered(d, p.labelOf(d))
}

func (p *Plan) labelOf(d models.DiskDrive) string {
	return p.labels[Sanitize(d.Serial, MaxSerialLen)]
}

// DescribeUnregistered names a drive from the snapshot alone, with an optional
// operator label. Without a serial it is the pre-registry "<name> (<model>)".
func DescribeUnregistered(d models.DiskDrive, label string) string {
	return DriveLabel(models.DiskDriveRegistryEntry{
		Serial:   Sanitize(d.Serial, MaxSerialLen),
		Label:    label,
		Model:    Sanitize(d.Model, MaxModelLen),
		LastName: Sanitize(d.Name, MaxNameLen),
	})
}

// writeFor returns the pending write of the drive's serial, adding a copy of
// the drive's state when the serial has none yet.
func (p *Plan) writeFor(drive models.DiskDriveRegistryEntry) *models.DiskDriveRegistryEntry {
	if i, ok := p.writeIndex[drive.Serial]; ok {
		return &p.Writes[i]
	}
	p.addWrite(drive)
	return &p.Writes[len(p.Writes)-1]
}

func (p *Plan) addWrite(entry models.DiskDriveRegistryEntry) {
	if p.writeIndex == nil {
		p.writeIndex = make(map[string]int)
	}
	p.writeIndex[entry.Serial] = len(p.Writes)
	p.Writes = append(p.Writes, entry)
}
