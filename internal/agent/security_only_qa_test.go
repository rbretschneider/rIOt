package agent

// Added by QA Engineer (PATCH-DASH-001 slice 9). Gaps found by changing the code and
// watching the existing tests stay green: the text of the record never reached the
// command result in any assertion, an unsafe records directory, a blocker from an
// unfinished older run, and the recovery of a marker whose plan record is unknown.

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

// Covers AC-029: the text and the output of the record are what the command reports,
// end to end from the helper's record to the result that the server stores.
func TestMapSecurityRecord_PD_AC029_QA_TheTextOfTheRecordIsTheTextOfTheResult(t *testing.T) {
	const installed = "Installed 1 security update. 1 other update was left out: kernel or GPU: linux-image-6.1.0-1-amd64."
	const refusal = "Nothing was installed. The package lists could not be refreshed."
	const failed = "Failed: the install did not succeed. Packages may be partly installed. Use Repair package state, then Check now."
	const nothing = "No security updates are available."
	cases := []struct {
		name       string
		mutate     func(*maintenance.PlanRecord)
		message    string
		keepOutput bool
	}{
		{"installed", func(r *maintenance.PlanRecord) { r.Summary, r.LeftOutCount = installed, 1 }, installed, true},
		{"nothing", func(r *maintenance.PlanRecord) { r.Result, r.Plan, r.Summary = "nothing", nil, nothing }, nothing, false},
		{"refused", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Refusal, r.ExitCode, r.Plan, r.Summary = "error", "refused", models.RefusedRefreshFailed, 1, nil, refusal
		}, refusal, false},
		{"failed", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Step, r.ExitCode, r.Summary = "error", "failed", "install_failed", 1, failed
		}, failed, true},
	}
	for _, tc := range cases {
		rec := securityRecord(tc.mutate)
		require.NoError(t, rec.Validate(), tc.name)
		r := mapPlanRecord(*rec)
		assert.Equal(t, tc.message, r.Message, "[AC-029] %s: the text of the record is the text of the result", tc.name)
		if tc.keepOutput {
			assert.Equal(t, rec.Output, r.Output, "[AC-029] %s: the output is kept for the owner", tc.name)
		} else {
			assert.Empty(t, r.Output, "[AC-029] %s: a run that changed nothing sends no output", tc.name)
		}
	}
	empty := securityRecord(func(r *maintenance.PlanRecord) { r.Summary = "" })
	assert.NotEmpty(t, mapPlanRecord(*empty).Message, "[AC-029] a record without a text still gives a message")
}

// Covers AC-078: records that root must review stop the new action in words, and
// nothing is written or started.
func TestSecurityOnly_PD_AC078_QA_AnUnsafeRecordsDirectoryIsReviewedByRoot(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.m.check.planDir = func() maintenance.PlanDirReport { return maintenance.PlanDirReport{State: maintenance.PlanDirUnsafe} }
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Equal(t, planDirReviewText, r.Message)
	assert.Empty(t, g.written, "[AC-078] nothing is written for an unsafe directory")
	assert.Empty(t, g.commands, "[AC-078] and the unit is not started")
}

// Covers AC-064: an unfinished older run blocks Security only. A repair may take the
// recovery door; Security only never does, because it repairs nothing.
func TestExecuteAction_PD_AC076_QA_AnUnfinishedOlderRunBlocksSecurityOnly(t *testing.T) {
	g := newSecurityRig(t, nil)
	require.Contains(t, g.a.maintenanceBlocker(context.Background()), "did not finish", "the rig must have an unfinished older run")
	payload := securityPayload(map[string]interface{}{"mode": "security_only"})
	res := g.a.executeAction(&cmdRun{a: g.a, ctx: context.Background(), payload: payload, id: idA, action: payload.Action})
	assert.Equal(t, models.ResultStatusError, res.Status)
	assert.Equal(t, models.StepPrecheck, res.Step)
	assert.Equal(t, models.ReasonConflict, res.Reason, "[AC-064] Security only must not run beside an unfinished older run")
	assert.Empty(t, g.written, "[AC-064] no request is written")
	assert.Empty(t, g.commands, "[AC-064] and the unit is not started")
}

// Covers AC-051 and AC-063: a marker of an os_update that the plan directory does not
// know belongs to the old store, even while the unit is running.
func TestRecoverPlanCommand_PD_AC051_QA_AnUnknownIDWhileTheUnitRunsIsLeftToTheOldStore(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	g.running = maintenance.PlanRunning{}
	g.m.active = func(context.Context) (bool, error) { return true, nil }
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m
	assert.False(t, h.a.recoverPlanCommand(idA, inflightMarker{Action: models.ActionOSUpdate}),
		"[AC-063] an os_update the plan directory does not know is the old store's, whatever the unit does")
}

// Covers AC-051 (plan record missing after a restart): the command is reported as
// failed with an unknown outcome. Nothing is requested again and nothing is started.
func TestRecoverInterruptedCommands_PD_AC051_QA_AMissingPlanRecordIsReportedAndNeverRerun(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	g.running = maintenance.PlanRunning{}
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, StartedAt: h.clk.Now()}))
	h.a.recoverInterruptedCommands(context.Background())
	h.wait()
	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusError, r.Status, "[AC-051] a missing record is never a success")
	assert.Equal(t, models.ReasonRestarted, r.Reason)
	assert.Contains(t, r.Message, "outcome unknown", "[AC-051] it must not claim that nothing was installed")
	assert.Empty(t, g.written, "[AC-051] no request is written again")
	assert.Empty(t, g.commands, "[AC-051] and the unit is not started again")
}

// Covers AC-063 (agent stop mid-run, recovery): a run that was cut has a running
// record and no result; after the restart it is reported as not verified, with
// "packages may have changed".
func TestRecoverPlanCommand_PD_AC051_QA_ARunThatEndedWithoutAResultIsReportedAsNotVerified(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	running := securityRecord(func(r *maintenance.PlanRecord) {
		r.Outcome, r.Result, r.FinishedAt, r.Phase, r.Plan, r.Summary, r.Output = "running", "", nil, "install", nil, "", ""
	})
	g.running = maintenance.PlanRunning{Present: true, Parsed: true, Record: *running, Start: start}
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, StartedAt: h.clk.Now()}))
	g.polls.Store(100)
	h.a.recoverInterruptedCommands(context.Background())
	h.wait()
	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.PatchStepVerifyFailed, r.Step, "[AC-063] the step of an unverified end")
	assert.Contains(t, r.Message, "packages may have changed")
	assert.Empty(t, g.written, "[AC-063] a recovery never writes a request")
	assert.Empty(t, g.commands, "[AC-063] and never starts the unit")
}

// Covers AC-063 and S9-03 (limit of the command): when the agent's wait ends at its
// deadline while root may still be installing, no result is made up. The command is
// handed back as detached, marker and host key stay, and root's record is reported
// when it is there (recovery). The deadline itself is longer than the longest run:
// see TestSecurityOnly_PD_AC063_S903_TheAgentWaitsLongerThanTheLongestRun.
func TestSecurityOnly_PD_AC051_QA_ADeadlineHandsTheRunBackAsDetachedAndInventsNoResult(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	g.waitErr = context.DeadlineExceeded
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.True(t, r.Detached, "[AC-063] a wait that ended while root may still install is detached")
	assert.Empty(t, r.Status, "[AC-063] and no status is made up")
	assert.Empty(t, r.Step, "[AC-063] and no step")
}

// Added by QA Engineer, round 3. Covers AC-051 and S9-14: a stop of the agent ends the
// look after the agent's limit at once; the look is never a reason to keep the agent
// from stopping. Without the stop check the look would run for its whole grace.
func TestSecurityOnly_PD_AC051_QA_AStopOfTheAgentEndsTheLookAfterTheLimit(t *testing.T) {
	old := detachedObserveGrace
	detachedObserveGrace = time.Hour
	defer func() { detachedObserveGrace = old }()
	g := newSecurityRig(t, nil)
	g.terminal = nil
	agentCtx, stop := context.WithCancel(context.Background())
	defer stop()
	g.a.cmdCtx = agentCtx
	waits := 0
	g.m.wait = func(ctx context.Context) error {
		waits++
		if waits == 1 {
			return context.DeadlineExceeded // the agent's own limit
		}
		stop() // the agent is stopped while it looks on
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return context.DeadlineExceeded // the look did not end with the stop
		}
	}
	started := time.Now()
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.True(t, r.Detached, "[AC-051] a stop ends the look with the command handed back, and no result is made up")
	assert.Empty(t, r.Status)
	assert.Less(t, time.Since(started), 2*time.Second, "[AC-051] the stop must end the look at once")
}

// Covers AC-051 and S9-14: when the agent itself is stopped, the wait ends and there is
// no second look at all.
func TestSecurityOnly_PD_AC051_QA_AStoppedAgentMakesNoSecondLook(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	waits := 0
	g.m.wait = func(ctx context.Context) error {
		waits++
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := g.runSecurity(ctx, map[string]interface{}{"mode": "security_only"})
	assert.True(t, r.Detached, "[AC-051] a stopped agent hands the command back")
	assert.Equal(t, 1, waits, "[AC-051] and does not look on")
}

// Covers AC-038 and S9-14 (Check now is unchanged): when the wait of Check now ends at the
// agent's limit, there is no look on. The result is the timeout of Check now, which says
// that nothing was installed, and it never reads as a Security only result.
func TestCheckNow_PD_AC038_QA_TheLimitOfCheckNowIsATimeoutWithoutASecondLook(t *testing.T) {
	g := newCheckRig(t)
	g.terminal = nil
	waits := 0
	g.m.wait = func(ctx context.Context) error {
		waits++
		return context.DeadlineExceeded
	}
	r := g.run(context.Background(), map[string]interface{}{})
	assert.Equal(t, 1, waits, "[AC-038] Check now does not look on after its limit")
	assert.False(t, r.Detached)
	assert.Equal(t, models.ReasonTimeout, r.Reason)
	assert.Contains(t, r.Message, "nothing was installed")
}
