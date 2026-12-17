package agent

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

// Added by QA Engineer (PATCH-DASH-001 slice 6).

// publishAfterPolls makes the record of idA appear on the n-th look.
func publishAfterPolls(m *maintenanceClient, rec *maintenance.PlanRecord, n int32) *atomic.Int32 {
	var looks atomic.Int32
	m.check.planTerminal = func(string) (maintenance.PlanRecord, error) {
		if looks.Add(1) < n {
			return maintenance.PlanRecord{}, os.ErrNotExist
		}
		return *rec, nil
	}
	return &looks
}

// Covers AC-038, AC-079: the agent stopped while the helper's unit was still working. On start
// the marker is found, the unit is active and the record is not there yet: the result is observed
// and reported, the host key is released.
func TestCheckNow_PD_AC038_RestartWhileTheUnitStillRunsObservesTheRecord(t *testing.T) {
	h := newLifecycleHarness(t)
	m := lifecycleCheckClient(h, nil)
	m.active = func(context.Context) (bool, error) { return true, nil }
	looks := publishAfterPolls(m, refreshedRecord(), 4)
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())
	h.a.cmdWG.Wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-038] a unit that is still running is observed, not reported as restarted")
	assert.Equal(t, "refreshed", r.Step)
	assert.GreaterOrEqual(t, looks.Load(), int32(4))
	_, held := h.a.locks.Holder(models.TargetKeyHost)
	assert.False(t, held, "[AC-038] the recovery releases the host key")
}

// Covers AC-079: a running.json of another command and an idle unit is no trace of this command.
func TestCheckNow_PD_AC079_RunningRecordOfAnotherCommandIsNoTrace(t *testing.T) {
	h := newLifecycleHarness(t)
	m := lifecycleCheckClient(h, nil)
	other := refreshedRecord()
	other.CommandID, other.Outcome, other.FinishedAt, other.Result, other.Phase = idB, "running", nil, "", "refresh"
	m.check.planRunning = func() (maintenance.PlanRunning, error) {
		return maintenance.PlanRunning{Present: true, Parsed: true, Record: *other, Start: other.StartedAt}, nil
	}
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())

	r := h.resultFor(idA)
	assert.Equal(t, models.ReasonRestarted, r.Reason)
	assert.Equal(t, models.ResultStatusError, r.Status)
}

// Covers AC-051, AC-038: a result that is already queued is not produced a second time by the recovery.
func TestCheckNow_PD_AC051_RestartAfterTheResultWasQueuedReportsNothingTwice(t *testing.T) {
	h := newLifecycleHarness(t)
	lifecycleCheckClient(h, refreshedRecord())
	require.NoError(t, h.a.out.Add(models.CommandResult{CommandID: idA, Status: models.ResultStatusSuccess, Step: "refreshed", Message: "first"}))
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())
	h.a.cmdWG.Wait()

	n := 0
	for _, e := range h.a.out.Snapshot() {
		if e.CommandID == idA {
			n++
			assert.Equal(t, "first", e.Result.Message, "[AC-051] the queued result is not replaced")
		}
	}
	assert.Equal(t, 1, n)
	_, marked := h.a.inflight.Get(idA)
	assert.False(t, marked, "[AC-051] the marker is dropped")
}

// Covers AC-065 (R18 before any request): the limit is read from the clock of the agent, so a
// start 59:59 ago counts and one 60:00 ago does not (both sides of the boundary).
func TestCheckNow_PD_AC065_RunLimitBoundaryOfTheAgentCount(t *testing.T) {
	now := newCheckRig(t).clk.Now()
	build := func(oldest time.Duration) *checkRig {
		g := newCheckRig(t)
		g.starts = append(g.starts, now.Add(-oldest))
		for i := 0; i < 11; i++ {
			g.starts = append(g.starts, now.Add(-time.Duration(i+1)*time.Minute))
		}
		return g
	}
	t.Run("[AC-065] the oldest start 59:59 ago still counts: refused, and the wait is one minute", func(t *testing.T) {
		g := build(time.Hour - time.Second)
		r := g.run(context.Background(), nil)
		assert.Equal(t, models.RefusedRunLimit, r.Step)
		assert.Contains(t, r.Message, "Try again in 1 minute.")
	})
	t.Run("[AC-065] the oldest start 60:00 ago no longer counts: accepted", func(t *testing.T) {
		g := build(time.Hour)
		assert.Equal(t, models.ResultStatusSuccess, g.run(context.Background(), nil).Status)
	})
}

// Covers AC-026, ADD S6-02 (amended 2026-12-16): "No answer, never cached: the 5 s limit, a signal, a
// cancelled caller, any other start error." A question to the helper that got no answer (here: it
// times out once) must not make the next Check now, or the next report, say that the helper is too
// old for ten minutes. Was DEFECT QA6-D2 (fixed): before the fix this test failed, because the failed
// question is kept for extraFactsTTL.
func TestCheckNow_PD_AC026_ANoAnswerFromTheHelperIsNeverKept(t *testing.T) {
	g := newCheckRig(t)
	asks := 0
	g.m.capabilities = func(context.Context) ([]byte, error) {
		asks++
		if asks == 1 {
			return nil, context.DeadlineExceeded // the 5 s limit of the question
		}
		return capsText("1,2,3"), nil
	}
	first := g.run(context.Background(), nil)
	assert.NotEqual(t, models.RefusedHelperTooOld, first.Step, "[AC-026] a helper that did not answer is not 'too old' (the amended text asks for step precheck)")
	g.clk.Advance(time.Minute)
	second := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusSuccess, second.Status, "[AC-026] the next Check now asks again and runs; got step %q: %s", second.Step, second.Message)
}

// Covers AC-038, ADD S6-03 (amended 2026-12-16): when the agent's own context ends (the agent is being
// stopped) after the request was written, the observer must detach: keep the marker and the host key,
// send no result, so that the next start finds the record. Was DEFECT QA6-D3 (fixed): before the fix this test failed on the
// current commit, because observeCheck reports an error result ("timed out" or "shutdown") for a
// check that the helper may still finish, and the later real result is lost.
func TestCheckNow_PD_AC038_AStoppingAgentDetachesAndSendsNoResult(t *testing.T) {
	g := newCheckRig(t)
	g.publishAfter = 1 << 30 // the record never appears while the test runs
	ctx, cancel := context.WithCancel(context.Background())
	g.m.wait = func(c context.Context) error { cancel(); return c.Err() }
	res := g.run(ctx, nil)
	assert.True(t, res.Detached, "[AC-038] a stopping agent detaches; got status %q reason %q step %q", res.Status, res.Reason, res.Step)
}
