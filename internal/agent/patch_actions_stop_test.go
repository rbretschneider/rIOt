package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 6, fix round (ADD "Code review of slice 6"): S6-02 the capability
// question, S6-03 the agent stop, S6-06 the records directory, and the two agent mutants A15
// (hold barrier) and A16 (write error) that the QA report named.

func stampApt(a *Agent, ctx context.Context) *models.UpdateInfo {
	info := &models.UpdateInfo{PackageManager: "apt"}
	a.stampPatchActions(ctx, info)
	return info
}

// exitedBySelf returns the error of a real process that exits with code 2 on its own: the test
// binary itself, started with a flag it does not know.
func exitedBySelf(t *testing.T) error {
	t.Helper()
	err := exec.Command(os.Args[0], "-test.no-such-flag").Run()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.True(t, exit.Exited(), "the helper stand-in must exit by itself")
	return err
}

func TestHelperCapabilities_PD_AC026_OnlyARealAnswerIsKept(t *testing.T) {
	selfExit := exitedBySelf(t)
	for _, tc := range []struct {
		name string
		err  error
		kept bool
	}{
		{"it printed its text", nil, true},
		{"it exited by itself with code 2", selfExit, true},
		{"it is provably absent", helperAnswerError{errors.New("no such file")}, true},
		{"the 5 second limit", context.DeadlineExceeded, false},
		{"a signal", errors.New("signal: killed"), false},
		{"any other start error", errors.New("fork/exec: resource temporarily unavailable"), false},
	} {
		t.Run("[AC-026] "+tc.name, func(t *testing.T) {
			rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
			clk := newFakeClock()
			rig.a.clk = clk
			rig.client.capabilities = func(context.Context) ([]byte, error) {
				rig.capCalls.Add(1)
				if tc.err != nil {
					return nil, tc.err
				}
				return capsText("1,2,3"), nil
			}
			_, _, answered := rig.a.helperCapabilities(context.Background(), true)
			assert.Equal(t, tc.kept, answered, "answered")
			_, _, _ = rig.a.helperCapabilities(context.Background(), true)
			if tc.kept {
				assert.EqualValues(t, 1, rig.capCalls.Load(), "[AC-026] a real answer is cached for ten minutes")
			} else {
				assert.EqualValues(t, 2, rig.capCalls.Load(), "[AC-026] no answer is never cached: a command asks again")
			}
		})
	}
}

func TestHelperCapabilities_PD_AC026_ATimeoutThenAHealthyHelperNeverReportsTooOld(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
	clk := newFakeClock()
	rig.a.clk = clk
	asks := 0
	rig.client.capabilities = func(context.Context) ([]byte, error) {
		asks++
		if asks == 1 {
			return nil, context.DeadlineExceeded
		}
		return capsText("1,2,3"), nil
	}
	first := stampApt(rig.a, context.Background())
	assert.Equal(t, models.PatchActionList{"check", "security_only"}, *first.PatchActions, "[AC-026] no answer: root decides again, so the report lists what this agent sends")
	clk.Advance(capsReportPause)
	second := stampApt(rig.a, context.Background())
	assert.Equal(t, models.PatchActionList{"check", "agent_security_only"}, *second.PatchActions)
	assert.Equal(t, 2, asks, "[AC-026] the next report after 60 s asks again")
}

func TestHelperCapabilities_PD_AC026_ATimeoutAfterARealAnswerKeepsTheAnswer(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
	clk := newFakeClock()
	rig.a.clk = clk
	fail := false
	rig.client.capabilities = func(context.Context) ([]byte, error) {
		if fail {
			return nil, context.DeadlineExceeded
		}
		return capsText("1,2"), nil
	}
	info := stampApt(rig.a, context.Background())
	assert.Empty(t, *info.PatchActions, "an old helper answered: nothing is announced")
	clk.Advance(extraFactsTTL + time.Second)
	fail = true
	info = stampApt(rig.a, context.Background())
	assert.Empty(t, *info.PatchActions, "[AC-026] the last real answer for the same signature is used, whatever its age")
	rig.sig = "another-file"
	info = stampApt(rig.a, context.Background())
	assert.Equal(t, models.PatchActionList{"check", "security_only"}, *info.PatchActions, "[AC-026] an answer for another file signature does not match")
}

func TestHelperCapabilities_PD_AC026_TenReportsInSixtySecondsAskOnce(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
	clk := newFakeClock()
	rig.a.clk = clk
	rig.client.capabilities = func(context.Context) ([]byte, error) {
		rig.capCalls.Add(1)
		return nil, errors.New("signal: killed")
	}
	for i := 0; i < 10; i++ {
		stampApt(rig.a, context.Background())
		clk.Advance(5 * time.Second)
	}
	assert.EqualValues(t, 1, rig.capCalls.Load(), "[AC-026] ten reports in 50 seconds ask the helper once")
	clk.Advance(capsReportPause)
	stampApt(rig.a, context.Background())
	assert.EqualValues(t, 2, rig.capCalls.Load(), "[AC-026] and again after 60 seconds")
}

func TestHelperCapabilities_PD_AC026_AnEmptySignatureNeverMatchesAnEarlierAnswer(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
	clk := newFakeClock()
	rig.a.clk = clk
	rig.sig = ""
	fail := false
	rig.client.capabilities = func(context.Context) ([]byte, error) {
		if fail {
			return nil, context.DeadlineExceeded
		}
		return capsText("1,2"), nil
	}
	stampApt(rig.a, context.Background())
	fail = true
	info := stampApt(rig.a, context.Background())
	assert.Equal(t, models.PatchActionList{"check", "security_only"}, *info.PatchActions, "[AC-026] with no signature an earlier answer cannot be trusted to be for this file")
}

func TestExtraRootFacts_PD_AC026_ANoAnswerHidesNothingForLongAndIsNotKept(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), enabledCommands())
	clk := newFakeClock()
	rig.a.clk = clk
	asks := 0
	rig.client.capabilities = func(context.Context) ([]byte, error) {
		asks++
		if asks == 1 {
			return nil, context.DeadlineExceeded
		}
		return capsText("1,2,3"), nil
	}
	first := rig.a.extraRootFacts(context.Background())
	assert.False(t, first.capsOK, "[AC-026] without an answer DietPi is unsupported_helper for this report")
	clk.Advance(capsReportPause)
	second := rig.a.extraRootFacts(context.Background())
	assert.True(t, second.capsOK, "[AC-026] the failed question was not kept in the facts")
}

// Covers AC-038 (ADD S6-03): everything after the request is written ends in Detached when the
// agent stops, the start of the unit included; the marker and the host key stay.
func TestCheckNow_PD_AC038_AStopDuringTheStartOfTheUnitDetaches(t *testing.T) {
	g := newCheckRig(t)
	ctx, stop := context.WithCancel(context.Background())
	g.a.runner = func(context.Context, string, ...string) ([]byte, error) {
		stop()
		return nil, errors.New("context canceled")
	}
	res := g.run(ctx, nil)
	assert.True(t, res.Detached, "[AC-038] a stop during systemctl start keeps the marker; got %q %q", res.Step, res.Message)
	assert.Len(t, g.written, 1, "the request was written before the stop")
}

func TestCheckNow_PD_AC038_AFailedStartWithoutAStopIsAPrecheckFailure(t *testing.T) {
	g := newCheckRig(t)
	g.a.runner = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("sudo: a password is required")
	}
	res := g.run(context.Background(), nil)
	assert.False(t, res.Detached)
	assert.Equal(t, models.StepPrecheck, res.Step)
}

// Covers AC-038, AC-040 (ADD S6-03): after a restart the finished record is looked for once more
// when the unit is idle, before the command is reported as restarted.
func TestCheckNow_PD_AC038_RecordWrittenBetweenTheTwoLooksIsFound(t *testing.T) {
	h := newLifecycleHarness(t)
	m := lifecycleCheckClient(h, nil)
	var looks atomic.Int32
	rec := refreshedRecord()
	m.check.planTerminal = func(string) (maintenance.PlanRecord, error) {
		if looks.Add(1) < 2 {
			return maintenance.PlanRecord{}, os.ErrNotExist
		}
		return *rec, nil
	}
	m.active = func(context.Context) (bool, error) { return false, nil }
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())
	h.a.cmdWG.Wait()

	r := h.resultFor(idA)
	assert.Equal(t, models.ResultStatusSuccess, r.Status, "[AC-038] the record that appeared between the looks is the answer, not 'restarted'")
	assert.Equal(t, "refreshed", r.Step)
}

// Covers AC-038 (ADD S6-03): recovered results are reported as recorded, a failed refresh and an
// interrupted one included.
func TestCheckNow_PD_AC038_RestartReportsTheRecordAsItWasWritten(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*maintenance.PlanRecord)
		status string
		step   string
		reason string
	}{
		{"failed refresh", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.ExitCode, r.Summary = "error", "failed", 100, "A package list could not be refreshed."
		}, models.ResultStatusError, "refresh_failed", ""},
		{"interrupted", func(r *maintenance.PlanRecord) {
			r.Outcome, r.Result, r.Summary = "interrupted", "interrupted", "The check was interrupted."
		}, models.ResultStatusError, "refresh_failed", models.ReasonRestarted},
	} {
		t.Run("[AC-038] "+tc.name, func(t *testing.T) {
			h := newLifecycleHarness(t)
			rec := refreshedRecord()
			tc.mutate(rec)
			lifecycleCheckClient(h, rec)
			require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))
			h.a.recoverInterruptedCommands(context.Background())
			h.a.cmdWG.Wait()
			r := h.resultFor(idA)
			assert.Equal(t, tc.status, r.Status)
			assert.Equal(t, tc.step, r.Step)
			assert.Equal(t, tc.reason, r.Reason)
		})
	}
}

// Covers AC-038 (ADD S6-03): a second stop during the recovery keeps the marker and the host key,
// and sends nothing.
func TestCheckNow_PD_AC038_ASecondStopDuringTheRecoveryKeepsTheMarker(t *testing.T) {
	h := newLifecycleHarness(t)
	m := lifecycleCheckClient(h, nil)
	m.active = func(context.Context) (bool, error) { return true, nil }
	m.wait = func(ctx context.Context) error { h.a.cmdCancel(); return ctx.Err() }
	require.NoError(t, h.a.inflight.Put(idA, inflightMarker{Action: models.ActionOSCheckUpdates, StartedAt: h.clk.Now()}))

	h.a.recoverInterruptedCommands(context.Background())
	h.a.cmdWG.Wait()

	assert.False(t, h.a.out.Has(idA), "[AC-038] a stopped recovery sends no result")
	_, marked := h.a.inflight.Get(idA)
	assert.True(t, marked, "[AC-038] the marker stays for the next start")
	holder, held := h.a.locks.Holder(models.TargetKeyHost)
	assert.True(t, held, "[AC-038] the host key stays: %q", holder)
}

// Covers AC-038, AC-053 (ADD S6-06): Check now looks at the records directory before it writes
// the request. Missing gives R3, unsafe or damaged gives a precheck, an account that cannot look
// leaves the decision to root.
func TestCheckNow_PD_AC053_TheRecordsDirectoryIsCheckedBeforeTheRequest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		report  maintenance.PlanDirReport
		step    string
		message string
		written int
	}{
		{"missing", maintenance.PlanDirReport{State: maintenance.PlanDirMissing}, models.RefusedHelperTooOld, models.RefusalMessage(models.RefusedHelperTooOld, 0, nil), 0},
		{"unsafe", maintenance.PlanDirReport{State: maintenance.PlanDirUnsafe, Detail: "root state must be root:riot 0750"}, models.StepPrecheck, "The records directory of the new actions needs review by root. Run riot-agent doctor.", 0},
		{"unreadable for this account", maintenance.PlanDirReport{State: maintenance.PlanDirUnreadable}, "refreshed", "", 1},
		{"in use", maintenance.PlanDirReport{State: maintenance.PlanDirInUse}, "refreshed", "", 1},
		{"usable", maintenance.PlanDirReport{State: maintenance.PlanDirUsable, Records: 2}, "refreshed", "", 1},
	} {
		t.Run("[AC-053] "+tc.name, func(t *testing.T) {
			g := newCheckRig(t)
			g.m.check.planDir = func() maintenance.PlanDirReport { return tc.report }
			r := g.run(context.Background(), nil)
			assert.Equal(t, tc.step, r.Step)
			if tc.message != "" {
				assert.Equal(t, tc.message, r.Message)
			}
			assert.Len(t, g.written, tc.written)
			if tc.written == 0 {
				assert.Empty(t, g.commands, "nothing is started")
			}
		})
	}
}

// Covers AC-038, AC-079 (mutant A15): a hold manager that cannot drain stops the check before
// any request is written.
func TestCheckNow_PD_AC038_AHoldThatDoesNotDrainStopsTheCheckBeforeTheRequest(t *testing.T) {
	g := newCheckRig(t)
	g.a.holdMgr = newHoldManagerThatCannotDrain(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := g.run(ctx, nil)
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Contains(t, r.Message, "hold reconciliation did not drain")
	assert.Empty(t, g.written, "[AC-038] no request without the barrier")
}

// Covers AC-038 (mutant A16): an error while the request is written ends the command and starts
// nothing.
func TestCheckNow_PD_AC038_AWriteErrorEndsTheCommandAndStartsNothing(t *testing.T) {
	g := newCheckRig(t)
	g.m.check.writePlan = func(maintenance.PlanRequest) error { return errors.New("no space left on device") }
	r := g.run(context.Background(), nil)
	assert.Equal(t, models.ResultStatusError, r.Status)
	assert.Equal(t, models.StepPrecheck, r.Step)
	assert.Contains(t, r.Message, "cannot persist maintenance request")
	assert.Empty(t, g.commands, "[AC-038] the unit is not started when the request was not written")
}

// newHoldManagerThatCannotDrain returns a hold manager whose reconciliation is in progress and
// does not end during the test, so MaintenanceBarrier waits until its context ends.
func newHoldManagerThatCannotDrain(t *testing.T) *collectors.HoldManager {
	t.Helper()
	hm := collectors.NewHoldManager(true, filepath.Join(t.TempDir(), "holds.json"), "")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hm.SetRunner(func(context.Context, string, ...string) ([]byte, error) {
		once.Do(func() { close(entered); <-release })
		return nil, nil
	})
	done := make(chan struct{})
	go func() { hm.Reconcile(context.Background(), "apt", []string{"linux-image-amd64"}); close(done) }()
	<-entered
	t.Cleanup(func() { close(release); <-done })
	return hm
}
