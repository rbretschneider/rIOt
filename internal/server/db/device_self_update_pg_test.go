package db

import (
	"context"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PostgreSQL-gated (RIOT_TEST_PG_URL), like the other *_pg_test.go files.

func newDeviceForSelfUpdate(id, family, state, reason string) *models.Device {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	d := &models.Device{ID: id, ShortID: id[:8], Hostname: "host-" + id, Arch: "arm64", AgentVersion: "2.90.0",
		Status: models.DeviceStatusOnline, Tags: []string{}, CreatedAt: now, UpdatedAt: now,
		SelfUpdate: state, SelfUpdateReason: reason}
	d.OSFamily = family
	return d
}

func TestAC026_PG_CapabilityRoundTrip(t *testing.T) {
	e := newPGEnv(t, 0)
	repo := NewDeviceRepo(&DB{Pool: e.Pool})
	ctx := context.Background()

	d := newDeviceForSelfUpdate("aaaaaaaa-0000-4000-8000-000000000001", "", "no", "no_launcher")
	require.NoError(t, repo.Create(ctx, d))
	e.Exec(`UPDATE devices SET os_family='macos' WHERE id=$1`, d.ID)

	got, err := repo.GetByID(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, "no", got.SelfUpdate)
	assert.Equal(t, "no_launcher", got.SelfUpdateReason)
	assert.True(t, got.ManualUpdate, "GetByID computes the manual flag")
	assert.Equal(t, "no_launcher", got.ManualUpdateReason)

	got.SetSelfUpdate(&models.SelfUpdateReport{Supported: true})
	require.NoError(t, repo.Update(ctx, got))
	again, err := repo.GetByID(ctx, d.ID)
	require.NoError(t, err)
	assert.Equal(t, "yes", again.SelfUpdate, "Update overwrites the capability")
	assert.Equal(t, "", again.SelfUpdateReason)
	assert.False(t, again.ManualUpdate)
}

func TestAC026_PG_EveryScanSiteComputesTheFields(t *testing.T) {
	e := newPGEnv(t, 0)
	repo := NewDeviceRepo(&DB{Pool: e.Pool})
	ctx := context.Background()
	require.NoError(t, repo.Create(ctx, newDeviceForSelfUpdate("aaaaaaaa-0000-4000-8000-000000000002", "", "", "")))
	e.Exec(`UPDATE devices SET os_family='windows'`)

	list, err := repo.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].ManualUpdate, "List: windows agent that reported nothing is manual")
	assert.Equal(t, "", list[0].ManualUpdateReason)

	byVersion, err := repo.ListByVersion(ctx, "2.90.0")
	require.NoError(t, err)
	require.Len(t, byVersion, 1)
	assert.True(t, byVersion[0].ManualUpdate, "ListByVersion")
}

func TestAC026_PG_MigrationRejectsUnknownState(t *testing.T) {
	e := newPGEnv(t, 0)
	e.seedDevice("aaaaaaaa-0000-4000-8000-000000000003")
	_, err := e.Pool.Exec(context.Background(), `UPDATE devices SET self_update='maybe'`)
	assert.Error(t, err, "the CHECK allows only '', yes and no")
}

func TestAC026_PG_MigrationDownAndUp(t *testing.T) {
	e := newPGEnv(t, 0)
	require.NoError(t, e.Mig.Migrate(36), "down to 36 drops the columns")
	var n int
	require.NoError(t, e.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.columns WHERE table_schema=$1 AND table_name='devices' AND column_name LIKE 'self_update%'`, e.Schema).Scan(&n))
	assert.Equal(t, 0, n)
	require.NoError(t, e.Mig.Up(), "up again")
}

func TestAC027_PG_AgentVersionSummaryManualMatchesTheGoRule(t *testing.T) {
	e := newPGEnv(t, 0)
	repo := NewDeviceRepo(&DB{Pool: e.Pool})
	ctx := context.Background()
	families := []string{"", "linux", "macos", "windows"}
	states := []string{"", "yes", "no"}
	want, i := 0, 0
	for _, f := range families {
		for _, s := range states {
			i++
			id := "bbbbbbbb-0000-4000-8000-0000000000" + string(rune('0'+i/10)) + string(rune('0'+i%10))
			require.NoError(t, repo.Create(ctx, newDeviceForSelfUpdate(id, "", s, "")))
			e.Exec(`UPDATE devices SET os_family=$2 WHERE id=$1`, id, f)
			if models.ManualUpdate(s, f) {
				want++
			}
		}
	}

	sums, err := repo.AgentVersionSummary(ctx)
	require.NoError(t, err)
	require.Len(t, sums, 1)
	assert.Equal(t, 12, sums[0].Count)
	assert.Equal(t, want, sums[0].Manual, "the SQL condition and models.ManualUpdate must agree")
}
