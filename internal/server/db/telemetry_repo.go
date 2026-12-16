package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/jackc/pgx/v5"
)

// FutureSkewAllowance is how far ahead of the server clock a snapshot or
// heartbeat timestamp may be and still be trusted (REG-HARDEN-001 FR-030).
// Ingest clamps anything later to the receive time; the read queries below
// exclude any already-stored row later than now + this allowance.
const FutureSkewAllowance = 5 * time.Minute

// notFutureDatedSQL is the read-side guard spliced into every snapshot and
// heartbeat read (REG-HARDEN-001 FR-036, FR-037). It keeps a future-dated row
// from being selected as a device's "latest" or appearing in history. In the
// DISTINCT ON queries it must sit INSIDE the subquery so a device falls back to
// its newest valid row instead of disappearing. The interval literal must equal
// FutureSkewAllowance (checked by a unit test).
const notFutureDatedSQL = "timestamp <= NOW() + interval '5 minutes'"

// SnapshotSummary is a lightweight projection of a telemetry snapshot
// containing only the fields needed by fleet and security overview endpoints.
// This avoids deserializing the full multi-MB JSONB blob per device.
type SnapshotSummary struct {
	DeviceID string
	Updates  *models.UpdateInfo
	// UpdatesAt is the timestamp of the snapshot that supplied Updates; nil
	// when there is none.
	UpdatesAt *time.Time
	Security *models.SecurityInfo
	WebCerts []models.ProxyCert // flattened from WebServers.Servers[].Certs
}

// TelemetryRepo handles telemetry database operations.
type TelemetryRepo struct {
	db *DB
}

func NewTelemetryRepo(db *DB) *TelemetryRepo {
	return &TelemetryRepo{db: db}
}

// StoreHeartbeat inserts a heartbeat record.
func (r *TelemetryRepo) StoreHeartbeat(ctx context.Context, hb *models.Heartbeat) error {
	dataJSON, _ := json.Marshal(hb.Data)
	_, err := r.db.Pool.Exec(ctx,
		`INSERT INTO heartbeats (device_id, timestamp, data) VALUES ($1, $2, $3)`,
		hb.DeviceID, hb.Timestamp, dataJSON)
	return err
}

// StoreSnapshot inserts a full telemetry snapshot.
func (r *TelemetryRepo) StoreSnapshot(ctx context.Context, snap *models.TelemetrySnapshot) error {
	dataJSON, _ := json.Marshal(snap.Data)
	_, err := r.db.Pool.Exec(ctx,
		`INSERT INTO telemetry_snapshots (device_id, timestamp, data) VALUES ($1, $2, $3)`,
		snap.DeviceID, snap.Timestamp, dataJSON)
	return err
}

// LatestSnapshotTime returns the timestamp of the device's current telemetry
// state (the newest snapshot inside notFutureDatedSQL), or ok=false when it has
// none. The server compares an incoming snapshot against it to keep history in
// order (CMD-LIFECYCLE-001 FR-069); the shared guard means a future-dated row
// stored before ingest clamping can never freeze a device's current state.
func (r *TelemetryRepo) LatestSnapshotTime(ctx context.Context, deviceID string) (time.Time, bool, error) {
	var ts time.Time
	err := r.db.Pool.QueryRow(ctx,
		`SELECT timestamp FROM telemetry_snapshots
		 WHERE device_id=$1 AND `+notFutureDatedSQL+`
		 ORDER BY timestamp DESC LIMIT 1`, deviceID).Scan(&ts)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return ts, true, nil
}

// GetLatestSnapshot returns the most recent telemetry for a device.
func (r *TelemetryRepo) GetLatestSnapshot(ctx context.Context, deviceID string) (*models.TelemetrySnapshot, error) {
	snap := &models.TelemetrySnapshot{}
	var dataJSON []byte
	err := r.db.Pool.QueryRow(ctx,
		`SELECT id, device_id, timestamp, data FROM telemetry_snapshots
		 WHERE device_id=$1 AND `+notFutureDatedSQL+`
		 ORDER BY timestamp DESC LIMIT 1`, deviceID,
	).Scan(&snap.ID, &snap.DeviceID, &snap.Timestamp, &dataJSON)
	if err != nil {
		return nil, err
	}
	json.Unmarshal(dataJSON, &snap.Data)
	if err := r.restoreOmittedSections(ctx, snap, dataJSON); err != nil {
		return nil, err
	}
	return snap, nil
}

// GetAllLatestSnapshots returns the most recent telemetry for every device.
func (r *TelemetryRepo) GetAllLatestSnapshots(ctx context.Context) ([]models.TelemetrySnapshot, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT DISTINCT ON (device_id) id, device_id, timestamp, data
		 FROM telemetry_snapshots
		 WHERE `+notFutureDatedSQL+`
		 ORDER BY device_id, timestamp DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	snapshots := []models.TelemetrySnapshot{}
	for rows.Next() {
		var s models.TelemetrySnapshot
		var dataJSON []byte
		if err := rows.Scan(&s.ID, &s.DeviceID, &s.Timestamp, &dataJSON); err != nil {
			return nil, err
		}
		json.Unmarshal(dataJSON, &s.Data)
		if err := r.restoreOmittedSections(ctx, &s, dataJSON); err != nil {
			return nil, err
		}
		snapshots = append(snapshots, s)
	}
	return snapshots, nil
}

// GetAllLatestSummaries returns lightweight projections of the latest snapshot
// per device, extracting only the updates, security, and web_servers.certs
// fields via PostgreSQL JSONB operators. This avoids loading multi-MB blobs.
func (r *TelemetryRepo) GetAllLatestSummaries(ctx context.Context) ([]SnapshotSummary, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT device_id,
			CASE WHEN data->'dropped_sections' ? 'updates' THEN (SELECT s.data->'updates' FROM telemetry_snapshots s WHERE s.device_id=latest.device_id AND s.data ? 'updates' AND s.timestamp <= now()+interval '5 minutes' ORDER BY s.timestamp DESC LIMIT 1) ELSE data->'updates' END AS updates,
			CASE WHEN data->'dropped_sections' ? 'updates' THEN (SELECT s.timestamp FROM telemetry_snapshots s WHERE s.device_id=latest.device_id AND s.data ? 'updates' AND s.timestamp <= now()+interval '5 minutes' ORDER BY s.timestamp DESC LIMIT 1) ELSE CASE WHEN data ? 'updates' THEN latest.timestamp END END AS updates_at,
			CASE WHEN data->'dropped_sections' ? 'security' THEN (SELECT s.data->'security' FROM telemetry_snapshots s WHERE s.device_id=latest.device_id AND s.data ? 'security' AND s.timestamp <= now()+interval '5 minutes' ORDER BY s.timestamp DESC LIMIT 1) ELSE data->'security' END AS security,
			CASE WHEN data->'dropped_sections' ? 'web_servers' THEN (SELECT s.data->'web_servers'->'servers' FROM telemetry_snapshots s WHERE s.device_id=latest.device_id AND s.data ? 'web_servers' AND s.timestamp <= now()+interval '5 minutes' ORDER BY s.timestamp DESC LIMIT 1) ELSE data->'web_servers'->'servers' END AS servers
		 FROM (
			SELECT DISTINCT ON (device_id) device_id, timestamp, data
			FROM telemetry_snapshots
			WHERE `+notFutureDatedSQL+`
			ORDER BY device_id, timestamp DESC
		 ) latest`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var summaries []SnapshotSummary
	for rows.Next() {
		var s SnapshotSummary
		var updatesJSON, securityJSON, serversJSON []byte
		if err := rows.Scan(&s.DeviceID, &updatesJSON, &s.UpdatesAt, &securityJSON, &serversJSON); err != nil {
			return nil, err
		}
		if len(updatesJSON) > 0 && string(updatesJSON) != "null" {
			s.Updates = &models.UpdateInfo{}
			json.Unmarshal(updatesJSON, s.Updates)
		}
		if len(securityJSON) > 0 && string(securityJSON) != "null" {
			s.Security = &models.SecurityInfo{}
			json.Unmarshal(securityJSON, s.Security)
		}
		if len(serversJSON) > 0 && string(serversJSON) != "null" {
			var servers []models.ProxyServer
			json.Unmarshal(serversJSON, &servers)
			for _, srv := range servers {
				s.WebCerts = append(s.WebCerts, srv.Certs...)
			}
		}
		summaries = append(summaries, s)
	}
	return summaries, nil
}

// GetHistory returns paginated telemetry snapshots for a device.
func (r *TelemetryRepo) GetHistory(ctx context.Context, deviceID string, limit, offset int) ([]models.TelemetrySnapshot, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.Pool.Query(ctx,
		`SELECT id, device_id, timestamp, data FROM telemetry_snapshots
		 WHERE device_id=$1 AND `+notFutureDatedSQL+`
		 ORDER BY timestamp DESC LIMIT $2 OFFSET $3`,
		deviceID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	snapshots := []models.TelemetrySnapshot{}
	for rows.Next() {
		var s models.TelemetrySnapshot
		var dataJSON []byte
		if err := rows.Scan(&s.ID, &s.DeviceID, &s.Timestamp, &dataJSON); err != nil {
			return nil, err
		}
		json.Unmarshal(dataJSON, &s.Data)
		snapshots = append(snapshots, s)
	}
	return snapshots, nil
}

// GetHeartbeatHistory returns recent heartbeats for a device.
func (r *TelemetryRepo) GetHeartbeatHistory(ctx context.Context, deviceID string, since time.Time) ([]models.Heartbeat, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT id, device_id, timestamp, data FROM heartbeats
		 WHERE device_id=$1 AND timestamp >= $2 AND `+notFutureDatedSQL+`
		 ORDER BY timestamp ASC`,
		deviceID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	heartbeats := []models.Heartbeat{}
	for rows.Next() {
		var hb models.Heartbeat
		var dataJSON []byte
		if err := rows.Scan(&hb.ID, &hb.DeviceID, &hb.Timestamp, &dataJSON); err != nil {
			return nil, err
		}
		json.Unmarshal(dataJSON, &hb.Data)
		heartbeats = append(heartbeats, hb)
	}
	return heartbeats, nil
}

// GetFleetHeartbeats returns heartbeats for all devices since the given time,
// grouped by device ID. A single query is used so the dashboard can fetch 60
// minutes of fleet-wide data in one round trip (AD-001).
func (r *TelemetryRepo) GetFleetHeartbeats(ctx context.Context, since time.Time) (map[string][]models.Heartbeat, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT device_id, timestamp, data
		 FROM heartbeats
		 WHERE timestamp >= $1 AND `+notFutureDatedSQL+`
		 ORDER BY device_id, timestamp ASC`,
		since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string][]models.Heartbeat)
	for rows.Next() {
		var hb models.Heartbeat
		var dataJSON []byte
		if err := rows.Scan(&hb.DeviceID, &hb.Timestamp, &dataJSON); err != nil {
			return nil, err
		}
		json.Unmarshal(dataJSON, &hb.Data)
		result[hb.DeviceID] = append(result[hb.DeviceID], hb)
	}
	return result, rows.Err()
}

// GetGPUDeviceIDs returns the IDs of devices whose latest telemetry snapshot
// contains at least one GPU in gpu_telemetry.gpus. Uses JSONB projection to
// avoid full-blob decode (AD-008).
func (r *TelemetryRepo) GetGPUDeviceIDs(ctx context.Context) ([]string, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT device_id
		 FROM (
			SELECT DISTINCT ON (device_id) device_id, data
			FROM telemetry_snapshots
			WHERE `+notFutureDatedSQL+`
			ORDER BY device_id, timestamp DESC
		 ) latest
		 WHERE jsonb_array_length(data->'gpu_telemetry'->'gpus') > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Bounds of fleetUpdateInputsSQL. fleetUpdateLookback is how many of a device's
// newest snapshots are looked at for a section that the newest snapshot dropped
// (storage quota, PATCH-DASH-001 AD-009); fleetUpdateContainerCap is how many
// outdated containers one device lists.
const (
	fleetUpdateLookback     = 200
	fleetUpdateContainerCap = 200
)

// The same bounds as text, for the query: the planner must see the numbers.
var (
	fleetUpdateLookbackSQL     = strconv.Itoa(fleetUpdateLookback)
	fleetUpdateContainerCapSQL = strconv.Itoa(fleetUpdateContainerCap)
)

// fleetUpdateNames renders a list of names cut in SQL: at most 1,000 entries of
// at most 128 characters, or an empty list when expr is not an array.
func fleetUpdateNames(expr string) string {
	return `COALESCE((SELECT jsonb_agg(left(n,128) ORDER BY ord) FROM jsonb_array_elements_text(
 CASE WHEN jsonb_typeof(` + expr + `)='array' THEN ` + expr + ` ELSE '[]'::jsonb END) WITH ORDINALITY AS names(n,ord) WHERE ord<=1000),'[]'::jsonb)`
}

// fleetUpdateReportSQL is the allowlisted, cut projection of a stored updates
// section (v.u). It has the shape of models.UpdateInfo, and nothing else of the
// snapshot leaves the database. Package rows are cut to 1,000 with texts of at
// most 128 characters; the held lists likewise (AD-009, AD-011).
var fleetUpdateReportSQL = `jsonb_build_object(
 'package_manager', left(v.u->>'package_manager',32),
 'pending_updates', v.u->'pending_updates',
 'pending_security_count', v.u->'pending_security_count',
 'pending_kernel_update', v.u->'pending_kernel_update',
 'pending_reboot_class_count', v.u->'pending_reboot_class_count',
 'reboot_required', v.u->'reboot_required',
 'last_check_time', v.u->'last_check_time',
 'lists_freshness', left(v.u->>'lists_freshness',16),
 'allow_patching', v.u->'allow_patching',
 'check_failed', v.u->'check_failed',
 'platform', left(v.u->>'platform',32),
 'patch_actions', CASE WHEN jsonb_typeof(v.u->'patch_actions')='array' THEN v.u->'patch_actions' END,
 'release_upgrade', CASE WHEN jsonb_typeof(v.u->'release_upgrade')='object' THEN jsonb_build_object(
   'status', left(v.u->'release_upgrade'->>'status',16), 'name', left(v.u->'release_upgrade'->>'name',128)) END,
 'extra_updaters', CASE WHEN jsonb_typeof(v.u->'extra_updaters')='array' THEN v.u->'extra_updaters' END,
 'held_packages', ` + fleetUpdateNames("v.u->'held_packages'") + `,
 'other_holds', CASE WHEN jsonb_typeof(v.u->'other_holds')='object' THEN jsonb_build_object(
   'status', left(v.u->'other_holds'->>'status',16), 'total', v.u->'other_holds'->'total',
   'packages', ` + fleetUpdateNames("v.u->'other_holds'->'packages'") + `) END,
 'updates', COALESCE((SELECT jsonb_agg(jsonb_build_object(
   'name', left(p->>'name',128), 'current_ver', left(p->>'current_ver',128), 'new_ver', left(p->>'new_ver',128),
   'is_security', p->'is_security', 'class', left(p->>'class',16), 'source', left(p->>'source',128),
   'security', left(p->>'security',8)) ORDER BY ord)
   FROM jsonb_array_elements(CASE WHEN jsonb_typeof(v.u->'updates')='array' THEN v.u->'updates' ELSE '[]'::jsonb END)
   WITH ORDINALITY AS pk(p,ord) WHERE ord<=1000),'[]'::jsonb))`

// fleetUpdateInputsSQL: one statement. Per device and section it looks at the
// newest snapshots, at most fleetUpdateLookback, newest first, and takes the
// first one that has the section, so a snapshot trimmed by the storage quota
// does not hide the last known state. The ordered index scan on
// (device_id, timestamp DESC) feeds the lookup lazily: when the newest snapshot
// has the section, one row is read and its data column is opened once. The
// section is extracted in a subquery with OFFSET 0, which stops the planner
// from repeating the extraction at every use. The limits are written into the
// text as numbers, because the planner must see them to choose the ordered
// scan. A host that cannot have the section is not looked at: Windows and macOS
// have no package data, and a host without Docker has no containers.
var fleetUpdateInputsSQL = `SELECT d.id, d.hostname, d.status, d.os_family, d.os_name, COALESCE(d.agent_version,''), d.auto_patch,
 up.ts, up.report, dk.outdated, dk.outdated_total, dk.unchecked
FROM devices d
LEFT JOIN LATERAL (
 SELECT x.timestamp AS ts, ` + fleetUpdateReportSQL + ` AS report
 FROM (SELECT timestamp, data FROM telemetry_snapshots
       WHERE device_id=d.id AND d.os_family NOT IN ('windows','macos') AND ` + notFutureDatedSQL + `
       ORDER BY timestamp DESC LIMIT ` + fleetUpdateLookbackSQL + `) x
 CROSS JOIN LATERAL (SELECT x.data->'updates' AS u OFFSET 0) v
 WHERE jsonb_typeof(v.u)='object'
 ORDER BY x.timestamp DESC LIMIT 1) up ON true
LEFT JOIN LATERAL (
 SELECT
  (SELECT jsonb_agg(jsonb_build_object('id',left(c->>'id',128),'name',left(c->>'name',128),'image',left(c->>'image',512)) ORDER BY ord)
   FROM (SELECT c, ord FROM jsonb_array_elements(w.arr) WITH ORDINALITY AS e(c,ord)
         WHERE c->>'update_status'='update_available' ORDER BY ord LIMIT ` + fleetUpdateContainerCapSQL + `) o) AS outdated,
  (SELECT count(*) FROM jsonb_array_elements(w.arr) AS e(c) WHERE c->>'update_status'='update_available') AS outdated_total,
  (SELECT count(*) FROM jsonb_array_elements(w.arr) AS e(c)
   WHERE c->>'state'='running' AND COALESCE(c->>'update_status','') IN ('','check_failed')) AS unchecked
 FROM (SELECT timestamp, data FROM telemetry_snapshots
       WHERE device_id=d.id AND d.docker_available AND ` + notFutureDatedSQL + `
       ORDER BY timestamp DESC LIMIT ` + fleetUpdateLookbackSQL + `) y
 CROSS JOIN LATERAL (SELECT y.data->'docker' AS dk OFFSET 0) v
 CROSS JOIN LATERAL (SELECT CASE WHEN jsonb_typeof(v.dk->'containers')='array' THEN v.dk->'containers' ELSE '[]'::jsonb END AS arr OFFSET 0) w
 WHERE jsonb_typeof(v.dk)='object'
 ORDER BY y.timestamp DESC LIMIT 1) dk ON true
WHERE ($1 = '' OR d.id = $1)
ORDER BY lower(d.hostname), d.id`

// GetFleetUpdateInputs implements TelemetryRepository; see the interface.
func (r *TelemetryRepo) GetFleetUpdateInputs(ctx context.Context, deviceID string) ([]FleetUpdateInput, error) {
	rows, err := r.db.Pool.Query(ctx, fleetUpdateInputsSQL, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FleetUpdateInput{}
	for rows.Next() {
		var in FleetUpdateInput
		var report, outdated []byte
		var outdatedTotal, unchecked *int
		if err := rows.Scan(&in.DeviceID, &in.Hostname, &in.Status, &in.OSFamily, &in.OSName, &in.AgentVersion, &in.AutoPatch,
			&in.UpdatesAt, &report, &outdated, &outdatedTotal, &unchecked); err != nil {
			return nil, err
		}
		if len(report) > 0 {
			var u models.UpdateInfo
			if err := json.Unmarshal(report, &u); err != nil {
				// One unreadable report must not hide every other host. This one
				// then has no report, which reads as "can't tell", never as zero.
				slog.Warn("fleet updates: stored report unreadable", "device_id", in.DeviceID, "error", err.Error())
				in.UpdatesAt = nil
			} else {
				u.LimitReported()
				in.Updates = &u
			}
		}
		if len(outdated) > 0 {
			if err := json.Unmarshal(outdated, &in.Containers.Outdated); err != nil {
				return nil, fmt.Errorf("decode containers of device %s: %w", in.DeviceID, err)
			}
		}
		if outdatedTotal != nil {
			in.Containers.OutdatedTotal = *outdatedTotal
		}
		if unchecked != nil {
			in.Containers.Unchecked = *unchecked
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// GetFleetContainerLeaderboard returns a slim container projection per device
// from the latest Docker-bearing snapshots. SQL selects only the allowlisted
// fields before transfer, including when a trimmed snapshot omits Docker (AD-011).
func (r *TelemetryRepo) GetFleetContainerLeaderboard(ctx context.Context) ([]FleetContainerProjection, error) {
	// Build the allowlist in SQL: env, mounts, network attachments and arbitrary
	// labels never cross the database connection or enter Go memory.
	// Pick one row per device with an index lookup before projecting JSON; a
	// global DISTINCT ON would inspect Docker JSON across the full history.
	rows, err := r.db.Pool.Query(ctx, `SELECT device_id,
 COALESCE((SELECT jsonb_agg(jsonb_build_object(
 'id', left(c->>'id',128),
'short_id', left(c->>'short_id',128),
'name', left(c->>'name',128),
'image', left(c->>'image',512),
'image_id', left(c->>'image_id',128),
'state', left(c->>'state',32),
'status', left(c->>'status',512),
'health_status', left(c->>'health_status',64),
'started_at', left(c->>'started_at',64),
'finished_at', left(c->>'finished_at',64),
'exit_code', c->'exit_code',
'update_available', c->'update_available',
'update_status', left(c->>'update_status',64),
'update_reason', left(c->>'update_reason',512),
'cpu_percent', c->'cpu_percent',
'mem_usage', c->'mem_usage',
'mem_limit', c->'mem_limit',
'mem_limit_configured', c->'mem_limit_configured',
'restart_count', c->'restart_count',
'network_mode', left(c->>'network_mode',256),
'labels', jsonb_build_object('com.docker.compose.project', CASE WHEN length(c->'labels'->>'com.docker.compose.project')<=512 THEN c->'labels'->>'com.docker.compose.project' ELSE '' END,
'com.docker.compose.service', CASE WHEN length(c->'labels'->>'com.docker.compose.service')<=512 THEN c->'labels'->>'com.docker.compose.service' ELSE '' END,
'com.docker.compose.project.working_dir', CASE WHEN length(c->'labels'->>'com.docker.compose.project.working_dir')<=1024 THEN c->'labels'->>'com.docker.compose.project.working_dir' ELSE '' END,
'com.docker.compose.project.config_files', CASE WHEN length(c->'labels'->>'com.docker.compose.project.config_files')<=10250 THEN c->'labels'->>'com.docker.compose.project.config_files' ELSE '' END,
'riot.name', left(c->'labels'->>'riot.name',512),
'riot.icon', left(c->'labels'->>'riot.icon',512),
'riot.group', left(c->'labels'->>'riot.group',512),
'riot.tags', left(c->'labels'->>'riot.tags',512),
'riot.role', left(c->'labels'->>'riot.role',512)),
'ports', COALESCE((SELECT jsonb_agg(jsonb_build_object('container_port',left(p->>'container_port',16),'host_port',left(p->>'host_port',16),'protocol',left(p->>'protocol',8),'host_ip',left(p->>'host_ip',64)) ORDER BY ord) FROM jsonb_array_elements(CASE WHEN jsonb_typeof(c->'ports')='array' THEN c->'ports' ELSE '[]'::jsonb END) WITH ORDINALITY AS ports(p,ord) WHERE ord<=256),'[]'::jsonb)
 ) ORDER BY ord)
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(data#>'{docker,containers}')='array' THEN data#>'{docker,containers}' ELSE '[]'::jsonb END) WITH ORDINALITY AS containers(c,ord)
 WHERE c->>'state' IN ('running','restarting','exited','paused','created','dead')),'[]'::jsonb) AS containers
 FROM devices d CROSS JOIN LATERAL (
 SELECT device_id,data FROM telemetry_snapshots
 WHERE device_id=d.id AND `+notFutureDatedSQL+` AND data->'docker' IS NOT NULL AND data->'docker'<>'null'::jsonb
 ORDER BY timestamp DESC LIMIT 1) latest ORDER BY device_id`)

	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []FleetContainerProjection
	for rows.Next() {
		var proj FleetContainerProjection
		var containersJSON []byte
		if err := rows.Scan(&proj.DeviceID, &containersJSON); err != nil {
			return nil, err
		}
		if len(containersJSON) > 0 && string(containersJSON) != "null" {
			if err := json.Unmarshal(containersJSON, &proj.Containers); err != nil {
				return nil, err
			}
		}
		result = append(result, proj)
	}
	return result, rows.Err()
}
