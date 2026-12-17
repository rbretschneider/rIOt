package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Check now (PATCH-DASH-001 slice 6, AD-007). The agent refreshes nothing itself:
// it asks the root helper for one refresh with a version 3 request and reports the
// record the helper wrote. Every decision here is advisory and is made again by
// root; the agent only saves a round trip and gives plain words.

// Steps a Check now result can carry besides the refusal codes.
const (
	stepRefreshed     = "refreshed"
	stepRefreshFailed = "refresh_failed"
)

// Words of the two prechecks of Check now that are not refusals of the FRD (ADD S6-02, S6-06).
const (
	helperNoAnswerText = "The maintenance helper did not answer in time. Nothing was refreshed. Try again later."
	planDirReviewText  = "The records directory of the new actions needs review by root. Run riot-agent doctor."
)

// checkPlanSeams are the effects of Check now that a test replaces. A nil member
// reads as "not available": the run is refused or skipped, never guessed.
type checkPlanSeams struct {
	writePlan    func(maintenance.PlanRequest) error
	planTerminal func(string) (maintenance.PlanRecord, error)
	planRunning  func() (maintenance.PlanRunning, error)
	runStarts    func() ([]time.Time, error)
	runLimit     func() maintenance.RunLimit
	aptPresent   func() bool
	planDir      func() maintenance.PlanDirReport
}

func defaultCheckSeams() checkPlanSeams {
	return checkPlanSeams{
		writePlan:    maintenance.WritePlanRequest,
		planTerminal: maintenance.ReadPlanTerminal,
		planRunning:  maintenance.ReadPlanRunning,
		runStarts:    maintenance.RunStartsForAgent,
		runLimit:     maintenance.ReadRunLimit,
		aptPresent:   func() bool { _, err := exec.LookPath("apt-get"); return runtime.GOOS == "linux" && err == nil },
		planDir:      maintenance.InspectPlanDirectory,
	}
}

func (c checkPlanSeams) orDefault() checkPlanSeams {
	d := defaultCheckSeams()
	if c.writePlan != nil {
		d.writePlan = c.writePlan
	}
	if c.planTerminal != nil {
		d.planTerminal = c.planTerminal
	}
	if c.planRunning != nil {
		d.planRunning = c.planRunning
	}
	if c.runStarts != nil {
		d.runStarts = c.runStarts
	}
	if c.runLimit != nil {
		d.runLimit = c.runLimit
	}
	if c.aptPresent != nil {
		d.aptPresent = c.aptPresent
	}
	if c.planDir != nil {
		d.planDir = c.planDir
	}
	return d
}

// checkRefusal is the result of a refused Check now. The step is the refusal code,
// so the dashboard and the server can tell a refusal from a failure.
func checkRefusal(code string, minutes int) commandExecResult {
	return commandExecResult{Status: models.ResultStatusError, Step: code, Message: models.RefusalMessage(code, minutes, nil)}
}

// executeCheckNow runs one os_check_updates command. The order is the design's:
// the closed parameters, then R1 (patching on), R4 (apt), R3 (the helper accepts
// version 3), R18 (the run limit). Then the detached path: a finished result for
// this ID, an idle unit, the hold barrier, the request, the unit, the record.
func (a *Agent) executeCheckNow(cr *cmdRun) commandExecResult {
	ctx, payload := cr.ctx, cr.payload
	if len(payload.Params) != 0 {
		return precheckFailure("os_check_updates takes no parameters")
	}
	if !a.config.Commands.AllowPatching {
		return checkRefusal(models.RefusedPatchingOff, 0)
	}
	seams := a.maintenance().check.orDefault()
	if !seams.aptPresent() {
		return checkRefusal(models.RefusedNotApt, 0)
	}
	caps, ok, answered := a.helperCapabilities(ctx, true)
	if !answered {
		// No answer is not "too old": nothing is written and nothing is kept (S6-02).
		return precheckFailure(helperNoAnswerText)
	}
	if !ok || !helperAccepts(caps, maintenance.PlanVersionCheck) {
		return checkRefusal(models.RefusedHelperTooOld, 0)
	}
	if minutes, limited := a.runLimitWait(seams); limited {
		return checkRefusal(models.RefusedRunLimit, minutes)
	}
	switch seams.planDir().State {
	case maintenance.PlanDirMissing:
		return checkRefusal(models.RefusedHelperTooOld, 0)
	case maintenance.PlanDirUnsafe:
		return precheckFailure(planDirReviewText)
	}
	res := a.runDetachedCheck(ctx, payload, seams)
	if !res.Detached {
		res.postResult = a.triggerTelemetry
	}
	return res
}

// runLimitWait is the agent's own run limit test, with the functions the helper
// uses (AD-006): the limit from the same reader, the starts from both
// directories. It only saves a round trip. If the agent cannot read the limit
// file, or cannot read the history, it says nothing and root decides.
func (a *Agent) runLimitWait(seams checkPlanSeams) (minutes int, limited bool) {
	limit := seams.runLimit()
	if limit.Origin == maintenance.RunLimitUnreadable {
		return 0, false
	}
	starts, err := seams.runStarts()
	if err != nil {
		slog.Debug("check now: run count not available, root decides", "error", err)
		return 0, false
	}
	now := a.clock().Now()
	if maintenance.CountRuns(starts, now) < limit.Value {
		return 0, false
	}
	wait := maintenance.RunLimitWait(starts, now, limit.Value)
	minutes = int((wait + time.Minute - 1) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	return minutes, true
}

func (a *Agent) runDetachedCheck(ctx context.Context, payload models.CommandPayload, seams checkPlanSeams) commandExecResult {
	return a.runDetachedPlan(ctx, maintenance.PlanRequest{Version: maintenance.PlanVersionCheck, CommandID: payload.CommandID, Mode: maintenance.PlanModeCheck}, seams)
}

// runDetachedPlan writes one plan request (Check now or Security only), starts the
// fixed unit and observes the record of that command. The two differ only in the
// request and in how a record is turned into a result.
func (a *Agent) runDetachedPlan(ctx context.Context, req maintenance.PlanRequest, seams checkPlanSeams) commandExecResult {
	if err := maintenance.ValidatePlanRequest(req); err != nil {
		return precheckFailure(err.Error())
	}
	m := a.maintenance()
	if err := m.ready(ctx); err != nil {
		return precheckFailure(fmt.Sprintf("safe apt maintenance unavailable: %v; run the verified root installer and riot-agent doctor", err))
	}
	if old, err := seams.planTerminal(req.CommandID); err == nil {
		return mapPlanRecord(old)
	} else if !os.IsNotExist(err) {
		return precheckFailure("cannot validate previous maintenance result: " + err.Error())
	}
	if active, err := m.active(ctx); err != nil || active {
		return precheckFailure("maintenance unit is busy or unavailable")
	}
	if a.holdMgr != nil {
		if err := a.holdMgr.MaintenanceBarrier(ctx); err != nil {
			return precheckFailure("hold reconciliation did not drain: " + err.Error())
		}
	}
	if err := seams.writePlan(req); err != nil {
		return precheckFailure("cannot persist maintenance request: " + err.Error())
	}
	if _, err := a.runCommand(ctx, "sudo", "-n", "/usr/bin/systemctl", "start", "--no-block", maintenance.UnitName); err != nil {
		if stopped(ctx) {
			return checkDetached()
		}
		return precheckFailure("cannot start fixed maintenance service: " + err.Error())
	}
	return a.observePlan(ctx, req.CommandID, req.Mode, seams)
}

// observeCheckAttempts is how many one-second looks at an idle unit without a
// result pass before the run is reported as ended without a result. The same ten
// as the existing observer.
const observeCheckAttempts = 10

// observeCheck polls the record of one Check now. When the agent's own context ends
// because the agent stops or the command is cancelled, it returns Detached: marker
// and host key stay, no result is sent, and the next start finds the record (S6-03).
// The 9-minute limit of the command is a deadline, not a stop: it gives
// refresh_failed with reason timeout.
func (a *Agent) observeCheck(ctx context.Context, id string, seams checkPlanSeams) commandExecResult {
	return a.observePlan(ctx, id, maintenance.PlanModeCheck, seams)
}

// failedStepOf is the step of a run that ended without a validated record: a
// refresh that failed for Check now, a result that was not verified for Security
// only, whose packages may have changed.
func failedStepOf(mode string) string {
	if mode == maintenance.PlanModeCheck {
		return stepRefreshFailed
	}
	return models.PatchStepVerifyFailed
}

// observePlan is observeCheck for any plan mode.
func (a *Agent) observePlan(ctx context.Context, id, mode string, seams checkPlanSeams) commandExecResult {
	return a.observePlanFrom(ctx, id, mode, seams, false)
}

// observePlanFrom is observePlan. afterDeadline is true in the second look that an
// installing mode gets once its own limit has passed.
func (a *Agent) observePlanFrom(ctx context.Context, id, mode string, seams checkPlanSeams, afterDeadline bool) commandExecResult {
	m := a.maintenance()
	for attempts := 0; ; attempts++ {
		rec, err := seams.planTerminal(id)
		if err == nil {
			return mapPlanRecord(rec)
		} else if !os.IsNotExist(err) {
			slog.Warn("plan run: result inspection failed", "command_id", id, "error", err)
		}
		if run, rerr := seams.planRunning(); rerr == nil && run.Parsed && run.Record.CommandID == id {
			a.notifyProgress(id, models.CommandRunning, run.Record.Phase, nil)
		}
		active, unitErr := m.active(ctx)
		if attempts >= observeCheckAttempts && unitErr == nil && !active {
			return commandExecResult{Status: models.ResultStatusError, Reason: models.ReasonRestarted, Step: failedStepOf(mode),
				Message: noResultText(mode)}
		}
		if err := m.wait(ctx); err != nil {
			// An installing run is root's: whatever ended the agent's wait, root may
			// still finish and verify it, and its record is the result. The command is
			// handed back as detached and recovered, as the full path does (S9-03).
			if mode != maintenance.PlanModeCheck && !stopped(ctx) && !afterDeadline {
				// The agent's own limit passed while the unit may still be inside its
				// stop time. Look on for a short, fixed time: until the record appears or
				// the unit is idle, so that the host key is freed without an agent restart
				// (S9-14). A stop of the agent ends the look at once.
				grace, cancel := context.WithTimeout(a.commandContext(), detachedObserveGrace)
				defer cancel()
				return a.observePlanFrom(grace, id, mode, seams, true)
			}
			if mode != maintenance.PlanModeCheck || stopped(ctx) {
				return checkDetached()
			}
			return commandExecResult{Status: models.ResultStatusError, Reason: models.ReasonTimeout, Step: failedStepOf(mode),
				Message: timeoutText(mode)}
		}
	}
}

// noResultText and timeoutText say what is known when no validated result came:
// for Check now that nothing was installed, for Security only that packages may
// have changed.
func noResultText(mode string) string {
	if mode == maintenance.PlanModeCheck {
		return "maintenance service ended without a validated terminal result; nothing was installed; inspect the root journal"
	}
	return "maintenance service ended without a validated terminal result; packages may have changed; use Repair package state, then inspect the root journal"
}

func timeoutText(mode string) string {
	if mode == maintenance.PlanModeCheck {
		return "the check did not finish in time; nothing was installed"
	}
	return "Security only did not finish in time; packages may have changed; use Repair package state"
}

// mapCheckRecord turns a finished record into a command result. The text of the
// record is root's own and is bounded; it is plain text and the dashboard shows it
// as text.
func mapCheckRecord(rec maintenance.PlanRecord) commandExecResult {
	code := rec.ExitCode
	r := commandExecResult{Status: models.ResultStatusError, Message: rec.Summary, ExitCode: &code, Output: rec.Output, Step: stepRefreshFailed}
	switch {
	case rec.Outcome == "success" && rec.Result == maintenance.PlanResultRefreshed:
		r.Status, r.Step = models.ResultStatusSuccess, stepRefreshed
	case rec.Result == maintenance.PlanResultRefused:
		r.Step = models.SanitizeStep(rec.Refusal)
		r.Output = ""
	case rec.Outcome == "interrupted":
		r.Reason = models.ReasonRestarted
	}
	if r.Message == "" {
		r.Message = "Check now " + rec.Outcome + " at " + rec.Phase
	}
	return r
}

// planRunningBlocker is the part of the blocker that reads running.json of the new
// records directory (AD-006). A parsed record of Check now blocks nothing: a refresh
// changes no package. A parsed record of an installing mode that never finished
// blocks like an unfinished version 1 or 2 run, until a later full run has finished
// (that run repairs what the stopped one left, and it is the recovery the message
// names). A file
// that cannot be parsed blocks until a version 1 or 2 run that started later has
// finished, with its file time standing for its start, so neither an old helper
// nor a damaged file can block the agent for good. Failing to look at the
// directory blocks nothing: the helper refuses its own new actions when it cannot.
func (a *Agent) planRunningBlocker(m *maintenanceClient, record maintenance.Record, recordErr error) string {
	seams := m.check.orDefault()
	run, err := seams.planRunning()
	if err != nil {
		slog.Warn("check now: cannot inspect the plan records directory", "error", err)
		return ""
	}
	if !run.Present {
		return ""
	}
	if run.Parsed {
		if run.Record.Mode == maintenance.PlanModeCheck || run.Record.Terminal() {
			return ""
		}
		if recordErr == nil && record.Terminal() && record.StartedAt.After(run.Record.StartedAt) {
			return ""
		}
		return "a Security only run did not finish; use Patch everything to recover"
	}
	if recordErr == nil && record.Terminal() && record.StartedAt.After(run.Start) {
		return ""
	}
	return "a new-style maintenance record could not be read; run os_update to recover"
}

// recoverCheckCommand picks up a Check now that was running when the agent
// stopped, as recoverMaintenanceCommand does for os_update: when the helper wrote
// a record for the ID, or its unit is still running, the result is observed and
// reported instead of "restarted". Otherwise it returns false and the generic
// recovery reports the restart. A finished result is never re-requested.
func (a *Agent) recoverCheckCommand(id string, marker inflightMarker) bool {
	return a.recoverPlanCommand(id, marker)
}

// recoverPlanCommand is recoverCheckCommand for any plan mode. An os_update marker
// is recovered here only when the plan records directory knows its ID; otherwise
// it is the old store's, and recoverMaintenanceCommand decides.
func (a *Agent) recoverPlanCommand(id string, marker inflightMarker) bool {
	m := a.maintenance()
	if !m.present() {
		return false
	}
	seams := m.check.orDefault()
	known := false
	newMode := models.IsNewOSUpdateMode(marker.Mode)
	mode := maintenance.PlanModeCheck
	if newMode {
		mode = marker.Mode
	}
	if rec, err := seams.planTerminal(id); err == nil {
		known, mode = true, rec.Mode
	} else if run, rerr := seams.planRunning(); rerr == nil && run.Parsed && run.Record.CommandID == id {
		known, mode = true, run.Record.Mode
	}
	if !known && marker.Action != models.ActionOSCheckUpdates && !newMode {
		return false
	}
	if !known {
		if active, err := m.active(a.commandContext()); err != nil || !active {
			// The unit is idle: look once more for the finished record, which can have been
			// written between the two looks, before the command is reported as restarted.
			term, terr := seams.planTerminal(id)
			if terr != nil {
				return false
			}
			mode = term.Mode
		}
	}
	if a.out.Has(id) {
		_ = a.inflight.Remove(id)
		return true
	}
	if _, _, ok := a.locks.TryLockAll([]string{models.TargetKeyHost}, id, marker.Action); !ok {
		return true
	}
	a.cmdWG.Add(1)
	go func() {
		defer a.cmdWG.Done()
		cr := a.newCmdRun(models.CommandPayload{CommandID: id, Action: marker.Action})
		defer cr.cancel()
		cr.start = marker.StartedAt
		res := a.observePlan(cr.ctx, id, mode, seams)
		a.completeCommand(cr, res)
		if res.Detached {
			// A second stop: marker and host key stay for the next start.
			return
		}
		a.locks.Unlock([]string{models.TargetKeyHost}, id)
		a.triggerTelemetry()
	}()
	return true
}

// stopped reports whether the agent's own context ended for a reason other than the
// command's deadline: a stop or a cancel, after which the helper may still finish.
func stopped(ctx context.Context) bool {
	err := ctx.Err()
	return err != nil && !errors.Is(err, context.DeadlineExceeded)
}

// checkDetached keeps the in-flight marker and the host key and sends no result.
func checkDetached() commandExecResult {
	return commandExecResult{Detached: true, Message: "observer detached; the check continues on its own; the result will be recovered"}
}
