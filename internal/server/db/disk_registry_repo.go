package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// ErrNotFound is returned by repositories when a row addressed by id does not
// exist, or does not belong to the device it was addressed through.
var ErrNotFound = errors.New("not found")

const diskRegistryColumns = `id, device_id, serial, label, model, last_name, bad_sectors,
	first_seen_at, last_seen_at, missing_since, missing_alerted, missing_notified_at, smart_notified_at`

// DiskRegistryRepo persists the per-device drive registry (DISK-HEALTH-001).
// Every statement is parameterised, and every statement that addresses a row by
// id also pins device_id, so one device's URL can never reach another device's
// row (security review C-8).
type DiskRegistryRepo struct {
	db *DB
}

func NewDiskRegistryRepo(db *DB) *DiskRegistryRepo {
	return &DiskRegistryRepo{db: db}
}

// ListByDevice returns the device's entries, oldest first.
func (r *DiskRegistryRepo) ListByDevice(ctx context.Context, deviceID string) ([]models.DiskDriveRegistryEntry, error) {
	rows, err := r.db.Pool.Query(ctx,
		`SELECT `+diskRegistryColumns+` FROM disk_drive_registry WHERE device_id=$1 ORDER BY id`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []models.DiskDriveRegistryEntry{}
	for rows.Next() {
		entry, err := scanDiskRegistryEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// GetByID returns one entry of the device, or ErrNotFound.
func (r *DiskRegistryRepo) GetByID(ctx context.Context, deviceID string, id int64) (*models.DiskDriveRegistryEntry, error) {
	row := r.db.Pool.QueryRow(ctx,
		`SELECT `+diskRegistryColumns+` FROM disk_drive_registry WHERE device_id=$1 AND id=$2`, deviceID, id)
	entry, err := scanDiskRegistryEntry(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

// Apply upserts the telemetry-maintained state of every entry in one
// transaction and one round trip. It never writes label: the operator owns it.
func (r *DiskRegistryRepo) Apply(ctx context.Context, deviceID string, writes []models.DiskDriveRegistryEntry) error {
	if len(writes) == 0 {
		return nil
	}
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			slog.Warn("disk registry apply rollback failed", "error", rbErr.Error())
		}
	}()

	batch := &pgx.Batch{}
	for _, w := range writes {
		batch.Queue(upsertDiskRegistrySQL,
			deviceID, w.Serial, w.Model, w.LastName, w.BadSectors, w.FirstSeenAt, w.LastSeenAt,
			w.MissingSince, w.MissingAlerted, w.MissingNotifiedAt, w.SmartNotifiedAt)
	}
	results := tx.SendBatch(ctx, batch)
	for range writes {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("upsert drive: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("close batch: %w", err)
	}
	return tx.Commit(ctx)
}

const upsertDiskRegistrySQL = `
INSERT INTO disk_drive_registry
    (device_id, serial, model, last_name, bad_sectors, first_seen_at, last_seen_at,
     missing_since, missing_alerted, missing_notified_at, smart_notified_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (device_id, serial) DO UPDATE SET
    model = EXCLUDED.model,
    last_name = EXCLUDED.last_name,
    bad_sectors = EXCLUDED.bad_sectors,
    last_seen_at = EXCLUDED.last_seen_at,
    missing_since = EXCLUDED.missing_since,
    missing_alerted = EXCLUDED.missing_alerted,
    missing_notified_at = EXCLUDED.missing_notified_at,
    smart_notified_at = EXCLUDED.smart_notified_at`

// SetLabel sets (or, with an empty label, clears) the operator label of one
// entry of the device. ErrNotFound when no such row exists for the device.
func (r *DiskRegistryRepo) SetLabel(ctx context.Context, deviceID string, id int64, label string) error {
	tag, err := r.db.Pool.Exec(ctx,
		`UPDATE disk_drive_registry SET label=$3 WHERE device_id=$1 AND id=$2`, deviceID, id, label)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete forgets one entry of the device. ErrNotFound when no such row exists
// for the device.
func (r *DiskRegistryRepo) Delete(ctx context.Context, deviceID string, id int64) error {
	tag, err := r.db.Pool.Exec(ctx,
		`DELETE FROM disk_drive_registry WHERE device_id=$1 AND id=$2`, deviceID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func scanDiskRegistryEntry(row pgx.Row) (models.DiskDriveRegistryEntry, error) {
	var e models.DiskDriveRegistryEntry
	err := row.Scan(&e.ID, &e.DeviceID, &e.Serial, &e.Label, &e.Model, &e.LastName, &e.BadSectors,
		&e.FirstSeenAt, &e.LastSeenAt, &e.MissingSince, &e.MissingAlerted, &e.MissingNotifiedAt, &e.SmartNotifiedAt)
	return e, err
}
