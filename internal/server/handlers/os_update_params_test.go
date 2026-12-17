package handlers

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 7: closed os_update parameters (AC-068, C11, C21) and the
// badge and cooldown rules (AC-069, C12).

func TestSendCommand_PD_AC068_ParamVariants(t *testing.T) {
	refused := map[string]string{
		"capital Mode":                     `{"action":"os_update","params":{"Mode":"security"}}`,
		"upper case MODE":                  `{"action":"os_update","params":{"MODE":"repair"}}`,
		"capital Packages":                 `{"action":"os_update","params":{"mode":"full","Packages":["curl"]}}`,
		"packages with mode full":          `{"action":"os_update","params":{"mode":"full","packages":["curl"]}}`,
		"packages without a mode":          `{"action":"os_update","params":{"packages":["curl"]}}`,
		"numeric mode":                     `{"action":"os_update","params":{"mode":5}}`,
		"null mode":                        `{"action":"os_update","params":{"mode":null}}`,
		"boolean mode":                     `{"action":"os_update","params":{"mode":true}}`,
		"unknown mode":                     `{"action":"os_update","params":{"mode":"nonsense"}}`,
		"empty mode":                       `{"action":"os_update","params":{"mode":""}}`,
		"security_only with a reboot key":    `{"action":"os_update","params":{"mode":"security_only","reboot_if_required":true}}`,
		"security_only with a package list": `{"action":"os_update","params":{"mode":"security_only","packages":["curl"]}}`,
		"selected mode of a later slice":   `{"action":"os_update","params":{"mode":"selected","packages":["curl"]}}`,
		"unknown key without a mode":       `{"action":"os_update","params":{"moed":"repair"}}`,
		"unknown key beside a valid mode":  `{"action":"os_update","params":{"mode":"full","force":true}}`,
		"mode outside params":              `{"action":"os_update","mode":"security_only"}`,
		"mode outside params, known value": `{"action":"os_update","mode":"repair"}`,
		"capital Params key":               `{"action":"os_update","Params":{"mode":"repair"}}`,
		"capital Action key":               `{"Action":"os_update","params":{"mode":"full"}}`,
		"unknown top-level key":            `{"action":"os_update","params":{"mode":"full"},"packages":["curl"]}`,
	}
	for name, body := range refused {
		t.Run("[AC-068] refused: "+name, func(t *testing.T) {
			h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

			rec := postCommand(t, h, body)

			require.Equal(t, http.StatusBadRequest, rec.Code, "[AC-068] %s must be 400, body: %s", name, rec.Body.String())
			assert.Equal(t, "invalid_request", errorCode(t, rec), "[AC-068] the shared invalid_request code")
			assertNoCommandCreated(t, repo, "[AC-068] "+name)
		})
	}
}

// Every request that works today keeps working, with the params it stored before.
// The bodies are the ones the callers send: DeviceDetail (osUpdateParams),
// SecurityScoreModal (fixableActions) and an older client without a mode.
func TestSendCommand_PD_AC068_TodaysCallersKeepWorking(t *testing.T) {
	cases := []struct {
		name   string
		caller string
		body   string
		stored map[string]interface{}
	}{
		{"Patch Device", "DeviceDetail", `{"action":"os_update","params":{"mode":"full"}}`,
			map[string]interface{}{"mode": "full"}},
		{"Patch Device with reboot", "DeviceDetail", `{"action":"os_update","params":{"mode":"full","reboot_if_required":true}}`,
			map[string]interface{}{"mode": "full", "reboot_if_required": true, "include_reboot_class": true}},
		{"Patch Device without extra updaters", "DeviceDetail", `{"action":"os_update","params":{"mode":"full","exclude_extra_updaters":true}}`,
			map[string]interface{}{"mode": "full", "exclude_extra_updaters": true}},
		{"Patch Device with both", "DeviceDetail", `{"action":"os_update","params":{"mode":"full","reboot_if_required":true,"exclude_extra_updaters":true}}`,
			map[string]interface{}{"mode": "full", "reboot_if_required": true, "include_reboot_class": true, "exclude_extra_updaters": true}},
		{"Patch Now (security)", "SecurityScoreModal", `{"action":"os_update","params":{"mode":"security"}}`,
			map[string]interface{}{"mode": "security"}},
		{"Update All", "SecurityScoreModal", `{"action":"os_update","params":{"mode":"full"}}`,
			map[string]interface{}{"mode": "full"}},
		{"Repair", "API client", `{"action":"os_update","params":{"mode":"repair"}}`,
			map[string]interface{}{"mode": "repair"}},
		{"older client, no mode", "API client", `{"action":"os_update","params":{}}`,
			map[string]interface{}{}},
		{"older client, no params", "API client", `{"action":"os_update"}`,
			map[string]interface{}{}},
		{"confirm_host sent", "DeviceDetail", `{"action":"os_update","params":{"mode":"full"},"confirm_host":"host-1"}`,
			map[string]interface{}{"mode": "full"}},
		{"server-owned key from a client is dropped, not refused", "API client", `{"action":"os_update","params":{"mode":"full","include_reboot_class":true,"extra_updater_budget":true}}`,
			map[string]interface{}{"mode": "full"}},
	}
	for _, tc := range cases {
		t.Run("[AC-068] "+tc.caller+": "+tc.name, func(t *testing.T) {
			h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

			rec := postCommand(t, h, tc.body)

			require.Equal(t, http.StatusCreated, rec.Code, "[AC-068] today's valid request must still be created, body: %s", rec.Body.String())
			stored := onlyCommand(t, repo).Params
			assert.Equal(t, tc.stored, stored, "[AC-068] stored params are those of today")
			assert.NoError(t, models.CheckOSUpdateParams(stored, true),
				"[AC-068] what the server stores must pass the agent's check, or the agent would refuse today's request")
		})
	}
}

func TestSendCommand_PD_AC068_ClosedSetIsScopedToOSUpdate(t *testing.T) {
	h, repo, _ := newAuthTestHandlers(t, rebootCapableUpdates())

	rec := postCommand(t, h, `{"action":"fetch_logs","params":{"hours":4,"mode":"anything"},"note":"x"}`)

	require.Equal(t, http.StatusCreated, rec.Code, "[AC-068] other actions keep their free params and keys, body: %s", rec.Body.String())
	assert.Equal(t, "anything", onlyCommand(t, repo).Params["mode"], "other actions are not rewritten")
}

// The automatic patch sends {"mode":"full"} with the server-owned reboot class
// (checkAutoPatch), and the command service may add the extra-updater budget.
// Both must pass the agent's check.
func TestCheckAutoPatch_PD_AC068_DispatchedParamsPassTheAgentCheck(t *testing.T) {
	for _, rebootClass := range []string{"off", "gated"} {
		t.Run("[AC-068] reboot class "+rebootClass, func(t *testing.T) {
			h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
				Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60, RebootClass: rebootClass,
			})

			h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

			cmds := osUpdateCommands(cmdRepo)
			require.Len(t, cmds, 1, "[AC-068] the schedule still dispatches")
			assert.Equal(t, "full", cmds[0].Params["mode"], "[AC-068] the schedule sends only full")
			assert.NoError(t, models.CheckOSUpdateParams(cmds[0].Params, true), "[AC-068] the agent accepts the schedule's params")
			if rebootClass == "gated" {
				assert.Equal(t, true, cmds[0].Params["include_reboot_class"], "setup: the gated schedule carries the server-owned key")
				assert.Error(t, models.CheckOSUpdateParams(cmds[0].Params, false),
					"[AC-068] control: include_reboot_class is server-owned, so a client may not send it")
			}
		})
	}
}

// --- bulk-patch (SEC-019, C21) ---

func TestBulkPatch_PD_AC068_ClosedBody(t *testing.T) {
	refused := map[string]string{
		"misspelt key":            `{"moed":"repair"}`,
		"capital Mode":            `{"Mode":"full"}`,
		"upper case MODE":         `{"MODE":"security"}`,
		"extra key":               `{"mode":"full","extra":1}`,
		"extra key, no mode":      `{"force":true}`,
		"numeric mode":            `{"mode":5}`,
		"null mode":               `{"mode":null}`,
		"boolean mode":            `{"mode":false}`,
		"array mode":              `{"mode":["full"]}`,
		"unknown mode":            `{"mode":"nonsense"}`,
		"mode of a later slice":   `{"mode":"security_only"}`,
		"case variant of a value": `{"mode":"FULL"}`,
		"null body":               `null`,
		"array body":              `[]`,
		"string body":             `"full"`,
		"empty body":              ``,
		"broken body":             `{"mode":`,
	}
	for name, body := range refused {
		t.Run("[AC-068] [C21] "+name, func(t *testing.T) {
			e := newPathEnv(t, true)

			rec := e.post("/api/v1/fleet/bulk-patch", "/api/v1/fleet/bulk-patch", body, e.h.BulkPatchDevices)

			require.Equal(t, http.StatusBadRequest, rec.Code, "[C21] %s must be 400, body: %s", name, rec.Body.String())
			assert.Equal(t, "invalid_request", errorCode(t, rec), "[C21] the shared invalid_request code")
			assert.Empty(t, e.commandsOf(models.ActionOSUpdate), "[C21] no command row for any host after %s", name)
			assert.Empty(t, e.repo.All(), "[C21] no command of any kind is created")
		})
	}
}

// Today's callers of bulk-patch: the dashboard sends {"mode":"full"}
// (FleetOverview) and a script may send {} or {"mode":"security"|"repair"}.
func TestBulkPatch_PD_AC068_TodaysCallersKeepWorking(t *testing.T) {
	cases := []struct{ name, body, mode string }{
		{"dashboard, Update All Devices", `{"mode":"full"}`, "full"},
		{"empty object means full", `{}`, "full"},
		{"empty mode means full", `{"mode":""}`, "full"},
		{"security", `{"mode":"security"}`, "security"},
		{"repair", `{"mode":"repair"}`, "repair"},
		{"whitespace around an empty object", " {\n} ", "full"},
	}
	for _, tc := range cases {
		t.Run("[AC-068] "+tc.name, func(t *testing.T) {
			e := newPathEnv(t, true)

			rec := e.post("/api/v1/fleet/bulk-patch", "/api/v1/fleet/bulk-patch", tc.body, e.h.BulkPatchDevices)

			require.Equal(t, http.StatusOK, rec.Code, "[AC-068] body: %s", rec.Body.String())
			cmds := e.commandsOf(models.ActionOSUpdate)
			require.Len(t, cmds, 1, "[AC-068] the one online host with pending updates gets a command")
			assert.Equal(t, map[string]interface{}{"mode": tc.mode}, cmds[0].Params, "[AC-068] the stored params are today's")
			assert.NoError(t, models.CheckOSUpdateParams(cmds[0].Params, true), "[AC-068] the agent accepts them")
		})
	}
}

// --- AC-069: badge and cooldown ---

func TestBadgeRun_PD_AC069_FailedFullSurvivesNewMode(t *testing.T) {
	f := newBadgeFixture(t, true)
	const device = "dev-pending"
	f.cmds.Seed(&models.Command{ID: badgeCmdID1, DeviceID: device, Action: models.ActionOSUpdate, Status: "failed",
		ResultMsg: "install failed", CreatedAt: badgeNow.Add(-3 * time.Hour)})
	label := func() patchBadge {
		return *rowByID(t, f.get(t, "?all=true"), device).PatchBadge
	}
	require.Equal(t, "Needs you", label().Label, "setup: the failed Patch everything raises the badge")

	f.cmds.Seed(&models.Command{ID: badgeCmdID2, DeviceID: device, Action: models.ActionOSUpdate, Status: "succeeded",
		Step: "installed", Params: map[string]interface{}{"mode": "security_only"}, CreatedAt: badgeNow.Add(-time.Hour)})

	b := label()
	assert.Equal(t, "Needs you", b.Label, "[AC-069] a later successful Security only does not clear the failure")
	assert.Equal(t, badgeCmdID1, b.Explanation.NeedsYou[0].CommandID, "[AC-069] the failed full run is still the one shown")

	f.cmds.Seed(&models.Command{ID: "2d9c75c8-3b4a-4d8c-9f3f-4f5b7e8c9dae", DeviceID: device, Action: models.ActionOSUpdate, Status: "succeeded",
		Params: map[string]interface{}{"mode": "security"}, CreatedAt: badgeNow.Add(-30 * time.Minute)})
	assert.Equal(t, "Auto", label().Label, "[AC-069] the old security mode runs the same steps as full and still clears it")
}

func TestCooldown_PD_AC069_NothingDoesNotCount(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	harmless := []struct{ name, status, step string }{
		{"nothing to do", "succeeded", "nothing_to_do"},
		{"security left out, nothing installed", "succeeded", "security_left_out"},
		{"refused", "failed", "refused_busy"},
		{"download failed", "failed", "download_failed"},
		{"cancelled", "cancelled", ""},
		{"expired", "expired", ""},
	}
	for _, tc := range harmless {
		t.Run("[AC-069] new mode "+tc.name+" does not start the cooldown", func(t *testing.T) {
			h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
				Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60,
			})
			h.now = func() time.Time { return now }
			cmdRepo.Seed(&models.Command{ID: "c1", DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: tc.status, Step: tc.step,
				Params: map[string]interface{}{"mode": "security_only"}, CreatedAt: now.Add(-5 * time.Minute)})

			h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

			assert.Len(t, osUpdateCommands(cmdRepo), 2, "[AC-069] the automatic run is sent although the new run is recent")
		})
	}

	counting := []struct{ name, mode, status, step string }{
		{"installed", "security_only", "succeeded", "installed"},
		{"installed, some left out", "security_only", "succeeded", "installed_left_out"},
		{"failed install", "security_only", "failed", "install_failed"},
		{"selected installed", "selected", "succeeded", "installed"},
		{"full run, nothing_to_do step reported", "full", "succeeded", "nothing_to_do"},
		{"full run, refused step reported", "full", "failed", "refused_busy"},
		{"full run, cancelled", "full", "cancelled", ""},
		{"full run, no mode", "", "succeeded", ""},
		{"repair run", "repair", "succeeded", ""},
	}
	for _, tc := range counting {
		t.Run("[AC-069] "+tc.name+" starts the cooldown", func(t *testing.T) {
			h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
				Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60,
			})
			h.now = func() time.Time { return now }
			params := map[string]interface{}{}
			if tc.mode != "" {
				params["mode"] = tc.mode
			}
			cmdRepo.Seed(&models.Command{ID: "c1", DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: tc.status, Step: tc.step,
				Params: params, CreatedAt: now.Add(-5 * time.Minute)})

			h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

			assert.Len(t, osUpdateCommands(cmdRepo), 1, "[AC-069] no automatic run while the cooldown holds")
		})
	}
}

func TestCooldown_PD_AC069_WindowIsTheConfiguredCooldown(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		age  time.Duration
		sent bool
	}{
		{"one second inside", 60*time.Minute - time.Second, false},
		{"exactly at the boundary", 60 * time.Minute, true},
		{"older", 61 * time.Minute, true},
	}
	for _, tc := range cases {
		t.Run("[AC-069] "+tc.name, func(t *testing.T) {
			h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
				Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60,
			})
			h.now = func() time.Time { return now }
			cmdRepo.Seed(&models.Command{ID: "c1", DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: "succeeded",
				Params: map[string]interface{}{"mode": "full"}, CreatedAt: now.Add(-tc.age)})

			h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

			want := 1
			if tc.sent {
				want = 2
			}
			assert.Len(t, osUpdateCommands(cmdRepo), want, "[AC-069] a run counts while it is younger than the cooldown")
		})
	}
}

func TestCooldown_PD_AC069_SixtyRefusedRowsDoNotHideFullInHandler(t *testing.T) {
	now := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
		Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60,
	})
	h.now = func() time.Time { return now }
	cmdRepo.Seed(&models.Command{ID: "full-run", DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: "succeeded",
		Params: map[string]interface{}{"mode": "full"}, CreatedAt: now.Add(-30 * time.Minute)})
	for i := 0; i < 60; i++ {
		cmdRepo.Seed(&models.Command{ID: fmt.Sprintf("refused-%02d", i), DeviceID: "dev-1", Action: models.ActionOSUpdate, Status: "failed",
			Step: "refused_busy", Params: map[string]interface{}{"mode": "security_only"}, CreatedAt: now.Add(-time.Duration(i+1) * time.Second)})
	}

	h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

	assert.Len(t, osUpdateCommands(cmdRepo), 61, "[AC-069] the earlier full run still holds the cooldown; nothing new is sent")
}

func TestCooldown_PD_AC069_QueryFailureSendsNothing(t *testing.T) {
	h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{
		Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60,
	})
	cmdRepo.FailOn("OSUpdateCooldownActive", assert.AnError)

	h.checkAutoPatch(t.Context(), "dev-1", pendingUpdatesTelemetry())

	assert.Empty(t, osUpdateCommands(cmdRepo), "[AC-069] if the cooldown cannot be read, no automatic run is sent")
}
