package db

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PATCH-DASH-001 AD-008: the badge and the cooldown are chosen in SQL by mode,
// step and time. Skips unless RIOT_TEST_PG_URL names a test database.

// insertOSUpdate stores one os_update with the given mode ("" = no mode key),
// status and step, created at pgNow plus offset.
func (e *pgEnv) insertOSUpdate(id, device, mode, status, step string, offset time.Duration) {
	e.T.Helper()
	params := "{}"
	if mode != "" {
		params = fmt.Sprintf(`{"mode":%q}`, mode)
	}
	e.insertRaw(rawCommand{ID: id, DeviceID: device, Action: "os_update", Status: status, Params: params, CreatedAt: pgNow.Add(offset)})
	e.Exec(`UPDATE commands SET step=$2 WHERE id=$1`, id, step)
}

func TestBadgeRun_PD_AC069_FailedFullSurvivesNewMode(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	env.seedDevice("dev-2")
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)

	env.insertOSUpdate("f1", "dev-1", "full", "failed", "install_failed", -3*time.Hour)
	env.insertOSUpdate("n1", "dev-1", "security_only", "succeeded", "installed", -2*time.Hour)
	env.insertOSUpdate("n2", "dev-1", "selected", "succeeded", "installed", -time.Hour)
	env.insertOSUpdate("n3", "dev-1", "security_only", "failed", "install_failed", -time.Minute)

	got, err := repo.LatestFinishedOSUpdates(ctx)
	require.NoError(t, err)
	require.Contains(t, got, "dev-1")
	assert.Equal(t, "f1", got["dev-1"].ID, "[AC-069] the failed full run is still the badge's run after newer runs of the new modes")
	assert.Equal(t, "failed", got["dev-1"].Status)

	env.insertOSUpdate("m1", "dev-2", "", "failed", "", -2*time.Hour)
	env.insertOSUpdate("m2", "dev-2", "selected", "succeeded", "installed", -time.Hour)
	got, err = repo.LatestFinishedOSUpdates(ctx)
	require.NoError(t, err)
	assert.Equal(t, "m1", got["dev-2"].ID, "[AC-069] a run without a mode key is a full run")
}

func TestBadgeRun_PD_AC069_FullSecurityAndRepairStillReplaceEachOther(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)

	env.insertOSUpdate("a", "dev-1", "full", "failed", "", -4*time.Hour)
	env.insertOSUpdate("b", "dev-1", "security", "succeeded", "", -3*time.Hour)
	got, err := repo.LatestFinishedOSUpdates(ctx)
	require.NoError(t, err)
	assert.Equal(t, "b", got["dev-1"].ID, "[AC-069] the old security mode runs the same steps as full and clears the failure")

	env.insertOSUpdate("c", "dev-1", "repair", "failed", "", -2*time.Hour)
	env.insertOSUpdate("d", "dev-1", "full", "succeeded", "", -time.Hour)
	got, err = repo.LatestFinishedOSUpdates(ctx)
	require.NoError(t, err)
	assert.Equal(t, "d", got["dev-1"].ID, "[AC-069] a later full run is the newest, as before")
}

func TestCooldown_PD_AC069_NothingDoesNotCount(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)
	since := pgNow.Add(-time.Hour)

	harmless := []struct{ name, mode, status, step string }{
		{"nothing to do", "security_only", "succeeded", "nothing_to_do"},
		{"security left out, nothing installed", "security_only", "succeeded", "security_left_out"},
		{"refused", "security_only", "failed", "refused_busy"},
		{"refused, selected", "selected", "failed", "refused_invalid_selection"},
		{"download failed", "security_only", "failed", "download_failed"},
		{"cancelled", "selected", "cancelled", ""},
		{"expired", "security_only", "expired", ""},
	}
	for i, tc := range harmless {
		env.insertOSUpdate(fmt.Sprintf("h%d", i), "dev-1", tc.mode, tc.status, tc.step, -time.Duration(i+1)*time.Minute)
	}
	active, err := repo.OSUpdateCooldownActive(ctx, "dev-1", since)
	require.NoError(t, err)
	assert.False(t, active, "[AC-069] runs of the new modes that did nothing do not start the cooldown")

	for i, tc := range []struct{ name, mode, status, step string }{
		{"installed", "security_only", "succeeded", "installed"},
		{"installed, some left out", "security_only", "succeeded", "installed_left_out"},
		{"install failed", "security_only", "failed", "install_failed"},
		{"verify failed", "selected", "failed", "verify_failed"},
		{"selected installed", "selected", "succeeded", "installed"},
		{"full", "full", "succeeded", ""},
		{"full without a mode key", "", "succeeded", ""},
		{"security", "security", "failed", ""},
		{"repair", "repair", "succeeded", ""},
		{"full, nothing_to_do step reported", "full", "succeeded", "nothing_to_do"},
		{"full, download_failed step reported", "full", "failed", "download_failed"},
		{"full, refused step reported", "full", "failed", "refused_busy"},
		{"full, cancelled", "full", "cancelled", ""},
		{"full, expired", "full", "expired", ""},
		{"full, queued", "full", "queued", ""},
	} {
		t.Run("[AC-069] "+tc.name+" starts the cooldown", func(t *testing.T) {
			env.Exec(`DELETE FROM commands WHERE id LIKE 'c%'`)
			env.insertOSUpdate(fmt.Sprintf("c%d", i), "dev-1", tc.mode, tc.status, tc.step, -5*time.Minute)

			active, err := repo.OSUpdateCooldownActive(ctx, "dev-1", since)

			require.NoError(t, err)
			assert.True(t, active, "[AC-069] %s counts; no step an agent reports can take a full run out of the cooldown", tc.name)
		})
	}
}

func TestCooldown_PD_AC069_SixtyRefusedRowsDoNotHideFull(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)

	env.insertOSUpdate("full-run", "dev-1", "full", "succeeded", "", -30*time.Minute)
	for i := 0; i < 60; i++ {
		env.insertOSUpdate(fmt.Sprintf("r%02d", i), "dev-1", "security_only", "failed", "refused_busy", -time.Duration(i+1)*time.Second)
	}

	active, err := repo.OSUpdateCooldownActive(ctx, "dev-1", pgNow.Add(-time.Hour))
	require.NoError(t, err)
	assert.True(t, active, "[AC-069] the earlier full run still holds the cooldown after 60 newer refused rows")

	active, err = repo.OSUpdateCooldownActive(ctx, "dev-1", pgNow.Add(-10*time.Minute))
	require.NoError(t, err)
	assert.False(t, active, "[AC-069] control: with the full run outside the window, only refused rows are left and they do not count")
}

func TestCooldown_PD_AC069_SelectsByDeviceActionAndTime(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	env.seedDevice("dev-2")
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)
	since := pgNow.Add(-time.Hour)

	env.insertRaw(rawCommand{ID: "other-action", DeviceID: "dev-1", Action: "reboot", Status: "succeeded", CreatedAt: pgNow.Add(-time.Minute)})
	env.insertOSUpdate("other-device", "dev-2", "full", "succeeded", "", -time.Minute)
	env.insertOSUpdate("too-old", "dev-1", "full", "succeeded", "", -61*time.Minute)
	env.insertOSUpdate("at-boundary", "dev-1", "full", "succeeded", "", -time.Hour)
	active, err := repo.OSUpdateCooldownActive(ctx, "dev-1", since)
	require.NoError(t, err)
	assert.False(t, active, "[AC-069] another action, another device, an older run and a run exactly at the boundary do not count")

	env.insertOSUpdate("inside", "dev-1", "full", "succeeded", "", -59*time.Minute)
	active, err = repo.OSUpdateCooldownActive(ctx, "dev-1", since)
	require.NoError(t, err)
	assert.True(t, active, "[AC-069] a run one minute inside the window counts")
}
