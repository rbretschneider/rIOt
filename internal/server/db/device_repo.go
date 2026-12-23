package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/auth"
)

// DeviceRepo handles device database operations.
type DeviceRepo struct {
	db                              *DB
	maxDevices, registrationsPerDay int
}

var ErrDeviceLimit = errors.New("device registration limit reached")

func (r *DeviceRepo) SetRegistrationLimits(total, daily int) {
	r.maxDevices = total
	r.registrationsPerDay = daily
}

func NewDeviceRepo(db *DB) *DeviceRepo {
	return &DeviceRepo{db: db}
}

func (r *DeviceRepo) Create(ctx context.Context, d *models.Device) error {
	tagsJSON, _ := json.Marshal(d.Tags)
	hwJSON, _ := json.Marshal(d.HardwareProfile)
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(732100058)`); err != nil {
		return err
	}
	maxDevices, daily := r.maxDevices, r.registrationsPerDay
	if maxDevices <= 0 {
		maxDevices = 500
	}
	if daily <= 0 {
		daily = 100
	}
	var count, recent int
	if err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE created_at>=now()-interval '24 hours') FROM devices`).Scan(&count, &recent); err != nil {
		return err
	}
	if count >= maxDevices || recent >= daily {
		return ErrDeviceLimit
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO devices (id, short_id, hostname, arch, agent_version, primary_ip, status, location, tags, hardware_profile, created_at, updated_at, self_update, self_update_reason)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		d.ID, d.ShortID, d.Hostname, d.Arch, d.AgentVersion, d.PrimaryIP, d.Status, d.Location, tagsJSON, hwJSON, d.CreatedAt, d.UpdatedAt,
		d.SelfUpdate, d.SelfUpdateReason,
	)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *DeviceRepo) Update(ctx context.Context, d *models.Device) error {
	tagsJSON, _ := json.Marshal(d.Tags)
	hwJSON, _ := json.Marshal(d.HardwareProfile)
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET hostname=$2, arch=$3, agent_version=$4, primary_ip=$5, status=$6, location=$7, tags=$8, hardware_profile=$9,
		 last_heartbeat=$10, last_telemetry=$11, updated_at=$12, self_update=$13, self_update_reason=$14 WHERE id=$1`,
		d.ID, d.Hostname, d.Arch, d.AgentVersion, d.PrimaryIP, d.Status, d.Location, tagsJSON, hwJSON,
		d.LastHeartbeat, d.LastTelemetry, time.Now().UTC(),
		d.SelfUpdate, d.SelfUpdateReason,
	)
	return err
}

func (r *DeviceRepo) GetByID(ctx context.Context, id string) (*models.Device, error) {
	d := &models.Device{}
	var tagsJSON, hwJSON []byte
	err := r.db.Pool.QueryRow(ctx,
		`SELECT id, short_id, hostname, arch, agent_version, primary_ip, status, location, tags, docker_available, docker_container_count, docker_auto_update_container_count, auto_patch, os_family, os_name, self_update, self_update_reason, hardware_profile,
		 last_heartbeat, last_telemetry, created_at, updated_at FROM devices WHERE id=$1`, id,
	).Scan(&d.ID, &d.ShortID, &d.Hostname, &d.Arch, &d.AgentVersion, &d.PrimaryIP, &d.Status, &d.Location, &tagsJSON, &d.DockerAvailable, &d.DockerContainerCount, &d.DockerAutoUpdateContainerCount, &d.AutoPatch, &d.OSFamily, &d.OSName, &d.SelfUpdate, &d.SelfUpdateReason, &hwJSON,
		&d.LastHeartbeat, &d.LastTelemetry, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return nil, err
	}
	d.ComputeManualUpdate()
	json.Unmarshal(tagsJSON, &d.Tags)
	if len(hwJSON) > 0 {
		d.HardwareProfile = &models.HardwareProfile{}
		json.Unmarshal(hwJSON, d.HardwareProfile)
	}
	return d, nil
}

func (r *DeviceRepo) List(ctx context.Context) ([]models.Device, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT id, short_id, hostname, arch, agent_version, primary_ip, status, location, tags, docker_available, docker_container_count, docker_auto_update_container_count, auto_patch, os_family, os_name, self_update, self_update_reason, hardware_profile,
		 last_heartbeat, last_telemetry, created_at, updated_at FROM devices ORDER BY hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	devices := []models.Device{}
	for rows.Next() {
		var d models.Device
		var tagsJSON, hwJSON []byte
		if err := rows.Scan(&d.ID, &d.ShortID, &d.Hostname, &d.Arch, &d.AgentVersion, &d.PrimaryIP, &d.Status, &d.Location, &tagsJSON, &d.DockerAvailable, &d.DockerContainerCount, &d.DockerAutoUpdateContainerCount, &d.AutoPatch, &d.OSFamily, &d.OSName, &d.SelfUpdate, &d.SelfUpdateReason, &hwJSON,
			&d.LastHeartbeat, &d.LastTelemetry, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		d.ComputeManualUpdate()
		json.Unmarshal(tagsJSON, &d.Tags)
		if len(hwJSON) > 0 {
			d.HardwareProfile = &models.HardwareProfile{}
			json.Unmarshal(hwJSON, d.HardwareProfile)
		}
		devices = append(devices, d)
	}
	return devices, nil
}

func (r *DeviceRepo) Delete(ctx context.Context, id string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM devices WHERE id=$1`, id)
	return err
}

func (r *DeviceRepo) SetStatus(ctx context.Context, id string, status models.DeviceStatus) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET status=$2, updated_at=NOW() WHERE id=$1`, id, status)
	return err
}

func (r *DeviceRepo) UpdateHeartbeatTime(ctx context.Context, id string, agentVersion string) error {
	if agentVersion != "" {
		_, err := r.db.Pool.Exec(ctx,
			`UPDATE devices SET last_heartbeat=NOW(), status='online', agent_version=$2, updated_at=NOW() WHERE id=$1`, id, agentVersion)
		return err
	}
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET last_heartbeat=NOW(), status='online', updated_at=NOW() WHERE id=$1`, id)
	return err
}

func (r *DeviceRepo) UpdateTelemetryTime(ctx context.Context, id string) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET last_telemetry=NOW(), updated_at=NOW() WHERE id=$1`, id)
	return err
}

func (r *DeviceRepo) UpdatePrimaryIP(ctx context.Context, id, ip string) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET primary_ip=$2, updated_at=NOW() WHERE id=$1`, id, ip)
	return err
}

func (r *DeviceRepo) UpdateDockerAvailable(ctx context.Context, id string, available bool, containerCount, autoUpdateCount int) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET docker_available=$2, docker_container_count=$3, docker_auto_update_container_count=$4, updated_at=NOW() WHERE id=$1`,
		id, available, containerCount, autoUpdateCount)
	return err
}

// UpdateOS records the device's operating system so it outlives telemetry
// retention. It writes only on a change: telemetry arrives every minute and the
// value almost never changes, so an unconditional UPDATE would only make dead rows.
func (r *DeviceRepo) UpdateOS(ctx context.Context, id, family, name string) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET os_family=$2, os_name=$3, updated_at=NOW()
		 WHERE id=$1 AND (os_family<>$2 OR os_name<>$3)`, id, family, name)
	return err
}

func (r *DeviceRepo) Summary(ctx context.Context) (*models.FleetSummary, error) {
	s := &models.FleetSummary{}
	err := r.db.Pool.QueryRow(ctx,
		`SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE status='online'),
			COUNT(*) FILTER (WHERE status='offline'),
			COUNT(*) FILTER (WHERE status='warning')
		FROM devices`).Scan(&s.TotalDevices, &s.OnlineCount, &s.OfflineCount, &s.WarningCount)
	if err != nil {
		return nil, err
	}
	r.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM events WHERE created_at > NOW() - INTERVAL '24 hours'`).Scan(&s.RecentEvents)
	return s, nil
}

// AgentVersionCount represents a version and its device count.
type AgentVersionCount struct {
	Version string `json:"version"`
	Count   int    `json:"count"`
	// Manual is how many of them cannot update themselves (AGENT-UPDATE-001).
	Manual int `json:"manual"`
}

// AgentVersionSummary returns device counts grouped by agent_version.
func (r *DeviceRepo) AgentVersionSummary(ctx context.Context) ([]AgentVersionCount, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT COALESCE(agent_version, 'unknown') AS version, COUNT(*) AS count,
		 COUNT(*) FILTER (WHERE ` + manualUpdateSQL + `) AS manual
		 FROM devices GROUP BY COALESCE(agent_version, 'unknown') ORDER BY count DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := []AgentVersionCount{}
	for rows.Next() {
		var v AgentVersionCount
		if err := rows.Scan(&v.Version, &v.Count, &v.Manual); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, nil
}

// ListByVersion returns devices with a specific agent_version.
func (r *DeviceRepo) ListByVersion(ctx context.Context, version string) ([]models.Device, error) {
	query := `SELECT id, short_id, hostname, arch, agent_version, primary_ip, status, location, tags, docker_available, docker_container_count, docker_auto_update_container_count, auto_patch, os_family, os_name, self_update, self_update_reason, hardware_profile,
		 last_heartbeat, last_telemetry, created_at, updated_at FROM devices WHERE COALESCE(agent_version, 'unknown') = $1 ORDER BY hostname`
	rows, err := r.db.Pool.Query(ctx, query, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	devices := []models.Device{}
	for rows.Next() {
		var d models.Device
		var tagsJSON, hwJSON []byte
		if err := rows.Scan(&d.ID, &d.ShortID, &d.Hostname, &d.Arch, &d.AgentVersion, &d.PrimaryIP, &d.Status, &d.Location, &tagsJSON, &d.DockerAvailable, &d.DockerContainerCount, &d.DockerAutoUpdateContainerCount, &d.AutoPatch, &d.OSFamily, &d.OSName, &d.SelfUpdate, &d.SelfUpdateReason, &hwJSON,
			&d.LastHeartbeat, &d.LastTelemetry, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		d.ComputeManualUpdate()
		json.Unmarshal(tagsJSON, &d.Tags)
		if len(hwJSON) > 0 {
			d.HardwareProfile = &models.HardwareProfile{}
			json.Unmarshal(hwJSON, d.HardwareProfile)
		}
		devices = append(devices, d)
	}
	return devices, nil
}

// StoreAPIKey hashes the key and stores only the hash.
func (r *DeviceRepo) StoreAPIKey(ctx context.Context, plaintextKey, deviceID string) error {
	hash := auth.HashAPIKey(plaintextKey)
	_, err := r.db.Pool.Exec(ctx,
		`INSERT INTO api_keys (key_hash, device_id, created_at) VALUES ($1, $2, NOW())`, hash, deviceID)
	return err
}

// LookupAPIKey hashes the incoming key and looks up by hash.
func (r *DeviceRepo) LookupAPIKey(ctx context.Context, plaintextKey string) (string, error) {
	hash := auth.HashAPIKey(plaintextKey)
	var deviceID string
	err := r.db.Pool.QueryRow(ctx, `SELECT device_id FROM api_keys WHERE key_hash=$1`, hash).Scan(&deviceID)
	if err != nil {
		return "", fmt.Errorf("invalid api key")
	}
	return deviceID, nil
}

// DeleteAPIKeysByDevice removes all API keys for a device (for key rotation).
func (r *DeviceRepo) DeleteAPIKeysByDevice(ctx context.Context, deviceID string) error {
	_, err := r.db.Pool.Exec(ctx, `DELETE FROM api_keys WHERE device_id=$1`, deviceID)
	return err
}

// HasAPIKey reports whether the device has at least one API key. It backs the
// "keyless device" gate on registration-key re-registration (REG-HARDEN-001).
func (r *DeviceRepo) HasAPIKey(ctx context.Context, deviceID string) (bool, error) {
	var exists bool
	err := r.db.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM api_keys WHERE device_id=$1)`, deviceID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("has api key: %w", err)
	}
	return exists, nil
}

// FindByDeviceUUID finds a device by its existing UUID (for re-registration).
func (r *DeviceRepo) FindByDeviceUUID(ctx context.Context, id string) (*models.Device, error) {
	return r.GetByID(ctx, id)
}

// UpdateLocation sets the location for a device.
func (r *DeviceRepo) UpdateLocation(ctx context.Context, id, location string) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET location=$2, updated_at=NOW() WHERE id=$1`, id, location)
	return err
}

// UpdateTags replaces the tags for a device.
func (r *DeviceRepo) UpdateTags(ctx context.Context, id string, tags []string) error {
	tagsJSON, _ := json.Marshal(tags)
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET tags=$2, updated_at=NOW() WHERE id=$1`, id, tagsJSON)
	return err
}

// UpdateAutoPatch sets the auto_patch flag for a device.
func (r *DeviceRepo) UpdateAutoPatch(ctx context.Context, id string, enabled bool) error {
	_, err := r.db.Pool.Exec(ctx,
		`UPDATE devices SET auto_patch=$2, updated_at=NOW() WHERE id=$1`, id, enabled)
	return err
}

// GetAutoPatch returns the auto_patch flag for a device.
func (r *DeviceRepo) GetAutoPatch(ctx context.Context, id string) (bool, error) {
	var enabled bool
	err := r.db.Pool.QueryRow(ctx, `SELECT auto_patch FROM devices WHERE id=$1`, id).Scan(&enabled)
	return enabled, err
}

// manualUpdateSQL is models.ManualUpdate as a WHERE condition; a Postgres test
// keeps the two in step.
const manualUpdateSQL = `(self_update = 'no' OR (self_update = '' AND os_family IN ('macos','windows')))`
