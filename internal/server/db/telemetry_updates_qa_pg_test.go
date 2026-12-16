package db

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Added by QA Engineer: PATCH-DASH-001 slice 4. PostgreSQL-gated
// (RIOT_TEST_PG_URL). Gaps found by mutation checks and probing of the fleet
// updates query and the recent update commands query.

// Covers AC-006: a Docker section from a future-dated snapshot never becomes the
// containers of a host. The guard on the updates section was tested; the one on
// the Docker section was not.
func TestFleetUpdateInputs_PD_AC006_QA_FutureDatedDockerSectionIsIgnored(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-d")
	env.Exec(`UPDATE devices SET docker_available=true WHERE id='dev-d'`)
	env.seedSnapshot("dev-d", 2*time.Hour, map[string]interface{}{"docker": map[string]interface{}{"containers": []interface{}{
		map[string]interface{}{"id": "1", "name": "/real", "state": "running", "update_status": "update_available"}}}})
	env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data) VALUES ('dev-d', NOW() + interval '2 hours', $1)`,
		mustMarshal(t, map[string]interface{}{"docker": map[string]interface{}{"containers": []interface{}{}}}))

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Len(t, got[0].Containers.Outdated, 1, "[AC-006] a future-dated empty Docker section must not hide a real outdated container")
	assert.Equal(t, "/real", got[0].Containers.Outdated[0].Name)
}

// Covers AC-007/AC-012: a snapshot whose updates key is not an object (null, a
// string, a list) is not a report. It is skipped like a trimmed one, so it can
// neither read as "Not supported" (empty package manager) nor hide the last real
// report.
func TestFleetUpdateInputs_PD_AC007_QA_NonObjectUpdatesKeyFallsBack(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-odd")
	env.seedSnapshot("dev-odd", 3*time.Hour, updatesSection(5, 1))
	env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data) VALUES
		('dev-odd', NOW() - interval '2 minutes', '{"updates": null}'),
		('dev-odd', NOW() - interval '90 seconds', '{"updates": "none"}'),
		('dev-odd', NOW() - interval '1 minute', '{"updates": []}')`)

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].Updates, "[AC-007] the last real report is still found")
	assert.Equal(t, "apt", got[0].Updates.PackageManager, "[AC-072] and no empty section is read in its place")
	assert.Equal(t, 5, got[0].Updates.PendingUpdates)
}

// Covers AC-073: a cancelled or expired command never ran to a result, so it
// cannot take a failed run out of view. "Repair package state" stays offered.
func TestRecentUpdateCommands_PD_AC073_QA_CancelledAndExpiredRunsDoNotHideAFailure(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertOSUpdate("a1", "dev-1", "full", "failed", "install_failed", -3*time.Hour)
	env.insertOSUpdate("a2", "dev-1", "full", "cancelled", "", -2*time.Hour)
	env.insertOSUpdate("a3", "dev-1", "security", "expired", "", -time.Hour)

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow.Add(-10*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].Run)
	assert.Equal(t, "failed", got["dev-1"].Run.Status, "[AC-073] a later cancelled or expired run is not an outcome")
	assert.Equal(t, "install_failed", got["dev-1"].Run.Step)
}

// Covers AC-039: with two checks in the window the newest decides the wait.
func TestRecentUpdateCommands_PD_AC039_QA_NewestCheckInTheWindowWins(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	env.insertRaw(rawCommand{ID: "k1", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-8 * time.Minute)})
	env.insertRaw(rawCommand{ID: "k2", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-2 * time.Minute)})

	got, err := env.repo().RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow.Add(-10*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].CheckAt)
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow.Add(-2*time.Minute)), "[AC-039] the wait counts from the newest check")
}

// Covers AC-019: device IDs that are hostile text are bound as parameters. None
// finds a device, none changes the answer for the others, and the error for an
// ID that PostgreSQL cannot store (a NUL byte) is an error of the call, not a
// panic.
func TestFleetUpdateInputs_PD_AC019_QA_HostileDeviceIdsAreParameters(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	env.seedSnapshot("dev-a", time.Minute, updatesSection(1, 0))
	repo := env.telemetryRepo()
	for _, id := range []string{"x' OR '1'='1", "dev-a'; DROP TABLE devices; --", "dev-A", "dev-a ", "%", "_ev-a", strings.Repeat("a", 100000), "‮dev-a"} {
		got, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), id)
		require.NoError(t, err, "id %.20q", id)
		assert.Empty(t, got, "[AC-019] %.20q is not a device", id)
	}
	_, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "dev-a\x00")
	assert.Error(t, err, "a NUL byte cannot be stored: the call fails, the handler answers 500 without the text")

	all, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	assert.Len(t, all, 1, "[AC-019] the devices table is intact")
}

// Covers AC-056/AC-017: a deadline that is already over ends the call at once
// with the context error, and the pool is usable afterwards, so the 5 s request
// timeout cannot pile up connections.
func TestFleetUpdateInputs_PD_AC056_QA_ExpiredDeadlineFailsFastAndLeavesThePoolUsable(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	repo := env.telemetryRepo()
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	start := time.Now()
	_, err := repo.GetFleetUpdateInputs(ctx, "")
	require.Error(t, err, "[AC-056] an expired deadline is an error, never a partial answer")
	assert.Less(t, time.Since(start), 2*time.Second)

	got, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err, "[AC-056] the pool still works")
	assert.Len(t, got, 1)

	_, cmdErr := env.repo().RecentUpdateCommands(ctx, pgNow)
	assert.Error(t, cmdErr, "[AC-056] the same for the command query")
}

// Covers AC-007/AC-072: a host whose os_family is empty (a device that registered
// before DEVICE-OS-001, or whose agent does not report it) is still looked at in
// the query; its state is then decided by the package manager of the report.
func TestFleetUpdateInputs_PD_AC072_QA_EmptyOsFamilyStillReadsItsReport(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-empty")
	env.seedSnapshot("dev-empty", time.Minute, updatesSection(2, 1))
	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "", got[0].OSFamily)
	require.NotNil(t, got[0].Updates, "[AC-072] an empty os_family must not hide the report")
	assert.Equal(t, 2, got[0].Updates.PendingUpdates)
}

// Covers AC-011: the cut is made by the database, not only afterwards in Go. The
// raw projection column is read before the Go decoder (which cuts again) sees it,
// so a missing LIMIT or left() in the SQL is caught here and not hidden by the
// second cut. This is what bounds the bytes that leave PostgreSQL.
func TestFleetUpdateInputs_PD_AC011_QA_ProjectionIsCutBeforeItLeavesTheDatabase(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-big")
	long := strings.Repeat("x", 5000)
	rows := make([]map[string]interface{}, 3000)
	for i := range rows {
		rows[i] = map[string]interface{}{"name": long, "current_ver": long, "new_ver": long, "source": long, "security": "yes", "class": long}
	}
	held := make([]string, 3000)
	for i := range held {
		held[i] = long
	}
	env.seedSnapshot("dev-big", time.Minute, map[string]interface{}{"updates": map[string]interface{}{
		"package_manager": long, "lists_freshness": long, "platform": long, "pending_updates": 3000,
		"updates": rows, "held_packages": held, "other_holds": map[string]interface{}{"status": long, "total": 3000, "packages": held},
		"release_upgrade": map[string]interface{}{"status": long, "name": long},
	}})

	// The statement lists its columns by position; read them all.
	var raw, outdated []byte
	var id, host, status, family, name, agent string
	var auto bool
	var ts *time.Time
	var total, unchecked *int
	require.NoError(t, env.Pool.QueryRow(withDeadline(t, 30*time.Second), fleetUpdateInputsSQL, "").Scan(&id, &host, &status, &family, &name, &agent, &auto, &ts, &raw, &outdated, &total, &unchecked))
	var doc struct {
		PackageManager string                   `json:"package_manager"`
		Freshness      string                   `json:"lists_freshness"`
		Platform       string                   `json:"platform"`
		Updates        []map[string]interface{} `json:"updates"`
		Held           []string                 `json:"held_packages"`
		OtherHolds     struct {
			Status   string   `json:"status"`
			Packages []string `json:"packages"`
		} `json:"other_holds"`
		Release struct {
			Status string `json:"status"`
			Name   string `json:"name"`
		} `json:"release_upgrade"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Len(t, doc.Updates, 1000, "[AC-011] 1,000 package rows leave the database, not 3,000")
	for _, key := range []string{"name", "current_ver", "new_ver", "source"} {
		assert.LessOrEqual(t, len(doc.Updates[0][key].(string)), 128, "[AC-011] %s cut to 128 in SQL", key)
	}
	assert.LessOrEqual(t, len(doc.Updates[0]["class"].(string)), 16, "[AC-011] class cut in SQL")
	assert.Len(t, doc.Held, 1000, "[AC-011] held names")
	assert.Len(t, doc.OtherHolds.Packages, 1000, "[AC-011] other holds")
	assert.LessOrEqual(t, len(doc.Held[0]), 128)
	assert.LessOrEqual(t, len(doc.PackageManager), 32)
	assert.LessOrEqual(t, len(doc.Freshness), 16)
	assert.LessOrEqual(t, len(doc.Platform), 32)
	assert.LessOrEqual(t, len(doc.OtherHolds.Status), 16)
	assert.LessOrEqual(t, len(doc.Release.Status), 16)
	assert.LessOrEqual(t, len(doc.Release.Name), 128)
	assert.Less(t, len(raw), 1500*1024, "[AC-011] one host's projection is at most about 1.5 MB")
}
