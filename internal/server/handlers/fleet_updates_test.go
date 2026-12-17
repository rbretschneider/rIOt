package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/updatesview"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

// PATCH-DASH-001 slice 4: GET /api/v1/fleet/updates.

var updatesNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

type fleetUpdatesFixture struct {
	h    *Handlers
	tel  *testutil.MockTelemetryRepo
	cmds *testutil.MockCommandRepo
}

func timePtr(t time.Time) *time.Time { return &t }

func freshApt(pending, security int, rows ...models.PendingUpdate) *models.UpdateInfo {
	return &models.UpdateInfo{
		PackageManager: "apt", ListsFreshness: models.ListsFresh, LastCheckTime: timePtr(updatesNow.Add(-time.Hour)),
		PendingUpdates: pending, PendingSecurityCount: security, Updates: rows,
		PatchActions: models.NewPatchActionList(), AllowPatching: boolPtr(true),
	}
}

func newFleetUpdatesFixture(t *testing.T) *fleetUpdatesFixture {
	t.Helper()
	f := &fleetUpdatesFixture{tel: testutil.NewMockTelemetryRepo(), cmds: testutil.NewMockCommandRepo()}
	f.h = &Handlers{
		telemetry: f.tel, commandRepo: f.cmds, adminRepo: testutil.NewMockAdminRepo("hash"),
		now: func() time.Time { return updatesNow },
	}
	f.setAutoPatchMode(t, "disabled")
	f.tel.FleetUpdateInputs = []db.FleetUpdateInput{
		{DeviceID: "dev-a", Hostname: "alpha", Status: "online", OSFamily: "linux", UpdatesAt: timePtr(updatesNow.Add(-time.Minute)),
			Updates: freshApt(2, 1,
				models.PendingUpdate{Name: "openssl", CurrentVer: "3.0.1", NewVer: "3.0.2", Source: "stable-security", Security: models.SecurityYes, IsSecurity: true},
				models.PendingUpdate{Name: "curl", CurrentVer: "8.0", NewVer: "8.1", Source: "stable", Security: models.SecurityNo})},
		{DeviceID: "dev-b", Hostname: "bravo", Status: "online", OSFamily: "linux", UpdatesAt: timePtr(updatesNow.Add(-time.Minute)),
			Updates: freshApt(0, 0)},
		{DeviceID: "dev-c", Hostname: "charlie", Status: "offline", OSFamily: "windows"},
	}
	return f
}

// setAutoPatchMode stores the server's automatic OS patching mode.
func (f *fleetUpdatesFixture) setAutoPatchMode(t *testing.T, mode string) {
	t.Helper()
	raw, err := json.Marshal(models.AutomationConfig{OSPatch: models.MaintenanceWindow{Mode: mode}})
	require.NoError(t, err)
	require.NoError(t, f.h.adminRepo.SetConfig(context.Background(), "automation_config", string(raw)))
}

func (f *fleetUpdatesFixture) get(t *testing.T, query string) (*httptest.ResponseRecorder, updatesview.Response) {
	t.Helper()
	r := chi.NewRouter()
	r.Get("/api/v1/fleet/updates", f.h.FleetUpdates)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/fleet/updates"+query, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var resp updatesview.Response
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	}
	return rec, resp
}

func hostByID(t *testing.T, resp updatesview.Response, id string) updatesview.Host {
	t.Helper()
	for _, h := range resp.Hosts {
		if h.DeviceID == id {
			return h
		}
	}
	require.Failf(t, "host missing", "no host %s", id)
	return updatesview.Host{}
}

func TestFleetUpdates_PD_AC012_OneAnswerForEveryHostWithTheStateOfEach(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	rec, resp := f.get(t, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.True(t, resp.GeneratedAt.Equal(updatesNow), "[AC-012] generated_at is the injected clock")
	require.Len(t, resp.Hosts, 3, "[AC-012] one host per device, in the order the query gave")

	a := hostByID(t, resp, "dev-a")
	assert.Equal(t, "known", a.PackageState)
	assert.False(t, a.UpToDate)
	assert.Len(t, a.Items, 2, "[AC-012] one item per pending package")
	assert.Equal(t, "R3", map[string]string{"refused_helper_too_old": "R3"}[a.Actions.SecurityOnly.Code], "[AC-035] a helper without actions gives R3")

	b := hostByID(t, resp, "dev-b")
	assert.True(t, b.UpToDate, "[AC-009] a Known host with nothing pending is up to date")
	assert.Empty(t, b.Items)

	c := hostByID(t, resp, "dev-c")
	assert.Equal(t, "not_supported", c.PackageState, "[AC-008] Windows is Not supported")
	assert.False(t, c.UpToDate)
}

func TestFleetUpdates_PD_AC017_RepositoryErrorIs500WithNoNumbers(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.Err = errors.New("db down")
	rec, _ := f.get(t, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "[AC-017] a failed read is 500, not an empty or partial answer")
	assert.JSONEq(t, `{"error":"failed to get updates"}`, rec.Body.String(), "[AC-017] the error text of the contract")
	assert.NotContains(t, rec.Body.String(), "db down", "[AC-017] the cause stays in the log")
}

func TestFleetUpdates_PD_AC017_CommandReadErrorIs500(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.cmds.FailOn("RecentUpdateCommands", errors.New("db down"))
	rec, _ := f.get(t, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "[AC-017] no partial numbers when the second statement fails")
	assert.JSONEq(t, `{"error":"failed to get updates"}`, rec.Body.String())
}

func TestFleetUpdates_PD_AC015_OnlyTheProjectedQueryReadsTelemetry(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.get(t, "")
	f.get(t, "?device=dev-a")
	assert.False(t, f.tel.GetAllLatestSnapshotsCalled, "[AC-015] the endpoint must never read whole snapshots")
	assert.Equal(t, []string{"", "dev-a"}, f.tel.FleetUpdateInputsCalls, "[AC-015] the projected query serves each request once")
	assert.Equal(t, []string{"RecentUpdateCommands", "RecentUpdateCommands"}, f.cmds.Calls(), "[AC-015] and one small command read; no command is created")
	assert.Empty(t, f.cmds.All(), "[AC-015] serving the answer creates no command")
}

func TestFleetUpdates_PD_AC012_DeviceFilter(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	rec, resp := f.get(t, "?device=dev-b")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, resp.Hosts, 1, "[AC-012] ?device limits the answer to one host")
	assert.Equal(t, "dev-b", resp.Hosts[0].DeviceID)

	rec, _ = f.get(t, "?device=nope")
	assert.Equal(t, http.StatusNotFound, rec.Code, "[AC-012] an unknown ID is 404")
	assert.JSONEq(t, `{"error":"device not found","code":"device_not_found"}`, rec.Body.String())
}

func TestFleetUpdates_PD_AC039_CheckNowShowsItsLimit(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[0].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	f.cmds.Seed(&models.Command{ID: "c1", DeviceID: "dev-a", Action: "os_check_updates", Status: "succeeded",
		CreatedAt: updatesNow.Add(-4 * time.Minute)})
	f.cmds.Seed(&models.Command{ID: "c0", DeviceID: "dev-a", Action: "os_check_updates", Status: "succeeded",
		CreatedAt: updatesNow.Add(-30 * time.Minute)})
	_, resp := f.get(t, "")
	check := hostByID(t, resp, "dev-a").Actions.Check
	assert.False(t, check.Available, "[AC-039] a check 4 minutes ago blocks the next one")
	assert.Equal(t, "refused_check_too_soon", check.Code)
	assert.Equal(t, 360, check.RetryAfterS, "[AC-039] six more minutes")
}

func TestFleetUpdates_PD_AC039_CancelledAndExpiredChecksDoNotCountButAReportedRefusalDoes(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[0].Updates.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	f.cmds.Seed(&models.Command{ID: "c2", DeviceID: "dev-a", Action: "os_check_updates", Status: "cancelled",
		CreatedAt: updatesNow.Add(-time.Minute)})
	f.cmds.Seed(&models.Command{ID: "c3", DeviceID: "dev-a", Action: "os_check_updates", Status: "expired",
		CreatedAt: updatesNow.Add(-time.Minute)})
	_, resp := f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-a").Actions.Check.Available, "[AC-039] a cancelled or expired check never ran and does not count")

	f.cmds.Seed(&models.Command{ID: "c1", DeviceID: "dev-a", Action: "os_check_updates", Status: "failed", Step: "refused_offline",
		CreatedAt: updatesNow.Add(-time.Minute)})
	_, resp = f.get(t, "")
	assert.False(t, hostByID(t, resp, "dev-a").Actions.Check.Available,
		"[AC-039] the limit does not rest on a step the agent reports: an agent that writes refused_ cannot lift it")
}

func TestFleetUpdates_PD_AC073_RepairIsSuggestedAfterAFailedRun(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.cmds.Seed(&models.Command{ID: "r1", DeviceID: "dev-a", Action: models.ActionOSUpdate, Status: "failed",
		Params: map[string]interface{}{models.ParamMode: "full"}, CreatedAt: updatesNow.Add(-3 * time.Hour)})
	f.cmds.Seed(&models.Command{ID: "r2", DeviceID: "dev-b", Action: models.ActionOSUpdate, Status: "succeeded",
		Params: map[string]interface{}{models.ParamMode: "full"}, CreatedAt: updatesNow.Add(-3 * time.Hour)})
	_, resp := f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-a").RepairSuggested, "[AC-073] a failed newest run suggests the repair mode")
	assert.False(t, hostByID(t, resp, "dev-b").RepairSuggested, "[AC-073] a success does not")
}

func TestFleetUpdates_PD_AC073_HarmlessRefusalDoesNotHideAFailedRun(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.cmds.Seed(&models.Command{ID: "r1", DeviceID: "dev-a", Action: models.ActionOSUpdate, Status: "failed",
		Params: map[string]interface{}{models.ParamMode: "full"}, CreatedAt: updatesNow.Add(-3 * time.Hour)})
	f.cmds.Seed(&models.Command{ID: "r2", DeviceID: "dev-a", Action: models.ActionOSUpdate, Status: "succeeded", Step: "refused_offline",
		Params: map[string]interface{}{models.ParamMode: "security_only"}, CreatedAt: updatesNow.Add(-time.Hour)})
	_, resp := f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-a").RepairSuggested, "[AC-073] a later refused run of a new mode is skipped")

	f.cmds.Seed(&models.Command{ID: "r3", DeviceID: "dev-b", Action: models.ActionOSUpdate, Status: "succeeded", Step: "refused_package_state_broken",
		Params: map[string]interface{}{models.ParamMode: "selected"}, CreatedAt: updatesNow.Add(-time.Hour)})
	_, resp = f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-b").RepairSuggested, "[AC-073] a run refused for a broken package state is not skipped")
}

func TestFleetUpdates_PD_AC010_AutoPatchNeedsADeviceFlagAndAnEnabledMode(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[0].AutoPatch = true
	_, resp := f.get(t, "")
	assert.False(t, hostByID(t, resp, "dev-a").AutoPatch, "the default server mode is disabled")

	f.setAutoPatchMode(t, "anytime")
	_, resp = f.get(t, "")
	assert.True(t, hostByID(t, resp, "dev-a").AutoPatch, "an enabled mode and the device flag turn it on")
	assert.False(t, hostByID(t, resp, "dev-b").AutoPatch, "a device without the flag stays off")
}

func TestFleetUpdates_PD_AC015_ContainerItemsAndUncheckedCount(t *testing.T) {
	f := newFleetUpdatesFixture(t)
	f.tel.FleetUpdateInputs[1].Containers = db.FleetUpdateContainers{
		Outdated:      []db.FleetUpdateContainer{{ID: "abc", Name: "/web", Image: "registry.example/web:1"}},
		OutdatedTotal: 1, Unchecked: 2,
	}
	_, resp := f.get(t, "")
	b := hostByID(t, resp, "dev-b")
	assert.False(t, b.UpToDate, "[AC-009] one outdated container removes the label")
	assert.Equal(t, 2, b.ContainersUnchecked, "[AC-015] unchecked containers are stated")
	require.Len(t, b.Items, 1)
	assert.Equal(t, "container", b.Items[0].Type)
	assert.Equal(t, "web", b.Items[0].Name)
}

func TestFleetUpdates_PD_AC056_SizeBoundForElevenAndFiveHundredHosts(t *testing.T) {
	// The largest report an ingest keeps is 1,000 package rows, 200 outdated
	// containers and a few fixed items. 11 and 500 such hosts bound the answer.
	rows := make([]models.PendingUpdate, models.MaxUpdateRows)
	for i := range rows {
		rows[i] = models.PendingUpdate{Name: fmt.Sprintf("%0128d", i), CurrentVer: strings.Repeat("1", 128), NewVer: strings.Repeat("2", 128),
			Source: strings.Repeat("s", 128), Security: models.SecurityYes}
	}
	for _, n := range []int{11, 500} {
		f := newFleetUpdatesFixture(t)
		f.tel.FleetUpdateInputs = nil
		for i := 0; i < n; i++ {
			in := db.FleetUpdateInput{
				DeviceID: fmt.Sprintf("dev-%03d", i), Hostname: "host", Status: "online", OSFamily: "linux",
				UpdatesAt: timePtr(updatesNow.Add(-time.Minute)), Updates: freshApt(100000, 100000, rows...),
			}
			for c := 0; c < 200; c++ {
				in.Containers.Outdated = append(in.Containers.Outdated, db.FleetUpdateContainer{ID: "c", Name: "container-name-0123456789", Image: "registry.example/path/image:tag"})
			}
			in.Containers.OutdatedTotal = 200
			f.tel.FleetUpdateInputs = append(f.tel.FleetUpdateInputs, in)
		}
		rec, resp := f.get(t, "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Len(t, resp.Hosts, n)
		assert.Less(t, rec.Body.Len(), 20*1024*1024, "[AC-056] %d worst-case hosts must stay under 20 MB (20,000 package rows and 5,000 containers in all)", n)
		t.Logf("[AC-056] %d worst-case hosts: %d bytes", n, rec.Body.Len())
	}
}
