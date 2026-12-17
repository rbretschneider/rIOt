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

// PATCH-DASH-001 slice 6: Check now through the command lifecycle (marker, lock,
// recovery, completion).

func lifecycleCheckClient(h *lifecycleHarness, rec *maintenance.PlanRecord) *maintenanceClient {
	m, _ := maintenanceFixture()
	m.current = func() (maintenance.Record, error) { return maintenance.Record{}, os.ErrNotExist }
	m.capabilities = func(context.Context) ([]byte, error) { return capsText("1,2,3"), nil }
	m.signature = func() string { return "sig" }
	m.wait = func(context.Context) error { return nil }
	m.check = checkPlanSeams{
		writePlan: func(maintenance.PlanRequest) error { return nil },
		planTerminal: func(string) (maintenance.PlanRecord, error) {
			if rec == nil {
				return maintenance.PlanRecord{}, os.ErrNotExist
			}
			return *rec, nil
		},
		planRunning: func() (maintenance.PlanRunning, error) { return maintenance.PlanRunning{}, nil },
		runStarts:   func() ([]time.Time, error) { return nil, nil },
		runLimit: func() maintenance.RunLimit {
			return maintenance.RunLimit{Value: 12, Origin: maintenance.RunLimitFromDefault}
		},
		aptPresent: func() bool { return true },
		planDir:    func() maintenance.PlanDirReport { return maintenance.PlanDirReport{State: maintenance.PlanDirUsable} },
	}
	h.a.maintenanceClient = m
	h.a.config.Commands.AllowPatching = true
	h.a.runner = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	return m
}

func TestCheckNow_PD_AC038_RunsThroughTheLifecycleAndReportsItsResult(t *testing.T) {
	h := newLifecycleHarness(t)
	lifecycleCheckClient(h, refreshedRecord())

	h.submit(idA, models.ActionOSCheckUpdates, map[string]interface{}{})
	h.wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, r.Message)
	assert.Equal(t, "refreshed", r.Step)
	assert.Equal(t, "Lists refreshed, nothing installed.", r.Message)
	_, marked := h.a.inflight.Get(idA)
	assert.False(t, marked, "[AC-038] the marker is cleared once the result is queued")
	_, held := h.a.locks.Holder(models.TargetKeyHost)
	assert.False(t, held, "[AC-038] the host key is released")
}

func TestCheckNow_PD_AC038_ARefusalReachesTheServerAsAStep(t *testing.T) {
	h := newLifecycleHarness(t)
	lifecycleCheckClient(h, refreshedRecord())
	h.a.config.Commands.AllowPatching = false

	h.submit(idA, models.ActionOSCheckUpdates, map[string]interface{}{})
	h.wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.RefusedPatchingOff, r.Step, "[AC-026] the refusal code is the step")
}

func TestCheckNow_PD_AC038_ABlockedHostRefusesItWithAConflict(t *testing.T) {
	h := newLifecycleHarness(t)
	m := lifecycleCheckClient(h, refreshedRecord())
	m.active = func(context.Context) (bool, error) { return true, nil }

	h.submit(idA, models.ActionOSCheckUpdates, map[string]interface{}{})
	h.wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ReasonConflict, r.Reason, "[AC-038] a running worker blocks Check now like every other host action")
}

func TestCheckNow_PD_AC038_RestartWithAFinishedRecordReportsItInsteadOfRestarted(t *testing.T) {
	h := newLifecycleHarness(t)
	lifecycleCheckClient(h, refreshedRecord())
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())
	h.a.cmdWG.Wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-038] the helper finished while the agent was down: its record is the answer")
	assert.Equal(t, "refreshed", r.Step)
	_, held := h.a.locks.Holder(models.TargetKeyHost)
	assert.False(t, held, "the recovery releases the host key")
}

func TestCheckNow_PD_AC038_RestartWithNoTraceReportsRestarted(t *testing.T) {
	h := newLifecycleHarness(t)
	lifecycleCheckClient(h, nil)
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.ReasonRestarted, r.Reason, "[AC-038] nothing was started that the agent can find: the generic recovery reports it")
}
