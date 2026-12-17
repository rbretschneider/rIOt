package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6, second round). Covers AC-039 / ADD S6-04: a device with
// an old finished Check AND a newer unfinished one is limited as if the check ended now. The old one
// must not hide the new one.
func TestRecentUpdateCommands_PD_AC039_AnOpenCheckBesideAFinishedOneEndsNow(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "old", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-40 * time.Minute)})
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "old", pgNow.Add(-35*time.Minute))
	env.insertRaw(rawCommand{ID: "new", DeviceID: "dev-1", Action: "os_check_updates", Status: "running", CreatedAt: pgNow.Add(-2 * time.Minute)})

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].CheckAt)
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow), "[AC-039] an unfinished check ends now; got %v", got["dev-1"].CheckAt)
}

// Covers AC-039: a check that ended 20 minutes ago and a newer one that ended 3 minutes ago: the newest end wins.
func TestRecentUpdateCommands_PD_AC039_TheNewestEndWins(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "a", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-30 * time.Minute)})
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "a", pgNow.Add(-20*time.Minute))
	env.insertRaw(rawCommand{ID: "b", DeviceID: "dev-1", Action: "os_check_updates", Status: "failed", CreatedAt: pgNow.Add(-8 * time.Minute)})
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "b", pgNow.Add(-3*time.Minute))
	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].CheckAt)
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow.Add(-3*time.Minute)), "got %v", got["dev-1"].CheckAt)
}

// Covers AC-039: the adopted test AFinishedCheckCountsFromItsEnd inserts a row with the status "success", which
// is not a status of the system ("succeeded" is), so it reads as an unfinished check and passes without
// ever looking at finished_at. This is the same scenario with a real status: ended 2 minutes ago, 12 minutes old.
func TestRecentUpdateCommands_PD_AC039_AFinishedCheckCountsFromItsEndRealStatus(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "q1", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-12 * time.Minute)})
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "q1", pgNow.Add(-2*time.Minute))
	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].CheckAt)
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow.Add(-2*time.Minute)), "[AC-039] counts from finished_at, got %v", got["dev-1"].CheckAt)
}
