package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PostgreSQL-gated (RIOT_TEST_PG_URL): the fleet updates query and the recent
// update commands query (PATCH-DASH-001 AD-009).

func (e *pgEnv) telemetryRepo() *TelemetryRepo {
	e.T.Helper()
	return &TelemetryRepo{db: &DB{Pool: e.Pool}}
}

// seedSnapshot stores one snapshot of the device, at ago before now, with the
// given top-level sections.
func (e *pgEnv) seedSnapshot(device string, ago time.Duration, sections map[string]interface{}) {
	e.T.Helper()
	raw, err := json.Marshal(sections)
	require.NoError(e.T, err)
	e.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data) VALUES ($1, NOW() - $2::interval, $3)`,
		device, fmt.Sprintf("%d seconds", int(ago.Seconds())), raw)
}

func updatesSection(pending, security int, rows ...models.PendingUpdate) map[string]interface{} {
	checked := time.Now().UTC().Add(-time.Hour)
	return map[string]interface{}{"updates": models.UpdateInfo{
		PackageManager: "apt", ListsFreshness: models.ListsFresh, LastCheckTime: &checked,
		PendingUpdates: pending, PendingSecurityCount: security, Updates: rows,
	}}
}

func TestFleetUpdateInputs_PD_AC012_ReturnsTheUpdatesSectionOfTheNewestSnapshot(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-a")
	env.Exec(`UPDATE devices SET os_family='linux', os_name='debian 13', agent_version='2.90.0', status='online', auto_patch=true WHERE id='dev-a'`)
	checked := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	actions := models.NewPatchActionList()
	allow := true
	report := models.UpdateInfo{
		PackageManager: "apt", ListsFreshness: models.ListsFresh, LastCheckTime: &checked, PendingUpdates: 2, PendingSecurityCount: 1,
		PendingKernelUpdate: true, RebootRequired: true, Platform: models.PlatformProxmoxVE, PatchActions: actions, AllowPatching: &allow,
		HeldPackages: []string{"nginx"}, OtherHolds: &models.OtherHolds{Status: "ok", Packages: []string{"curl"}, Total: 1},
		ReleaseUpgrade: &models.ReleaseUpgrade{Status: models.FactStatusAvailable, Name: "Debian 14"},
		ExtraUpdaters:  models.ExtraUpdaterList{{ID: "dietpi", Status: models.ExtraStatusUpdateAvailable, InstalledVersion: "9.0", AvailableVersion: "10.0", PendingCount: 1}},
		Updates: []models.PendingUpdate{
			{Name: "openssl", CurrentVer: "3.0.1", NewVer: "3.0.2", Source: "stable-security", Security: models.SecurityYes, IsSecurity: true, Class: ""},
			{Name: "linux-image", CurrentVer: "6.1", NewVer: "6.2", Source: "stable", Security: models.SecurityNo, Class: "kernel"},
		},
	}
	env.seedSnapshot("dev-a", time.Minute, map[string]interface{}{"updates": report})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	in := got[0]
	assert.Equal(t, "dev-a", in.DeviceID)
	assert.Equal(t, "linux", in.OSFamily, "[AC-012] os_family comes from the device row")
	assert.Equal(t, "debian 13", in.OSName)
	assert.Equal(t, "2.90.0", in.AgentVersion)
	assert.True(t, in.AutoPatch)
	require.NotNil(t, in.UpdatesAt, "[AC-012] the report time is the snapshot time")
	assert.WithinDuration(t, time.Now().Add(-time.Minute), *in.UpdatesAt, 30*time.Second)

	require.NotNil(t, in.Updates)
	u := in.Updates
	assert.Equal(t, "apt", u.PackageManager)
	assert.Equal(t, 2, u.PendingUpdates)
	assert.Equal(t, 1, u.PendingSecurityCount)
	assert.True(t, u.RebootRequired)
	assert.True(t, u.PendingKernelUpdate)
	assert.Equal(t, models.PlatformProxmoxVE, u.Platform)
	assert.Equal(t, models.ListsFresh, u.ListsFreshness)
	require.NotNil(t, u.LastCheckTime)
	assert.True(t, checked.Equal(*u.LastCheckTime), "[AC-005] the list time survives the projection exactly")
	require.NotNil(t, u.PatchActions, "[AC-010] an empty patch_actions list is not lost: it means the helper lacks the actions")
	assert.Empty(t, *u.PatchActions)
	require.NotNil(t, u.AllowPatching)
	assert.True(t, *u.AllowPatching)
	assert.Equal(t, []string{"nginx"}, u.HeldPackages)
	require.NotNil(t, u.OtherHolds)
	assert.Equal(t, []string{"curl"}, u.OtherHolds.Packages)
	require.NotNil(t, u.ReleaseUpgrade)
	assert.Equal(t, "Debian 14", u.ReleaseUpgrade.Name)
	require.Len(t, u.ExtraUpdaters, 1)
	assert.Equal(t, "dietpi", u.ExtraUpdaters[0].ID)
	require.Len(t, u.Updates, 2)
	assert.Equal(t, models.PendingUpdate{Name: "openssl", CurrentVer: "3.0.1", NewVer: "3.0.2", Source: "stable-security", Security: "yes", IsSecurity: true}, u.Updates[0], "[AC-001] row fields")
	assert.Equal(t, "kernel", u.Updates[1].Class)
}

func TestFleetUpdateInputs_PD_AC010_AbsentPatchActionsStaysAbsent(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-old")
	env.seedSnapshot("dev-old", time.Minute, map[string]interface{}{"updates": map[string]interface{}{"package_manager": "apt", "pending_updates": 30, "pending_security_count": 7}})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].Updates)
	assert.Nil(t, got[0].Updates.PatchActions, "[AC-010] an old agent sends no patch_actions: it must stay absent, never become an empty list")
	assert.Nil(t, got[0].Updates.LastCheckTime, "[AC-010] and no list time")
	assert.Equal(t, 30, got[0].Updates.PendingUpdates)
	assert.Equal(t, 7, got[0].Updates.PendingSecurityCount)
}

func TestFleetUpdateInputs_PD_AC007_DeviceWithoutASnapshotOrWithoutTheSection(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-none")
	env.seedDevice("dev-nosection")
	env.Exec(`UPDATE devices SET os_family='windows' WHERE id='dev-none'`)
	env.seedSnapshot("dev-nosection", time.Minute, map[string]interface{}{"system": map[string]interface{}{"hostname": "x"}})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 2, "[AC-007] a device with no data is still in the answer")
	for _, in := range got {
		assert.Nil(t, in.Updates, "[AC-007] %s has no updates section", in.DeviceID)
		assert.Nil(t, in.UpdatesAt, "[AC-007] %s has no report time", in.DeviceID)
	}
	assert.Equal(t, "windows", got[0].OSFamily, "[AC-072] the OS comes from the device row, with no snapshot at all")
}

func TestFleetUpdateInputs_PD_AC012_TrimmedNewestSnapshotFallsBackToTheLastOneWithTheSection(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-trim")
	env.seedSnapshot("dev-trim", 3*time.Hour, updatesSection(5, 1))
	env.seedSnapshot("dev-trim", time.Minute, map[string]interface{}{"trimmed": true, "dropped_sections": []string{"updates"}, "docker": map[string]interface{}{"containers": []interface{}{}}})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].Updates, "[AC-012] a snapshot trimmed by the storage quota must not hide the last known updates")
	assert.Equal(t, 5, got[0].Updates.PendingUpdates)
	assert.WithinDuration(t, time.Now().Add(-3*time.Hour), *got[0].UpdatesAt, 30*time.Second, "[AC-007] and its age is the age of the snapshot it came from")
}

func TestFleetUpdateInputs_PD_AC007_UnreadableReportHidesOnlyItsOwnHost(t *testing.T) {
	e := newPGEnv(t, 0)
	e.seedDevice("dev-bad")
	e.seedDevice("dev-good")
	e.seedSnapshot("dev-bad", time.Minute, map[string]interface{}{
		"updates": map[string]interface{}{"package_manager": "apt", "pending_updates": "many"},
	})
	e.seedSnapshot("dev-good", time.Minute, updatesSection(1, 0, models.PendingUpdate{Name: "curl", NewVer: "2"}))

	got, err := e.telemetryRepo().GetFleetUpdateInputs(context.Background(), "")

	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, in := range got {
		if in.DeviceID == "dev-bad" {
			assert.Nil(t, in.Updates, "an unreadable report is no report, never zero updates")
			assert.Nil(t, in.UpdatesAt)
			continue
		}
		require.NotNil(t, in.Updates)
		assert.Equal(t, 1, in.Updates.PendingUpdates)
	}
}

func TestFleetUpdateInputs_PD_AC012_LookbackIsBounded(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-deep")
	env.seedSnapshot("dev-deep", 5*time.Hour, updatesSection(9, 0))
	env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data)
		SELECT 'dev-deep', NOW() - make_interval(secs => g), '{"system":{}}'::jsonb FROM generate_series(1, 250) g`)

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Nil(t, got[0].Updates, "[AC-012] the lookback is the newest 200 snapshots, so a section older than that reads as no data (Can't tell)")
}

func TestFleetUpdateInputs_PD_AC006_FutureDatedSnapshotIsIgnored(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-future")
	env.seedSnapshot("dev-future", 2*time.Hour, updatesSection(3, 0))
	env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data) VALUES ('dev-future', NOW() + interval '2 hours', $1)`, mustMarshal(t, updatesSection(99, 0)))

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.NotNil(t, got[0].Updates)
	assert.Equal(t, 3, got[0].Updates.PendingUpdates, "[AC-006] a snapshot dated in the future never becomes the latest")
}

func mustMarshal(t *testing.T, v interface{}) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

func TestFleetUpdateInputs_PD_AC015_ContainersOnlyOutdatedAndUncheckedAreProjected(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-d")
	env.Exec(`UPDATE devices SET docker_available=true WHERE id='dev-d'`)
	ct := func(id, name, state, status string) map[string]interface{} {
		return map[string]interface{}{"id": id, "name": name, "image": "registry.example/" + name + ":1", "state": state, "update_status": status,
			"env": []string{"SECRET=must-not-transfer"}, "labels": map[string]string{"k": "must-not-transfer"}, "mounts": []string{"must-not-transfer"}}
	}
	env.seedSnapshot("dev-d", time.Minute, map[string]interface{}{"docker": map[string]interface{}{"available": true, "containers": []interface{}{
		ct("1", "/web", "running", "update_available"),
		ct("2", "/db", "running", "up_to_date"),
		ct("3", "/pinned", "running", "pinned"),
		ct("4", "/failed", "running", "check_failed"),
		ct("5", "/unknown", "running", ""),
		ct("6", "/stopped", "exited", ""),
		ct("7", "/api", "running", "update_available"),
	}}})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	c := got[0].Containers
	require.Len(t, c.Outdated, 2, "[AC-015] only update_available containers are items")
	assert.Equal(t, "/web", c.Outdated[0].Name)
	assert.Equal(t, "/api", c.Outdated[1].Name)
	assert.Equal(t, 2, c.OutdatedTotal, "[AC-015] the total counts all of them")
	assert.Equal(t, 2, c.Unchecked, "[AC-015] check_failed and empty status of running containers are stated as not checked; a stopped one is not")
	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "must-not-transfer", "[AC-015] no environment, label or mount leaves the database")
}

func TestFleetUpdateInputs_PD_AC015_HostWithDockerAndNoContainersReadsAsNone(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-d")
	env.Exec(`UPDATE devices SET docker_available=true WHERE id='dev-d'`)
	env.seedSnapshot("dev-d", 2*time.Hour, map[string]interface{}{"docker": map[string]interface{}{"containers": []interface{}{map[string]interface{}{"id": "1", "name": "old", "state": "running", "update_status": "update_available"}}}})
	env.seedSnapshot("dev-d", time.Minute, map[string]interface{}{"docker": map[string]interface{}{"available": true}})

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	assert.Empty(t, got[0].Containers.Outdated, "[AC-015] a newer Docker section with no containers means they are gone, not that the old list still holds")
	assert.Zero(t, got[0].Containers.OutdatedTotal)
}

func TestFleetUpdateInputs_PD_AC011_RowsAndTextsAreCutInSQL(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-big")
	env.Exec(`UPDATE devices SET docker_available=true WHERE id='dev-big'`)
	long := strings.Repeat("é", 400)
	rows := make([]models.PendingUpdate, 1500)
	for i := range rows {
		rows[i] = models.PendingUpdate{Name: fmt.Sprintf("%s%d", long, i), CurrentVer: long, NewVer: long, Source: long, Security: models.SecurityNo}
	}
	held := make([]string, 1500)
	for i := range held {
		held[i] = fmt.Sprintf("%s%d", long, i)
	}
	section := updatesSection(1500, 0, rows...)
	info := section["updates"].(models.UpdateInfo)
	info.HeldPackages = held
	section["updates"] = info
	containers := make([]interface{}, 300)
	for i := range containers {
		containers[i] = map[string]interface{}{"id": long, "name": long, "image": strings.Repeat("i", 2000), "state": "running", "update_status": "update_available"}
	}
	section["docker"] = map[string]interface{}{"containers": containers}
	env.seedSnapshot("dev-big", time.Minute, section)

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	u := got[0].Updates
	require.NotNil(t, u)
	assert.Len(t, u.Updates, 1000, "[AC-011] at most 1,000 package rows leave the database")
	assert.Len(t, u.HeldPackages, 1000, "[AC-011] at most 1,000 held names")
	assert.Equal(t, 1500, u.PendingUpdates, "[AC-011] the stored total is kept")
	for _, row := range u.Updates {
		assert.LessOrEqual(t, utf8.RuneCountInString(row.Name), 128, "[AC-011] name cut in SQL")
		assert.LessOrEqual(t, utf8.RuneCountInString(row.Source), 128, "[AC-011] source cut in SQL")
	}
	assert.LessOrEqual(t, utf8.RuneCountInString(u.HeldPackages[0]), 128, "[AC-011] held name cut in SQL")
	require.Len(t, got[0].Containers.Outdated, 200, "[AC-011] at most 200 outdated containers per host")
	assert.Equal(t, 300, got[0].Containers.OutdatedTotal, "[AC-011] the container total is still stated")
	assert.LessOrEqual(t, utf8.RuneCountInString(got[0].Containers.Outdated[0].Image), 512, "[AC-011] image cut in SQL")
}

func TestFleetUpdateInputs_PD_AC015_LargeUnneededSectionsDoNotTravel(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-heavy")
	section := updatesSection(1, 0, models.PendingUpdate{Name: "curl", NewVer: "2"})
	section["procs"] = map[string]interface{}{"blob": strings.Repeat("p", 2<<20)}
	section["logs"] = []string{strings.Repeat("l", 2<<20)}
	env.seedSnapshot("dev-heavy", time.Minute, section)

	got, err := env.telemetryRepo().GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	encoded, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Less(t, len(encoded), 4096, "[AC-015] only the allowlisted parts of two sections come back, whatever else the snapshot holds")
}

func TestFleetUpdateInputs_PD_AC012_DeviceFilterAndOrder(t *testing.T) {
	env := newPGEnv(t, 0)
	for _, h := range []struct{ id, host string }{{"dev-1", "Zulu"}, {"dev-2", "alpha"}, {"dev-3", "Bravo"}} {
		env.seedDevice(h.id)
		env.Exec(`UPDATE devices SET hostname=$2 WHERE id=$1`, h.id, h.host)
	}
	repo := env.telemetryRepo()
	all, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "")
	require.NoError(t, err)
	var order []string
	for _, in := range all {
		order = append(order, in.Hostname)
	}
	assert.Equal(t, []string{"alpha", "Bravo", "Zulu"}, order, "[AC-012] hosts are ordered by lower-case host name")

	one, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "dev-3")
	require.NoError(t, err)
	require.Len(t, one, 1)
	assert.Equal(t, "dev-3", one[0].DeviceID)

	none, err := repo.GetFleetUpdateInputs(withDeadline(t, 20*time.Second), "nope")
	require.NoError(t, err)
	assert.Empty(t, none, "[AC-012] an unknown device is an empty result, which the handler turns into 404")
}

// seedFleet stores 50 hosts of 200 pending packages each, with history behind
// each newest snapshot, so the lookup has rows to skip.
func (e *pgEnv) seedFleet(hosts, rowsPerHost, history int) {
	e.T.Helper()
	for i := 0; i < hosts; i++ {
		id := fmt.Sprintf("dev-%03d", i)
		e.seedDevice(id)
		pkgs := make([]models.PendingUpdate, rowsPerHost)
		for j := range pkgs {
			pkgs[j] = models.PendingUpdate{Name: fmt.Sprintf("package-%03d", j), CurrentVer: "1.0-1", NewVer: "1.0-2", Source: "stable-security", Security: models.SecurityYes, IsSecurity: true}
		}
		raw := mustMarshal(e.T, updatesSection(rowsPerHost, rowsPerHost, pkgs...))
		e.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data)
			SELECT $1, NOW() - make_interval(mins => g), $2::jsonb FROM generate_series(1, $3) g`, id, raw, history)
	}
}

func TestFleetUpdateInputs_PD_AC056_FiftyHostsOf200ItemsUnderOneSecond(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedFleet(50, 200, 40)
	repo := env.telemetryRepo()
	ctx := withDeadline(t, 60*time.Second)

	start := time.Now()
	got, err := repo.GetFleetUpdateInputs(ctx, "")
	elapsed := time.Since(start)
	require.NoError(t, err)
	require.Len(t, got, 50)
	for _, in := range got {
		require.NotNil(t, in.Updates)
		assert.Len(t, in.Updates.Updates, 200)
	}
	assert.Less(t, elapsed, time.Second, "[AC-056] the query for 50 hosts of 200 items must answer within 1 second (took %s)", elapsed)
	t.Logf("[AC-056] 50 hosts x 200 items, 40 snapshots each: %s", elapsed)
}

// explainNodes runs EXPLAIN ANALYZE of the fleet query and returns every plan
// node as a map, with its text form for the log.
func (e *pgEnv) explainNodes(ctx context.Context) ([]map[string]interface{}, string) {
	e.T.Helper()
	var raw []byte
	require.NoError(e.T, e.Pool.QueryRow(ctx,
		"EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF, FORMAT JSON) "+fleetUpdateInputsSQL, "").Scan(&raw))
	var doc []struct {
		Plan map[string]interface{} `json:"Plan"`
	}
	require.NoError(e.T, json.Unmarshal(raw, &doc))
	var nodes []map[string]interface{}
	var walk func(n map[string]interface{})
	walk = func(n map[string]interface{}) {
		nodes = append(nodes, n)
		if kids, ok := n["Plans"].([]interface{}); ok {
			for _, k := range kids {
				walk(k.(map[string]interface{}))
			}
		}
	}
	walk(doc[0].Plan)

	var lines []string
	rows, err := e.Pool.Query(ctx, "EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF) "+fleetUpdateInputsSQL, "")
	require.NoError(e.T, err)
	defer rows.Close()
	for rows.Next() {
		var line string
		require.NoError(e.T, rows.Scan(&line))
		lines = append(lines, line)
	}
	require.NoError(e.T, rows.Err())
	return nodes, strings.Join(lines, "\n")
}

// loopsOf sums the loops of the nodes of one type and alias.
func loopsOf(nodes []map[string]interface{}, nodeType, alias string) int {
	total := 0
	for _, n := range nodes {
		if n["Node Type"] == nodeType && n["Alias"] == alias {
			total += int(n["Actual Loops"].(float64))
		}
	}
	return total
}

func TestFleetUpdateInputs_PD_AC056_PlanOpensOneSnapshotPerHostAndSectionWhenTheNewestHasIt(t *testing.T) {
	env := newPGEnv(t, 0)
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("dev-%03d", i)
		env.seedDevice(id)
		env.Exec(`UPDATE devices SET docker_available=true WHERE id=$1`, id)
		env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data)
			SELECT $1, NOW() - make_interval(secs => g * 30),
			  '{"updates":{"package_manager":"apt","pending_updates":3},"docker":{"containers":[{"id":"a","name":"n","state":"running","update_status":"up_to_date"}]}}'::jsonb
			FROM generate_series(1, 3000) g`, id)
	}
	env.Exec(`ANALYZE telemetry_snapshots`)
	env.Exec(`ANALYZE devices`)

	nodes, text := env.explainNodes(withDeadline(t, 60*time.Second))
	t.Logf("[AC-056] plan, 20 hosts with 3,000 snapshots each:\n%s", text)
	assert.NotContains(t, text, "Seq Scan on telemetry_snapshots", "[AC-056] never a scan of the snapshot table")
	assert.Contains(t, text, "Index Scan using", "[AC-056] each lookup is an index scan on (device_id, timestamp DESC)")
	assert.Equal(t, 20, loopsOf(nodes, "Subquery Scan", "v"), "[AC-056] the updates section of 20 hosts is opened 20 times: once per host, 3,000 snapshots notwithstanding")
	assert.Equal(t, 20, loopsOf(nodes, "Subquery Scan", "v_1"), "[AC-056] the Docker section likewise")
}

func TestFleetUpdateInputs_PD_AC056_PlanBoundsAHostThatNeverReportsUpdates(t *testing.T) {
	env := newPGEnv(t, 0)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("dev-%03d", i)
		env.seedDevice(id)
		env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data)
			SELECT $1, NOW() - make_interval(secs => g * 30), '{"system":{"hostname":"x"}}'::jsonb FROM generate_series(1, 3000) g`, id)
	}
	env.seedDevice("dev-win")
	env.Exec(`UPDATE devices SET os_family='windows' WHERE id='dev-win'`)
	env.Exec(`INSERT INTO telemetry_snapshots (device_id, timestamp, data)
		SELECT 'dev-win', NOW() - make_interval(secs => g * 30), '{"system":{"hostname":"x"}}'::jsonb FROM generate_series(1, 3000) g`)
	env.Exec(`ANALYZE telemetry_snapshots`)
	env.Exec(`ANALYZE devices`)

	nodes, text := env.explainNodes(withDeadline(t, 60*time.Second))
	t.Logf("[AC-056] plan, 10 Linux hosts without an updates section and one Windows host:\n%s", text)
	assert.Equal(t, 10*fleetUpdateLookback, loopsOf(nodes, "Subquery Scan", "v"), "[AC-056] a host that never reports updates costs the lookback of 200 snapshots, never more; the Windows host costs none")
	assert.Zero(t, loopsOf(nodes, "Subquery Scan", "v_1"), "[AC-056] hosts without Docker are not looked at for containers")
}

func TestRecentUpdateCommands_PD_AC073_RunAndCheckFacts(t *testing.T) {
	env := newPGEnv(t, 0)
	for _, id := range []string{"dev-1", "dev-2", "dev-3", "dev-4"} {
		env.seedDevice(id)
	}
	repo := env.repo()
	ctx := withDeadline(t, 30*time.Second)

	// dev-1: a failed full run, then a harmless refused run of a new mode, then a check.
	env.insertOSUpdate("a1", "dev-1", "full", "failed", "install_failed", -3*time.Hour)
	env.insertOSUpdate("a2", "dev-1", "security_only", "failed", "refused_offline", -time.Hour)
	env.insertRaw(rawCommand{ID: "a3", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-4 * time.Minute)})
	// dev-2: refused for a broken package state counts.
	env.insertOSUpdate("b1", "dev-2", "full", "succeeded", "", -3*time.Hour)
	env.insertOSUpdate("b2", "dev-2", "selected", "failed", "refused_package_state_broken", -time.Hour)
	// dev-3: an old check, one with a step the agent reported as refused, a cancelled one, and a run in progress.
	env.insertRaw(rawCommand{ID: "c1", DeviceID: "dev-3", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-30 * time.Minute)})
	env.insertRaw(rawCommand{ID: "c2", DeviceID: "dev-3", Action: "os_check_updates", Status: "failed", CreatedAt: pgNow.Add(-time.Minute)})
	env.Exec(`UPDATE commands SET step='refused_check_too_soon' WHERE id='c2'`)
	env.insertRaw(rawCommand{ID: "c3", DeviceID: "dev-3", Action: "os_check_updates", Status: "cancelled", CreatedAt: pgNow.Add(-time.Minute)})
	env.insertRaw(rawCommand{ID: "c4", DeviceID: "dev-3", Action: "os_update", Status: "running", CreatedAt: pgNow.Add(-time.Minute)})
	// dev-4: nothing at all.

	got, err := repo.RecentUpdateCommands(ctx, pgNow)
	require.NoError(t, err)

	require.Contains(t, got, "dev-1")
	require.NotNil(t, got["dev-1"].Run)
	assert.Equal(t, UpdateRunFact{Mode: "full", Status: "failed", Step: "install_failed"}, *got["dev-1"].Run, "[AC-073] a later refused run of a new mode is skipped")
	require.NotNil(t, got["dev-1"].CheckAt)
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow.Add(-4*time.Minute)), "[AC-039] the check inside the window")

	require.NotNil(t, got["dev-2"].Run)
	assert.Equal(t, UpdateRunFact{Mode: "selected", Status: "failed", Step: "refused_package_state_broken"}, *got["dev-2"].Run, "[AC-073] a refusal for a broken package state is not skipped")
	assert.Nil(t, got["dev-2"].CheckAt)

	require.Contains(t, got, "dev-3", "[AC-039] a check whose agent-reported step says refused still counts: the limit must not rest on a step the agent writes")
	assert.Nil(t, got["dev-3"].Run, "a run in progress is no finished run")
	require.NotNil(t, got["dev-3"].CheckAt)
	assert.True(t, got["dev-3"].CheckAt.Equal(pgNow.Add(-time.Minute)), "[AC-039] the old check and the cancelled one do not count; the refused-step one does")
	assert.NotContains(t, got, "dev-4", "devices with neither fact are absent")
}

func TestRecentUpdateCommands_PD_AC073_ForgedRefusalOnAFullRunIsNotSkipped(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertOSUpdate("f1", "dev-1", "", "failed", "refused_offline", -time.Hour)

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	require.NotNil(t, got["dev-1"].Run, "[AC-073] a full run cannot take itself out of view with a refusal step")
	assert.Equal(t, "full", got["dev-1"].Run.Mode, "[AC-073] a run without a mode key is a full run")
}

// Covers AC-039 (ADD S6-04): rows are read from the last 70 minutes (30 queue, 15 run,
// 10 window, 15 margin), the edge included on the outside only.
func TestRecentUpdateCommands_PD_AC039_LookbackEdge(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	env.seedDevice("dev-2")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "e1", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-70*time.Minute + time.Second)})
	env.insertRaw(rawCommand{ID: "e2", DeviceID: "dev-2", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-70 * time.Minute)})

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	assert.Contains(t, got, "dev-1", "[AC-039] a row one second inside the 70 minutes is read")
	assert.NotContains(t, got, "dev-2", "[AC-039] a row exactly 70 minutes old is not read")
}

// Covers AC-039 (ADD S6-04): the facts of the Check now window by status. A finished one counts from
// its end, an unfinished one ends now, a timed out one counts, cancelled and expired ones do not, and
// the step an agent reports is not read.
func TestRecentUpdateCommands_PD_AC039_StatusAndEnd(t *testing.T) {
	env := newPGEnv(t, 0)
	for _, id := range []string{"dev-q", "dev-r", "dev-t", "dev-x", "dev-e", "dev-f"} {
		env.seedDevice(id)
	}
	repo := env.repo()
	mk := func(id, dev, status string, created time.Duration) {
		env.insertRaw(rawCommand{ID: id, DeviceID: dev, Action: "os_check_updates", Status: status, CreatedAt: pgNow.Add(created)})
	}
	mk("q1", "dev-q", "queued", -25*time.Minute)
	mk("r1", "dev-r", "running", -5*time.Minute)
	mk("t1", "dev-t", "timed_out", -20*time.Minute)
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "t1", pgNow.Add(-4*time.Minute))
	mk("x1", "dev-x", "cancelled", -time.Minute)
	mk("e1", "dev-e", "expired", -time.Minute)
	mk("f1", "dev-f", "failed", -40*time.Minute)
	env.Exec(`UPDATE commands SET step = 'refused_run_limit', finished_at = $2 WHERE id = $1`, "f1", pgNow.Add(-9*time.Minute-59*time.Second))

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	for _, id := range []string{"dev-q", "dev-r"} {
		require.NotNil(t, got[id].CheckAt, id)
		assert.True(t, got[id].CheckAt.Equal(pgNow), "[AC-039] an unfinished check (%s) ends now, so it blocks for the whole window", id)
	}
	require.NotNil(t, got["dev-t"].CheckAt)
	assert.True(t, got["dev-t"].CheckAt.Equal(pgNow.Add(-4*time.Minute)), "[AC-039] a timed out check counts from finished_at")
	assert.NotContains(t, got, "dev-x", "[AC-039] a cancelled check does not count")
	assert.NotContains(t, got, "dev-e", "[AC-039] an expired check does not count")
	require.NotNil(t, got["dev-f"].CheckAt)
	assert.True(t, got["dev-f"].CheckAt.Equal(pgNow.Add(-9*time.Minute-59*time.Second)), "[AC-039] an attempt refused by the agent counts, from its end, whatever step it reports")
}
