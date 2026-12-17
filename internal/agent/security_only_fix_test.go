package agent

// Tests of the fix round after the security review of slice 9 (S9-03, S9-04, S9-12):
// the agent's own limit against the longest run, and the recovery of a command of a
// new mode from the plan records only.

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// S9-03, C37: the agent waits at least as long as the longest run that ends by
// itself, and its limit leaves the server's slack below the server's deadline.
func TestSecurityOnly_PD_AC063_S903_TheAgentWaitsLongerThanTheLongestRun(t *testing.T) {
	assert.GreaterOrEqual(t, newModeAgentHardMax, maintenance.PlanRunEndsByItself(),
		"[AC-063] the agent must not give up on a run that root can still finish and verify")
	assert.Less(t, newModeAgentHardMax, maintenance.PlanUnitLimit,
		"[AC-063] the agent's limit is below the unit's own end, which still ends a run for good")
	assert.LessOrEqual(t, newModeAgentHardMax+models.DeadlineSlack, models.ExecDeadline(models.ActionOSUpdate, 1),
		"[AC-063] the server's deadline stays 5 minutes behind the agent's limit")
	assert.Greater(t, newModeAgentHardMax, models.AgentHardMax(models.ActionOSUpdate, 1),
		"[AC-063] the limit of the old modes is the shorter one and is left as it is")

	h := newLifecycleHarness(t)
	for mode, want := range map[string]time.Duration{"security_only": newModeAgentHardMax, "full": models.AgentHardMax(models.ActionOSUpdate, 1)} {
		cr := h.a.newCmdRun(models.CommandPayload{CommandID: idA, Action: models.ActionOSUpdate, Params: map[string]interface{}{"mode": mode}})
		deadline, ok := cr.ctx.Deadline()
		cr.cancel()
		require.True(t, ok)
		assert.InDelta(t, float64(want), float64(time.Until(deadline)), float64(time.Minute), "[AC-063] limit of mode %s", mode)
	}
}

// S9-04, C38 window 1: the agent restarts after the unit was started and before the
// helper wrote its first record. The marker keeps the mode, so the run is observed
// in the plan records and root's own record is reported, not "outcome unknown".
func TestRecoverInterruptedCommands_PD_AC051_S904_ARunNotYetBegunIsObservedInThePlanRecords(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.running = maintenance.PlanRunning{}
	g.publishAfter = 3
	g.m.active = func(context.Context) (bool, error) { return true, nil }
	g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, Mode: models.OSUpdateModeSecurityOnly, StartedAt: h.clk.Now()}))
	h.a.recoverInterruptedCommands(context.Background())
	h.wait()
	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-051] root's record is the result: %s", r.Message)
	assert.Equal(t, models.PatchStepInstalled, r.Step)
	assert.Empty(t, g.written, "[AC-051] a recovery never writes a request")
	assert.Empty(t, g.commands, "[AC-051] and never starts the unit")
}

// S9-04, C38 window 2: the record is finished between the two looks of the recovery
// (the finished record, then running.json) while the unit is idle. A second look for
// the finished record finds it.
func TestRecoverInterruptedCommands_PD_AC051_S904_ARecordWrittenBetweenTheTwoLooksIsReported(t *testing.T) {
	for name, mode := range map[string]string{"marker with its mode": models.OSUpdateModeSecurityOnly, "marker without a mode": ""} {
		t.Run(name, func(t *testing.T) {
			g := newSecurityRig(t, nil)
			g.running = maintenance.PlanRunning{}
			g.m.active = func(context.Context) (bool, error) { return false, nil }
			g.m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
			var looks atomic.Int32
			g.m.check.planTerminal = func(string) (maintenance.PlanRecord, error) {
				if looks.Add(1) < 2 {
					return maintenance.PlanRecord{}, os.ErrNotExist
				}
				return *g.terminal, nil
			}
			h := newLifecycleHarness(t)
			h.a.maintenanceClient = g.m
			require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, Mode: mode, StartedAt: h.clk.Now()}))
			h.a.recoverInterruptedCommands(context.Background())
			h.wait()
			r := h.resultFor(idA)
			assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-051] root's record is the result, not an unknown outcome: %s", r.Message)
			assert.Equal(t, models.PatchStepInstalled, r.Step)
		})
	}
}

// S9-04: a marker of a new mode is never recovered from the old store, even when the
// old store has a current record with the same ID.
func TestRecoverInterruptedCommands_PD_AC051_S904_ANewModeNeverReadsTheOldStore(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	g.running = maintenance.PlanRunning{}
	g.m.active = func(context.Context) (bool, error) { return false, nil }
	oldCalls := 0
	g.m.current = func() (maintenance.Record, error) { oldCalls++; return maintenance.Record{}, os.ErrNotExist }
	h := newLifecycleHarness(t)
	h.a.maintenanceClient = g.m
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSUpdate, Mode: models.OSUpdateModeSecurityOnly, StartedAt: h.clk.Now()}))
	h.a.recoverInterruptedCommands(context.Background())
	h.wait()
	assert.Zero(t, oldCalls, "[AC-051] the old store is not asked for a command of a new mode")
	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.ReasonRestarted, r.Reason, "[AC-051] with no record anywhere the restart is reported, and nothing is claimed")
}

// The marker keeps the mode of a command of a new mode, and only of those.
func TestMarkerMode_PD_AC051_S904_OnlyNewModesAreRecorded(t *testing.T) {
	assert.Equal(t, "security_only", markerMode(securityPayload(map[string]interface{}{"mode": "security_only"})))
	assert.Empty(t, markerMode(securityPayload(map[string]interface{}{"mode": "full"})))
	assert.Empty(t, markerMode(securityPayload(nil)))
	assert.Empty(t, markerMode(models.CommandPayload{Action: models.ActionOSCheckUpdates, Params: map[string]interface{}{"mode": "security_only"}}))
}

// S9-12: after a run without a result the advice is Repair package state: Check now
// is refused until a repair or Patch everything has run.
func TestSecurityOnly_PD_AC063_S912_TheAdviceAfterAKilledRunIsRepair(t *testing.T) {
	for _, text := range []string{noResultText(maintenance.PlanModeSecurityOnly), timeoutText(maintenance.PlanModeSecurityOnly)} {
		assert.Contains(t, text, "Repair package state", "[AC-063] %q", text)
		assert.NotContains(t, text, "Check now", "[AC-063] %q", text)
	}
}

// deadlineOnce makes the first wait of the rig end with the command's deadline and
// every later wait pass, as the clock of a real unit would.
func deadlineOnce(g *checkRig) {
	first := true
	g.m.wait = func(ctx context.Context) error {
		if first {
			first = false
			return context.DeadlineExceeded
		}
		g.polls.Add(1)
		return ctx.Err()
	}
}

// S9-14: a Security only run whose own agent limit passed while root finishes is
// still observed for a short, fixed time. When root's record appears, the result is
// reported and nothing stays detached, so the host key is freed without a restart.
func TestSecurityOnly_PD_AC051_S914_ARecordThatAppearsAfterTheLimitIsReported(t *testing.T) {
	g := newSecurityRig(t, nil)
	deadlineOnce(g)
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.False(t, r.Detached, "[AC-051] a record that appears in the look after the limit ends the command")
	assert.Equal(t, models.ResultStatusSuccess, r.Status, r.Message)
	assert.Equal(t, models.PatchStepInstalled, r.Step, "[AC-051] it is root's result, not a made-up one")
}

// S9-14: the unit is idle and left no record: the command is reported as ended
// without a result, with the advice to repair, and is not detached.
func TestSecurityOnly_PD_AC051_S914_AnIdleUnitWithoutARecordEndsTheCommandAfterTheLimit(t *testing.T) {
	g := newSecurityRig(t, nil)
	g.terminal = nil
	deadlineOnce(g)
	r := g.runSecurity(context.Background(), map[string]interface{}{"mode": "security_only"})
	assert.False(t, r.Detached, "[AC-051] an idle unit without a record frees the command")
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Contains(t, r.Message, "Repair package state", "[AC-051] and says what to do")
}

// S9-14: the look after the limit is bounded. A unit that never answers hands the
// command back as detached once the look is over, and a stop of the agent ends it at
// once. The bound is the one in security_only.go.
func TestSecurityOnly_PD_AC051_S914_TheLookAfterTheLimitIsBounded(t *testing.T) {
	assert.GreaterOrEqual(t, newModeAgentHardMax+detachedObserveGrace, maintenance.PlanUnitLimit+90*time.Second,
		"[AC-051] the look covers the stop time of the unit")
	assert.LessOrEqual(t, newModeAgentHardMax+detachedObserveGrace, models.ExecDeadline(models.ActionOSUpdate, 1),
		"[AC-051] and ends before the server's own deadline")

	old := detachedObserveGrace
	detachedObserveGrace = 50 * time.Millisecond
	defer func() { detachedObserveGrace = old }()
	g := newSecurityRig(t, nil)
	g.terminal = nil
	g.m.wait = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	r := g.runSecurity(ctx, map[string]interface{}{"mode": "security_only"})
	assert.True(t, r.Detached, "[AC-051] a unit that never answers is handed back after the look")
	assert.Less(t, time.Since(started), 5*time.Second, "[AC-051] and the look is short")
}
