package agent

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

type checkRig struct {
	a        *Agent
	m        *maintenanceClient
	clk      *fakeClock
	commands [][]string
	written  []maintenance.PlanRequest
	terminal *maintenance.PlanRecord
	running  maintenance.PlanRunning
	starts   []time.Time
	startErr error
	limit    maintenance.RunLimit
	polls    atomic.Int32
	// publishAfter makes the record appear after that many waits.
	publishAfter int32
	waitErr      error
}

func newCheckRig(t *testing.T) *checkRig {
	t.Helper()
	g := &checkRig{clk: newFakeClock(), publishAfter: 1,
		limit: maintenance.RunLimit{Value: maintenance.RunLimitDefault, Origin: maintenance.RunLimitFromDefault}}
	m, _ := maintenanceFixture()
	m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2,3"), nil }
	m.signature = func() string { return "sig" }
	m.wait = func(ctx context.Context) error {
		if g.waitErr != nil {
			return g.waitErr
		}
		g.polls.Add(1)
		return ctx.Err()
	}
	m.check = checkPlanSeams{
		writePlan:    func(r maintenance.PlanRequest) error { g.written = append(g.written, r); return nil },
		planTerminal: func(string) (maintenance.PlanRecord, error) { return g.terminalRecord() },
		planRunning:  func() (maintenance.PlanRunning, error) { return g.running, nil },
		runStarts:    func() ([]time.Time, error) { return g.starts, g.startErr },
		runLimit:     func() maintenance.RunLimit { return g.limit },
		aptPresent:   func() bool { return true },
		planDir:      func() maintenance.PlanDirReport { return maintenance.PlanDirReport{State: maintenance.PlanDirUsable} },
	}
	g.m = m
	g.a = &Agent{
		config:            &Config{Commands: CommandsConfig{AllowPatching: true}},
		maintenanceClient: m, clk: g.clk,
		runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			g.commands = append(g.commands, append([]string{name}, args...))
			return nil, nil
		},
	}
	g.terminal = refreshedRecord()
	return g
}

func (g *checkRig) terminalRecord() (maintenance.PlanRecord, error) {
	if g.terminal == nil || g.polls.Load() < g.publishAfter {
		return maintenance.PlanRecord{}, os.ErrNotExist
	}
	return *g.terminal, nil
}

func refreshedRecord() *maintenance.PlanRecord {
	start := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	end := start.Add(20 * time.Second)
	return &maintenance.PlanRecord{Version: 3, CommandID: idA, Mode: "check", StartedAt: start, UpdatedAt: end, FinishedAt: &end,
		Phase: "finished", Outcome: "success", Result: "refreshed", Summary: "Lists refreshed, nothing installed.", Output: "Hit:1 http://deb.example/ stable InRelease\n"}
}

func (g *checkRig) run(ctx context.Context, params map[string]interface{}) commandExecResult {
	payload := models.CommandPayload{CommandID: idA, Action: models.ActionOSCheckUpdates, Params: params}
	return g.a.executeCheckNow(&cmdRun{a: g.a, ctx: ctx, payload: payload, id: idA, action: payload.Action})
}

func TestCheckNow_PD_AC038_SendsOneVersionThreeRequestAndStartsTheFixedUnit(t *testing.T) {
	g := newCheckRig(t)
	r := g.run(context.Background(), map[string]interface{}{})
	assert.Equal(t, models.ResultStatusSuccess, r.Status, r.Message)
	assert.Equal(t, "refreshed", r.Step)
	assert.Equal(t, "Lists refreshed, nothing installed.", r.Message)
	assert.Equal(t, []maintenance.PlanRequest{{Version: 3, CommandID: idA, Mode: "check"}}, g.written, "[AC-038] exactly one request, with exactly three fields")
	assert.Equal(t, [][]string{{"sudo", "-n", "/usr/bin/systemctl", "start", "--no-block", maintenance.UnitName}}, g.commands,
		"[AC-038] the only command is the start of the fixed unit, through the sudoers rule that exists")
	assert.NotNil(t, r.postResult, "[AC-038] a finished check pushes telemetry at once")
	assert.False(t, r.Detached)
}

func TestCheckNow_PD_AC038_ParametersAreClosed(t *testing.T) {
	for name, params := range map[string]map[string]interface{}{
		"mode":    {"mode": "security_only"},
		"unknown": {"x": 1},
	} {
		g := newCheckRig(t)
		r := g.run(context.Background(), params)
		assert.Equal(t, models.ResultStatusError, r.Status, name)
		assert.Equal(t, models.StepPrecheck, r.Step, name)
		assert.Empty(t, g.written, "[AC-038] %s: nothing is written for a request with parameters", name)
		assert.Empty(t, g.commands, name)
	}
	g := newCheckRig(t)
	assert.Equal(t, models.ResultStatusSuccess, g.run(context.Background(), nil).Status, "[AC-038] absent params are the same as {}")
}

func TestCheckNow_PD_AC026_RefusalsInTheDesignedOrder(t *testing.T) {
	cases := []struct {
		name  string
		setup func(g *checkRig)
		code  string
	}{
		{"R1 patching off", func(g *checkRig) { g.a.config.Commands.AllowPatching = false }, models.RefusedPatchingOff},
		{"R4 not apt", func(g *checkRig) { g.m.check.aptPresent = func() bool { return false } }, models.RefusedNotApt},
		{"R3 old helper", func(g *checkRig) {
			g.m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2"), nil }
		}, models.RefusedHelperTooOld},
		{"R3 helper that is provably absent", func(g *checkRig) {
			g.m.capabilities = func(context.Context) ([]byte, error) { return nil, helperAnswerError{errors.New("missing")} }
		}, models.RefusedHelperTooOld},
		{"R1 before R4", func(g *checkRig) {
			g.a.config.Commands.AllowPatching = false
			g.m.check.aptPresent = func() bool { return false }
		}, models.RefusedPatchingOff},
		{"R4 before R3", func(g *checkRig) {
			g.m.check.aptPresent = func() bool { return false }
			g.m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2"), nil }
		}, models.RefusedNotApt},
	}
	for _, tc := range cases {
		t.Run("[AC-026] "+tc.name, func(t *testing.T) {
			g := newCheckRig(t)
			tc.setup(g)
			r := g.run(context.Background(), nil)
			assert.Equal(t, models.ResultStatusError, r.Status)
			assert.Equal(t, tc.code, r.Step, "the step is the refusal code")
			assert.Equal(t, models.RefusalMessage(tc.code, 0, nil), r.Message)
			assert.Empty(t, g.written, "a refusal writes no request")
			assert.Empty(t, g.commands, "a refusal starts nothing")
		})
	}
}

func TestCheckNow_PD_AC065_RunLimitRefusalSaysWhenToTryAgain(t *testing.T) {
	g := newCheckRig(t)
	now := g.clk.Now()
	for i := 0; i < 12; i++ {
		g.starts = append(g.starts, now.Add(-time.Duration(50-i)*time.Minute))
	}
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.RefusedRunLimit, r.Step)
	assert.Equal(t, "Too many maintenance runs on this host in the last hour. Try again in 10 minutes.", r.Message)
	assert.Empty(t, g.written)
	assert.Empty(t, g.commands)

	t.Run("[AC-065] 11 recent runs are below the limit of 12", func(t *testing.T) {
		g := newCheckRig(t)
		g.starts = g.starts[:0]
		for i := 0; i < 11; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(50-i)*time.Minute))
		}
		assert.Equal(t, models.ResultStatusSuccess, g.run(context.Background(), nil).Status)
	})
	t.Run("[AC-065] the limit comes from the same reader, a lower file value counts", func(t *testing.T) {
		g := newCheckRig(t)
		g.limit = maintenance.RunLimit{Value: 6, Origin: maintenance.RunLimitFromFile}
		for i := 0; i < 6; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(30-i)*time.Minute))
		}
		assert.Equal(t, models.RefusedRunLimit, g.run(context.Background(), nil).Step)
	})
	t.Run("[AC-065] a limit file only root can read leaves the decision to root", func(t *testing.T) {
		g := newCheckRig(t)
		g.limit = maintenance.RunLimit{Value: 12, Origin: maintenance.RunLimitUnreadable, Fault: errors.New("permission denied")}
		for i := 0; i < 30; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(i)*time.Minute))
		}
		r := g.run(context.Background(), nil)
		assert.Equal(t, models.ResultStatusSuccess, r.Status, "the agent must not refuse on a count it cannot compare to the limit")
		assert.Len(t, g.written, 1)
	})
	t.Run("[AC-065] a history the agent cannot read leaves the decision to root", func(t *testing.T) {
		g := newCheckRig(t)
		g.startErr = errors.New("permission denied")
		assert.Equal(t, models.ResultStatusSuccess, g.run(context.Background(), nil).Status)
	})
	t.Run("[AC-065] a faulty limit file means six", func(t *testing.T) {
		g := newCheckRig(t)
		g.limit = maintenance.RunLimit{Value: maintenance.RunLimitFaultValue, Origin: maintenance.RunLimitFromFault, Fault: errors.New("bad")}
		for i := 0; i < 6; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(20-i)*time.Minute))
		}
		assert.Equal(t, models.RefusedRunLimit, g.run(context.Background(), nil).Step)
	})
}

func TestCheckNow_PD_AC039_RootRefusalIsMappedWithItsCode(t *testing.T) {
	g := newCheckRig(t)
	rec := refreshedRecord()
	rec.Outcome, rec.Result, rec.Refusal, rec.ExitCode = "error", "refused", models.RefusedCheckTooSoon, 1
	rec.Summary = models.RefusalMessage(models.RefusedCheckTooSoon, 7, nil)
	rec.Output = ""
	g.terminal = rec
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.RefusedCheckTooSoon, r.Step)
	assert.Equal(t, "Checked recently. Try again in 7 minutes.", r.Message)
}

func TestCheckNow_PD_AC040_FailedAndInterruptedRecords(t *testing.T) {
	g := newCheckRig(t)
	rec := refreshedRecord()
	rec.Outcome, rec.Result, rec.ExitCode = "error", "failed", 100
	rec.Summary = "Failed: the package lists could not be refreshed. Nothing was installed."
	g.terminal = rec
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, "refresh_failed", r.Step)
	assert.Equal(t, rec.Summary, r.Message)
	assert.Equal(t, 100, *r.ExitCode)
	assert.Contains(t, r.Output, "Hit:1", "the bounded output reaches the result")

	h := newCheckRig(t)
	rec = refreshedRecord()
	rec.Outcome, rec.Result, rec.ExitCode = "interrupted", "", 1
	h.terminal = rec
	r = h.run(context.Background(), nil)
	assert.Equal(t, models.ReasonRestarted, r.Reason)
	assert.Equal(t, "refresh_failed", r.Step)
	assert.NotEmpty(t, models.SanitizeStep(r.Step))
}

func TestCheckNow_PD_AC040_ServiceEndsWithoutAResult(t *testing.T) {
	g := newCheckRig(t)
	g.terminal = nil
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.ReasonRestarted, r.Reason)
	assert.Contains(t, r.Message, "ended without a validated terminal result")
	assert.EqualValues(t, observeCheckAttempts, g.polls.Load(), "[AC-040] ten one-second looks, then the answer")
}

func TestCheckNow_PD_AC051_AFinishedResultForTheIDIsNotRunAgain(t *testing.T) {
	g := newCheckRig(t)
	g.publishAfter = 0
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusSuccess, r.Status)
	assert.Empty(t, g.written, "[AC-051] a finished result for this ID is returned, nothing is written")
	assert.Empty(t, g.commands, "[AC-051] and nothing is started")
}

func TestCheckNow_PD_AC038_BusyUnitOrNotReadyStartsNothing(t *testing.T) {
	g := newCheckRig(t)
	g.m.active = func(context.Context) (bool, error) { return true, nil }
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Empty(t, g.written)
	h := newCheckRig(t)
	h.m.ready = func(context.Context) error { return errors.New("sudo rule missing") }
	assert.Equal(t, models.StepPrecheck, h.run(context.Background(), nil).Step)
	assert.Empty(t, h.written)
}

func TestMapCheckRecord_PD_AC038_TextIsBoundedPlainTextOfTheRecord(t *testing.T) {
	rec := refreshedRecord()
	rec.Output = "<script>alert(1)</script>\n"
	r := mapCheckRecord(*rec)
	assert.Equal(t, "<script>alert(1)</script>\n", r.Output, "the agent passes the text through unchanged; the dashboard shows it as text")
	assert.LessOrEqual(t, len(r.Output), maintenance.PlanQuietOutputBytes)
}

func TestMaintenanceBlocker_PD_AC079_UnfinishedCheckBlocksNothing(t *testing.T) {
	g := newCheckRig(t)
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	rec := refreshedRecord()
	rec.Outcome, rec.Phase, rec.FinishedAt, rec.Result = "running", "refresh", nil, ""
	g.running = maintenance.PlanRunning{Present: true, Parsed: true, Record: *rec, Start: rec.StartedAt}
	assert.Empty(t, g.a.maintenanceBlocker(context.Background()), "[AC-079] a running check changes no package and blocks nothing")
}

func TestMaintenanceBlocker_PD_AC079_DamagedRunningFileBlocksUntilALaterOldRunFinishes(t *testing.T) {
	g := newCheckRig(t)
	start := g.clk.Now()
	g.running = maintenance.PlanRunning{Present: true, Parsed: false, Start: start}
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	assert.Contains(t, g.a.maintenanceBlocker(context.Background()), "could not be read", "[AC-079] a damaged file with no later run blocks")

	end := start.Add(time.Hour)
	later := maintenance.Record{Version: 1, CommandID: idA, Mode: "full", StartedAt: start.Add(time.Minute), UpdatedAt: end, FinishedAt: &end, Phase: "verify", Outcome: "success"}
	g.m.current = func() (maintenance.Record, error) { return later, nil }
	assert.Empty(t, g.a.maintenanceBlocker(context.Background()), "[AC-079] a v1 or v2 run that started later and finished ignores the file")

	earlier := later
	earlier.StartedAt = start.Add(-time.Hour)
	g.m.current = func() (maintenance.Record, error) { return earlier, nil }
	assert.NotEmpty(t, g.a.maintenanceBlocker(context.Background()), "[AC-079] a run that started before the file does not clear it")
}

func TestMaintenanceBlocker_PD_AC079_UnreadableDirectoryBlocksNothing(t *testing.T) {
	g := newCheckRig(t)
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	g.m.check.planRunning = func() (maintenance.PlanRunning, error) { return maintenance.PlanRunning{}, errors.New("denied") }
	assert.Empty(t, g.a.maintenanceBlocker(context.Background()), "[AC-079] the helper refuses its own new actions when it cannot read the directory; the agent does not block")
}

func TestCanRequestMaintenanceRecovery_PD_AC038_OnlyOsUpdateMayRecover(t *testing.T) {
	g := newCheckRig(t)
	assert.True(t, g.a.canRequestMaintenanceRecovery(context.Background(), models.ActionOSUpdate))
	assert.False(t, g.a.canRequestMaintenanceRecovery(context.Background(), models.ActionOSCheckUpdates),
		"[AC-038] Check now never starts a recovery of holds; only os_update modes do")
}

func TestCapabilities_PD_AC038_AnswersOfEveryMixOfOldAndNewHelper(t *testing.T) {
	cases := []struct {
		name        string
		answer      string
		check       bool
		supportsDPI bool
	}{
		{"old helper (1,2)", "request-versions=1,2\nextra-updaters=dietpi\n", false, true},
		{"new helper (1,2,3)", "request-versions=1,2,3\nextra-updaters=dietpi\n", true, true},
		{"new helper without extra updaters", "request-versions=1,2,3\nextra-updaters=\n", true, false},
		{"a later helper (1..5)", "request-versions=1,2,3,4,5\nextra-updaters=dietpi\n", true, true},
	}
	for _, tc := range cases {
		t.Run("[AC-052] "+tc.name, func(t *testing.T) {
			caps, ok := parseCapabilities(tc.answer)
			require.True(t, ok)
			assert.Equal(t, tc.check, helperAccepts(caps, maintenance.PlanVersionCheck))
			assert.Equal(t, tc.supportsDPI, caps.supports("dietpi"), "a version 2 request for an extra updater still works with every helper that lists it")
		})
	}
}

// Covers AC-026 (ADD S6-02): a question that got no answer is a precheck failure with its own
// words, never "too old", and nothing is written or started.
func TestCheckNow_PD_AC026_NoAnswerFromTheHelperIsAPrecheckNotTooOld(t *testing.T) {
	g := newCheckRig(t)
	g.m.capabilities = func(context.Context) ([]byte, error) { return nil, errors.New("did not answer") }
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Equal(t, "The maintenance helper did not answer in time. Nothing was refreshed. Try again later.", r.Message)
	assert.Empty(t, g.written)
	assert.Empty(t, g.commands)
}

// Covers AC-040, AC-038 (ADD S6-03): the observer detaches only when the agent's own context ended
// by a stop; the 9-minute deadline of the command is a timeout and gives a result.
func TestCheckNow_PD_AC040_TheObserverDetachesOnlyWhenTheAgentStops(t *testing.T) {
	g := newCheckRig(t)
	g.terminal = nil
	g.m.active = func(context.Context) (bool, error) { return len(g.written) > 0, nil }
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	r := g.run(expired, nil)
	assert.False(t, r.Detached, "[AC-040] the deadline of the command is no stop")
	assert.Equal(t, models.ReasonTimeout, r.Reason)
	assert.Equal(t, stepRefreshFailed, r.Step)

	h := newCheckRig(t)
	h.terminal = nil
	h.m.active = func(context.Context) (bool, error) { return len(h.written) > 0, nil }
	stopping, stop := context.WithCancel(context.Background())
	stop()
	res := h.run(stopping, nil)
	assert.True(t, res.Detached, "[AC-038] a stopping agent keeps the marker and the host key and sends no result")
	assert.Empty(t, res.Reason)
}
