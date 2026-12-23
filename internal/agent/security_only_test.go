package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Tests of the agent side of Security only (PATCH-DASH-001 slice 9, AD-008).

func securityPayload(params map[string]interface{}) models.CommandPayload {
	return models.CommandPayload{CommandID: idA, Action: models.ActionOSUpdate, Params: params}
}

func (g *checkRig) runSecurity(ctx context.Context, params map[string]interface{}) commandExecResult {
	payload := securityPayload(params)
	return g.a.executeOSUpdate(&cmdRun{a: g.a, ctx: ctx, payload: payload, id: idA, action: payload.Action})
}

func securityRecord(mutate func(*maintenance.PlanRecord)) *maintenance.PlanRecord {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Minute)
	rec := &maintenance.PlanRecord{Version: 4, CommandID: idA, Mode: "security_only", StartedAt: start, UpdatedAt: end, FinishedAt: &end,
		Phase: "finished", Outcome: "success", Result: "installed", Summary: "Installed 1 security update.", Output: "[install]\nok\n",
		Plan: []maintenance.PlanItem{{Token: "sec-a", Arch: "all", Before: "1", After: "2"}}}
	if mutate != nil {
		mutate(rec)
	}
	return rec
}

func newSecurityRig(t *testing.T, mutate func(*maintenance.PlanRecord)) *checkRig {
	g := newCheckRig(t)
	g.m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2,3,4"), nil }
	g.terminal = securityRecord(mutate)
	return g
}

func TestSecurityOnly_PD_AC034_SendsOneVersionFourRequestAndStartsTheFixedUnitOnly(t *testing.T) {
	g := newSecurityRig(t, nil)
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.Equal(t, models.ResultStatusSuccess, r.Status, r.Message)
	assert.Equal(t, models.PatchStepInstalled, r.Step)
	assert.Equal(t, []maintenance.PlanRequest{{Version: 4, CommandID: idA, Mode: "security_only"}}, g.written,
		"[AC-034] exactly one request, with exactly three fields")
	assert.Equal(t, [][]string{{"sudo", "-n", "/usr/bin/systemctl", "start", "--no-block", maintenance.UnitName}}, g.commands,
		"[AC-034] the only command is the start of the fixed unit, through the sudoers rule that exists")
	assert.NotNil(t, r.postResult, "[AC-034] a finished run pushes telemetry at once")
	assert.Nil(t, r.RebootAuth, "[AC-034] Security only carries no reboot decision")
	assert.Empty(t, r.RebootCommandID, "[AC-034] and no reboot command")
}

func TestSecurityOnly_PD_AC068_ParametersAreClosedAndNeverFallBackToAFullPatch(t *testing.T) {
	for name, params := range map[string]map[string]interface{}{
		"reboot key":    {"mode": "security_only", "reboot_if_required": true},
		"extras key":    {"mode": "security_only", "exclude_extra_updaters": false},
		"budget key":    {"mode": "security_only", "extra_updater_budget": true},
		"packages":      {"mode": "security_only", "packages": []interface{}{"curl"}},
		"unknown":       {"mode": "security_only", "x": 1},
		"misspelt mode": {"mode": "security-only"},
	} {
		g := newSecurityRig(t, nil)
		r := g.runSecurity(context.Background(), params)
		assert.Equal(t, models.ResultStatusError, r.Status, name)
		assert.Equal(t, models.StepPrecheck, r.Step, name)
		assert.Empty(t, g.written, "[AC-068] %s: nothing is written", name)
		assert.Empty(t, g.commands, "[AC-068] %s: nothing runs", name)
	}
	// The legacy path refuses a new mode even if it were reached.
	g := newSecurityRig(t, nil)
	res := g.a.handleOSUpdateWithRun(context.Background(), securityPayload(map[string]interface{}{"mode": "security_only"}), nil)
	assert.Equal(t, models.StepPrecheck, res.Step, "[AC-068] the old os_update path never runs a new mode")
	assert.Empty(t, g.commands, "[AC-068] and runs nothing for it")
}

func TestSecurityOnly_PD_AC029_RefusalsInTheDesignedOrder(t *testing.T) {
	cases := []struct {
		name  string
		setup func(g *checkRig)
		code  string
	}{
		{"R1 patching off", func(g *checkRig) { g.a.config.Commands.AllowPatching = false }, models.RefusedPatchingOff},
		{"R4 not apt", func(g *checkRig) { g.m.check.aptPresent = func() bool { return false } }, models.RefusedNotApt},
		{"R3 a helper with version 3 only", func(g *checkRig) {
			g.m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2,3"), nil }
		}, models.RefusedHelperTooOld},
		{"R3 an old helper", func(g *checkRig) {
			g.m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2"), nil }
		}, models.RefusedHelperTooOld},
		{"R18 run limit", func(g *checkRig) {
			now := g.clk.Now()
			g.limit = maintenance.RunLimit{Value: 1, Origin: maintenance.RunLimitFromDefault}
			g.starts = []time.Time{now.Add(-time.Minute)}
		}, models.RefusedRunLimit},
		{"records directory missing", func(g *checkRig) {
			g.m.check.planDir = func() maintenance.PlanDirReport { return maintenance.PlanDirReport{State: maintenance.PlanDirMissing} }
		}, models.RefusedHelperTooOld},
		{"R1 before R4", func(g *checkRig) {
			g.a.config.Commands.AllowPatching = false
			g.m.check.aptPresent = func() bool { return false }
		}, models.RefusedPatchingOff},
	}
	for _, tc := range cases {
		g := newSecurityRig(t, nil)
		tc.setup(g)
		r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
		assert.Equal(t, models.ResultStatusError, r.Status, tc.name)
		assert.Equal(t, tc.code, r.Step, "[AC-029] %s", tc.name)
		assert.Empty(t, g.written, "[AC-029] %s: nothing is written for a refused request", tc.name)
		assert.Empty(t, g.commands, "[AC-029] %s: the unit is not started", tc.name)
	}
}

func TestSecurityOnly_PD_AC029_NoAnswerFromTheHelperIsAPrecheckNotTooOld(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.m.capabilities = func(context.Context) ([]byte, error) { return nil, context.DeadlineExceeded }
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Contains(t, r.Message, "Nothing was installed")
	assert.Empty(t, g.written)
}

func TestMapSecurityRecord_PD_AC029_EveryResultHasItsStep(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*maintenance.PlanRecord)
		status string
		step   string
		reason string
	}{
		{"installed", nil, models.ResultStatusSuccess, models.PatchStepInstalled, ""},
		{"installed with a left-out update", func(r *maintenance.PlanRecord) { r.LeftOutCount = 2 }, models.ResultStatusSuccess, models.PatchStepInstalledLeftOut, ""},
		{"installed with a dropped list", func(r *maintenance.PlanRecord) { r.ListsDropped = 1 }, models.ResultStatusSuccess, models.PatchStepInstalledLeftOut, ""},
		{"nothing", func(r *maintenance.PlanRecord) { r.Result, r.Plan = "nothing", nil }, models.ResultStatusSuccess, models.PatchStepNothingToDo, ""},
		{"nothing with a left-out update", func(r *maintenance.PlanRecord) { r.Result, r.Plan, r.LeftOutCount = "nothing", nil, 1 }, models.ResultStatusSuccess, models.PatchStepSecurityLeftOut, ""},
		{"nothing with a dropped list", func(r *maintenance.PlanRecord) { r.Result, r.Plan, r.ListsDropped = "nothing", nil, 1 }, models.ResultStatusSuccess, models.PatchStepSecurityLeftOut, ""},
		{"refused", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Refusal, r.ExitCode, r.Plan = "error", "refused", models.RefusedRefreshFailed, 1, nil
		}, models.ResultStatusError, models.RefusedRefreshFailed, ""},
		{"download failed", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Step, r.ExitCode = "error", "failed", "download_failed", 1
		}, models.ResultStatusError, models.PatchStepDownloadFailed, ""},
		{"install failed", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Step, r.ExitCode = "error", "failed", "install_failed", 1
		}, models.ResultStatusError, models.PatchStepInstallFailed, ""},
		{"verify failed", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Step, r.ExitCode = "error", "failed", "verify_failed", 1
		}, models.ResultStatusError, models.PatchStepVerifyFailed, ""},
		{"interrupted", func(r *maintenance.PlanRecord) { r.Outcome, r.Result, r.ExitCode = "interrupted", "", 1 }, models.ResultStatusError, models.PatchStepVerifyFailed, models.ReasonRestarted},
	}
	for _, tc := range cases {
		rec := securityRecord(tc.mutate)
		require.NoError(t, rec.Validate(), "[AC-061] %s: the test record must be one the helper could write", tc.name)
		r := mapPlanRecord(*rec)
		assert.Equal(t, tc.status, r.Status, "[AC-061] %s", tc.name)
		assert.Equal(t, tc.step, r.Step, "[AC-061] %s", tc.name)
		assert.Equal(t, tc.reason, r.Reason, "[AC-061] %s", tc.name)
	}
	// The step is never taken from text: a hostile summary changes nothing.
	hostile := securityRecord(func(r *maintenance.PlanRecord) { r.Summary = "installed_left_out security_left_out" })
	assert.Equal(t, models.PatchStepInstalled, mapPlanRecord(*hostile).Step, "[AC-061] the step comes from fields, not words")
	// A check record still maps as before.
	assert.Equal(t, "refreshed", mapPlanRecord(*refreshedRecord()).Step)
}

func TestSecurityOnly_PD_AC029_AServiceThatEndsWithoutAResultSaysPackagesMayHaveChanged(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.PatchStepVerifyFailed, r.Step, "[AC-060] the step of an unverified end")
	assert.Equal(t, models.ReasonRestarted, r.Reason)
	assert.Contains(t, r.Message, "packages may have changed", "[AC-060] it must not claim that nothing was installed")
}

func TestSecurityOnly_PD_AC051_TheObserverDetachesWhenTheAgentStops(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	ctx, cancel := context.WithCancel(context.Background())
	g.waitErr = context.Canceled
	cancel()
	r := g.runSecurity(ctx, map[string]interface{}{"mode": "security_only"})
	assert.True(t, r.Detached, "[AC-063] a stopped agent sends no result; the record is found at the next start")
}

func TestMaintenanceBlocker_PD_AC076_AnUnfinishedSecurityOnlyRunBlocksAndACheckDoesNot(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	running := securityRecord(func(r *maintenance.PlanRecord) {
		r.Outcome, r.Result, r.FinishedAt, r.Phase, r.Plan, r.Summary, r.Output = "running", "", nil, "install", nil, "", ""
	})
	g.running = maintenance.PlanRunning{Present: true, Parsed: true, Record: *running, Start: start}
	assert.Contains(t, g.a.maintenanceBlocker(context.Background()), "Security only run did not finish", "[AC-064] a stopped Security only run blocks other host actions")

	later := maintenance.Record{Version: 1, CommandID: idB, Mode: "full", StartedAt: start.Add(time.Minute), UpdatedAt: start.Add(time.Hour), FinishedAt: &start, Phase: "verify", Outcome: "success"}
	end := start.Add(time.Hour)
	later.FinishedAt = &end
	g.m.current = func() (maintenance.Record, error) { return later, nil }
	assert.Empty(t, g.a.maintenanceBlocker(context.Background()), "[AC-064] a full run that started later and finished clears it: that run is the recovery")

	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	check := *refreshedRecord()
	check.Outcome, check.Result, check.FinishedAt = "running", "", nil
	g.running = maintenance.PlanRunning{Present: true, Parsed: true, Record: check, Start: start}
	assert.Empty(t, g.a.maintenanceBlocker(context.Background()), "[AC-064] an unfinished check blocks nothing")
}

func TestExecuteAction_PD_AC076_ASecurityOnlyCommandNeverTakesTheRecoveryDoor(t *testing.T) {
	g := newSecurityRig(t, nil)
	assert.True(t, isNewModeUpdate(securityPayload(map[string]interface{}{"mode": "security_only"})))
	assert.False(t, isNewModeUpdate(securityPayload(map[string]interface{}{"mode": "full"})))
	assert.False(t, isNewModeUpdate(securityPayload(nil)))
	assert.False(t, isNewModeUpdate(models.CommandPayload{Action: models.ActionOSCheckUpdates, Params: map[string]interface{}{"mode": "security_only"}}))
	_ = g
}

func TestRecoverPlanCommand_PD_AC051_AnOsUpdateMarkerIsOursOnlyWhenThePlanDirectoryKnowsIt(t *testing.T) {
	g := newSecurityRig(t, nil)
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m

	g.terminal = nil
	g.running = maintenance.PlanRunning{}
	assert.False(t, h.a.recoverPlanCommand(idA, inflightMarker{Action: models.ActionOSUpdate}),
		"[AC-063] an os_update with no plan record is the old store's: the old recovery decides")

	g.terminal = securityRecord(nil)
	g.polls.Store(10)
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, StartedAt: h.clk.Now()}))
	h.a.recoverInterruptedCommands(context.Background())
	h.wait()
	r := h.resultFor(idA)
	assert.Equal(t, models.PatchStepInstalled, r.Step, "[AC-063] a plan record for the ID is recovered and reported with its own step")
	assert.Equal(t, models.ResultStatusSuccess, r.Status)
}
