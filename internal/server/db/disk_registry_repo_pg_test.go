package db

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PostgreSQL-gated tests of migration 000038 and DiskRegistryRepo
// (DISK-HEALTH-001). They skip unless RIOT_TEST_PG_URL names a test database.

const (
	diskRegistryMigration = 38
	previousMigration     = 37
	pgTestTimeout         = 20 * time.Second
)

func (e *pgEnv) diskRegistryRepo() *DiskRegistryRepo {
	e.T.Helper()
	return &DiskRegistryRepo{db: &DB{Pool: e.Pool}}
}

func (e *pgEnv) ruleCount(metric string) int {
	e.T.Helper()
	return e.scalarInt(`SELECT count(*) FROM alert_rules WHERE metric=$1`, metric)
}

func (e *pgEnv) seedRule(name, metric string) {
	e.T.Helper()
	e.Exec(`INSERT INTO alert_rules (name, metric, operator, threshold, severity, cooldown_seconds, notify, template_id)
	        VALUES ($1, $2, '==', 1, 'warning', 60, false, '')`, name, metric)
}

func registryWrite(serial string, at time.Time) models.DiskDriveRegistryEntry {
	return models.DiskDriveRegistryEntry{
		Serial: serial, Model: "WDC", LastName: "sda",
		FirstSeenAt: at, LastSeenAt: at,
	}
}

func int64Ref(v int64) *int64 { return &v }

func TestDISKHEALTH001_AC013_MigrationAddsDefaultRulesOnExistingInstall(t *testing.T) {
	env := newPGEnv(t, previousMigration)
	env.seedRule("Container Died", "container_died")

	require.NoError(t, env.Mig.Migrate(diskRegistryMigration), "migrate up")

	for _, metric := range []string{"disk_smart_health", "disk_bad_sectors", "disk_missing"} {
		assert.Equal(t, 1, env.ruleCount(metric), "migration must add exactly one %s rule", metric)
	}
	var severity string
	var cooldown int
	var notify, enabled bool
	require.NoError(t, env.Pool.QueryRow(context.Background(),
		`SELECT severity, cooldown_seconds, notify, enabled FROM alert_rules WHERE metric='disk_missing'`).
		Scan(&severity, &cooldown, &notify, &enabled))
	assert.Equal(t, "critical", severity, "disk_missing default severity")
	assert.Equal(t, 86400, cooldown, "disk_missing default cooldown")
	assert.True(t, notify && enabled, "default rules are enabled and notify")
}

func TestDISKHEALTH001_AC013_MigrationDoesNotDuplicateExistingMetric(t *testing.T) {
	env := newPGEnv(t, previousMigration)
	env.seedRule("My missing rule", "disk_missing")

	require.NoError(t, env.Mig.Migrate(diskRegistryMigration), "migrate up")

	assert.Equal(t, 1, env.ruleCount("disk_missing"), "an existing disk_missing rule must not be duplicated")
	assert.Equal(t, 1, env.scalarInt(`SELECT count(*) FROM alert_rules WHERE name='My missing rule'`), "the operator's rule is untouched")
	assert.Equal(t, 1, env.ruleCount("disk_smart_health"), "the other defaults are still added")
	assert.Equal(t, 1, env.ruleCount("disk_bad_sectors"), "the other defaults are still added")
}

func TestDISKHEALTH001_AC013_MigrationLeavesFreshInstallRulesForTheSeed(t *testing.T) {
	env := newPGEnv(t, 0)

	assert.Equal(t, 0, env.scalarInt(`SELECT count(*) FROM alert_rules`),
		"a fresh install must reach the server with no rules so seedDefaultAlertRules seeds all defaults")
}

func TestDISKHEALTH001_AC013_DownDropsTableAndKeepsEveryRule(t *testing.T) {
	env := newPGEnv(t, previousMigration)
	env.seedRule("Container Died", "container_died")
	require.NoError(t, env.Mig.Migrate(diskRegistryMigration))
	env.Exec(`UPDATE alert_rules SET name='Operator renamed' WHERE metric='disk_missing'`)
	rulesBefore := env.scalarInt(`SELECT count(*) FROM alert_rules`)

	require.NoError(t, env.Mig.Migrate(previousMigration), "migrate down")

	assert.Equal(t, 0, env.scalarInt(`SELECT count(*) FROM information_schema.tables WHERE table_schema=$1 AND table_name='disk_drive_registry'`, env.Schema),
		"down must drop the registry table")
	assert.Equal(t, rulesBefore, env.scalarInt(`SELECT count(*) FROM alert_rules`), "down must leave every alert rule in place")
	assert.Equal(t, 1, env.scalarInt(`SELECT count(*) FROM alert_rules WHERE name='Operator renamed'`), "an edited default survives down")

	require.NoError(t, env.Mig.Migrate(diskRegistryMigration), "up again after down")
	assert.Equal(t, 1, env.ruleCount("disk_missing"), "up after down adds no duplicate rule")
}

func TestDISKHEALTH001_Repo_ApplyUpsertsAndNeverWritesLabel(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	repo := env.diskRegistryRepo()
	ctx := withDeadline(t, pgTestTimeout)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

	require.NoError(t, repo.Apply(ctx, "dev-a", []models.DiskDriveRegistryEntry{registryWrite("S1", at), registryWrite("S2", at)}))
	entries, err := repo.ListByDevice(ctx, "dev-a")
	require.NoError(t, err)
	require.Len(t, entries, 2, "both drives registered")
	assert.Nil(t, entries[0].BadSectors, "no SMART reading yet: baseline is NULL")

	require.NoError(t, repo.SetLabel(ctx, "dev-a", entries[0].ID, "parity"))

	later := at.Add(time.Minute)
	update := registryWrite("S1", at)
	update.Model, update.LastName, update.LastSeenAt = "NEWMODEL", "sdc", later
	update.BadSectors = int64Ref(5)
	update.MissingSince = &later
	update.MissingAlerted = true
	update.MissingNotifiedAt = &later
	update.SmartNotifiedAt = &later
	require.NoError(t, repo.Apply(ctx, "dev-a", []models.DiskDriveRegistryEntry{update}))

	got, err := repo.GetByID(ctx, "dev-a", entries[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "parity", got.Label, "Apply must never overwrite the operator label")
	assert.Equal(t, "NEWMODEL", got.Model)
	assert.Equal(t, "sdc", got.LastName)
	require.NotNil(t, got.BadSectors)
	assert.Equal(t, int64(5), *got.BadSectors)
	assert.True(t, got.MissingAlerted)
	require.NotNil(t, got.MissingSince)
	assert.True(t, got.MissingSince.Equal(later), "missing_since stored")
	assert.True(t, got.FirstSeenAt.Equal(at), "first_seen_at is kept on conflict")
	require.NotNil(t, got.MissingNotifiedAt)
	require.NotNil(t, got.SmartNotifiedAt)
}

func TestDISKHEALTH001_Repo_AddressingByIDIsScopedToTheDevice(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	env.seedDevice("dev-b")
	repo := env.diskRegistryRepo()
	ctx := withDeadline(t, pgTestTimeout)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Apply(ctx, "dev-b", []models.DiskDriveRegistryEntry{registryWrite("SB", at)}))
	b, err := repo.ListByDevice(ctx, "dev-b")
	require.NoError(t, err)
	require.Len(t, b, 1)

	assert.ErrorIs(t, repo.SetLabel(ctx, "dev-a", b[0].ID, "stolen"), ErrNotFound, "SetLabel through another device must be not found")
	assert.ErrorIs(t, repo.Delete(ctx, "dev-a", b[0].ID), ErrNotFound, "Delete through another device must be not found")
	_, err = repo.GetByID(ctx, "dev-a", b[0].ID)
	assert.ErrorIs(t, err, ErrNotFound, "GetByID through another device must be not found")
	assert.ErrorIs(t, repo.Delete(ctx, "dev-b", b[0].ID+1000), ErrNotFound, "unknown id must be not found")

	still, err := repo.GetByID(ctx, "dev-b", b[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "", still.Label, "the other device's row is untouched")
}

func TestDISKHEALTH001_AC012_Repo_ForgetThenReRegister(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	repo := env.diskRegistryRepo()
	ctx := withDeadline(t, pgTestTimeout)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Apply(ctx, "dev-a", []models.DiskDriveRegistryEntry{registryWrite("S1", at)}))
	entries, err := repo.ListByDevice(ctx, "dev-a")
	require.NoError(t, err)
	require.NoError(t, repo.SetLabel(ctx, "dev-a", entries[0].ID, "d3"))

	require.NoError(t, repo.Delete(ctx, "dev-a", entries[0].ID))
	require.NoError(t, repo.Apply(ctx, "dev-a", []models.DiskDriveRegistryEntry{registryWrite("S1", at.Add(time.Hour))}))

	again, err := repo.ListByDevice(ctx, "dev-a")
	require.NoError(t, err)
	require.Len(t, again, 1, "a forgotten drive registers afresh")
	assert.Equal(t, "", again[0].Label, "the fresh registration has no label")
	assert.NotEqual(t, entries[0].ID, again[0].ID, "a new row, not the old one")
}

func TestDISKHEALTH001_FR007_Repo_DeviceDeleteCascades(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	repo := env.diskRegistryRepo()
	ctx := withDeadline(t, pgTestTimeout)
	require.NoError(t, repo.Apply(ctx, "dev-a", []models.DiskDriveRegistryEntry{registryWrite("S1", time.Now().UTC())}))

	env.Exec(`DELETE FROM devices WHERE id='dev-a'`)

	assert.Equal(t, 0, env.scalarInt(`SELECT count(*) FROM disk_drive_registry`), "FR-007: deleting the device deletes its registry")
}
