package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PostgreSQL-gated (RIOT_TEST_PG_URL): migration 000036 and UpdateOS.
func TestDeviceOS_PG_DEVICE_OS_001_MigrationAndUpdate(t *testing.T) {
	env := newPGEnv(t, 0)
	repo := &DeviceRepo{db: &DB{Pool: env.Pool}}
	ctx := withDeadline(t, 20*time.Second)
	env.seedDevice("dev-1")

	d, err := repo.GetByID(ctx, "dev-1")
	require.NoError(t, err)
	assert.Empty(t, d.OSFamily, "an existing device starts without an OS")

	require.NoError(t, repo.UpdateOS(ctx, "dev-1", "linux", "debian 13.8"))
	env.Exec(`UPDATE devices SET updated_at='2020-01-01' WHERE id='dev-1'`)
	require.NoError(t, repo.UpdateOS(ctx, "dev-1", "linux", "debian 13.8"))

	list, err := repo.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "linux", list[0].OSFamily)
	assert.Equal(t, "debian 13.8", list[0].OSName)
	assert.Less(t, list[0].UpdatedAt.Year(), 2021, "an unchanged OS writes no row")

	d, err = repo.GetByID(ctx, "dev-1")
	require.NoError(t, err)
	d.Hostname = "renamed"
	require.NoError(t, repo.Update(ctx, d))
	d, err = repo.GetByID(ctx, "dev-1")
	require.NoError(t, err)
	assert.Equal(t, "linux", d.OSFamily, "a re-registration keeps the OS")

	require.NoError(t, env.Mig.Migrate(35), "down")
	require.NoError(t, env.Mig.Up(), "up again")
	require.Equal(t, 1, env.scalarInt(`SELECT count(*) FROM devices WHERE hostname='renamed'`), "the device row survives down and up")
}
