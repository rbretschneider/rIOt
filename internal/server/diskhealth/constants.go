// Package diskhealth holds every drive-health decision of DISK-HEALTH-001 as
// pure functions: given a telemetry snapshot, the device's registry entries and
// the current time it returns a Plan (registry writes and findings). It does no
// I/O and reads no clock, so all of its behaviour is tested without a database.
package diskhealth

import "time"

// Limits on untrusted agent input and on registry growth (ADD AD-005, AD-012,
// AD-017).
const (
	// MaxDrivesPerSnapshot bounds the drives processed from one snapshot.
	MaxDrivesPerSnapshot = 64
	// MaxRegistryEntriesPerDevice bounds the registry rows of one device.
	MaxRegistryEntriesPerDevice = 128
	// MaxSerialLen, MaxModelLen and MaxNameLen bound agent strings, in runes.
	MaxSerialLen = 128
	MaxModelLen  = 128
	MaxNameLen   = 64
	// MaxLabelLen bounds the operator label, in runes.
	MaxLabelLen = 64
	// MaxSectorCounter clamps each SMART sector counter so sums cannot overflow.
	MaxSectorCounter int64 = 1_000_000_000
)

// Alerting policy (ADD AD-003, AD-013).
const (
	// MissingGrace is how long a drive must be absent before it is reported
	// missing; it rides out a one-snapshot sysfs glitch.
	MissingGrace = 5 * time.Minute
	// MaxDriveNotificationsPerSnapshot bounds the notifications one device
	// sends per evaluation.
	MaxDriveNotificationsPerSnapshot = 5
	// MaxCombinedMessageLen bounds the combined missing-drives message, in runes.
	MaxCombinedMessageLen = 1000
)

// Default cooldowns applied when no alert rule matches a finding.
const (
	DefaultSmartCooldown   = time.Hour
	DefaultSectorsCooldown = time.Hour
	DefaultMissingCooldown = 24 * time.Hour
)

// Alert-rule metrics evaluated for drive findings.
const (
	MetricSmartHealth = "disk_smart_health"
	MetricBadSectors  = "disk_bad_sectors"
	MetricMissing     = "disk_missing"
)

// SmartHealthFailed is the agent's health value for a failing drive.
const SmartHealthFailed = "FAILED"
