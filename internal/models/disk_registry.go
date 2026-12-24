package models

import "time"

// DiskDriveRegistryEntry is one physical drive of a device, keyed by serial
// (DISK-HEALTH-001). The operator owns Label; everything else is maintained
// from telemetry. BadSectors is nil until the first SMART reading (baseline).
type DiskDriveRegistryEntry struct {
	ID                int64      `json:"id"`
	DeviceID          string     `json:"device_id"`
	Serial            string     `json:"serial"`
	Label             string     `json:"label"`
	Model             string     `json:"model"`
	LastName          string     `json:"last_name"`
	BadSectors        *int64     `json:"bad_sectors"`
	FirstSeenAt       time.Time  `json:"first_seen_at"`
	LastSeenAt        time.Time  `json:"last_seen_at"`
	MissingSince      *time.Time `json:"missing_since"`
	MissingAlerted    bool       `json:"-"`
	MissingNotifiedAt *time.Time `json:"-"`
	SmartNotifiedAt   *time.Time `json:"-"`
}
