package db_test

import (
	"context"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// GetByID, Update and Delete of a device probe are scoped to the device that
// owns it: naming another device returns ErrDeviceProbeNotFound and leaves the
// probe untouched.
func TestDeviceProbeRepo_PG_ScopedToOwningDevice(t *testing.T) {
	pool := newParityPool(t)
	ctx := context.Background()
	repo := db.NewDeviceProbeRepo(&db.DB{Pool: pool})
	for _, id := range []string{"dev-a", "dev-b"} {
		_, err := pool.Exec(ctx, `INSERT INTO devices (id, short_id, hostname) VALUES ($1, $1, 'h')`, id)
		require.NoError(t, err)
	}
	probe := &models.DeviceProbe{DeviceID: "dev-a", Name: "disk", Type: "shell", Enabled: true,
		Config: map[string]interface{}{}, Assertions: []models.ProbeAssertion{}, IntervalSeconds: 60, TimeoutSeconds: 10}
	require.NoError(t, repo.Create(ctx, probe))

	_, err := repo.GetByID(ctx, "dev-b", probe.ID)
	assert.ErrorIs(t, err, db.ErrDeviceProbeNotFound)

	foreign := *probe
	foreign.DeviceID = "dev-b"
	foreign.Name = "renamed"
	assert.ErrorIs(t, repo.Update(ctx, &foreign), db.ErrDeviceProbeNotFound)
	assert.ErrorIs(t, repo.Delete(ctx, "dev-b", probe.ID), db.ErrDeviceProbeNotFound)

	got, err := repo.GetByID(ctx, "dev-a", probe.ID)
	require.NoError(t, err)
	assert.Equal(t, "disk", got.Name, "another device's update must not change the probe")

	probe.Name = "disk-2"
	require.NoError(t, repo.Update(ctx, probe))
	require.NoError(t, repo.Delete(ctx, "dev-a", probe.ID))
	_, err = repo.GetByID(ctx, "dev-a", probe.ID)
	assert.ErrorIs(t, err, db.ErrDeviceProbeNotFound)
}
