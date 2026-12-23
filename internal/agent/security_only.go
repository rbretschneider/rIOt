package agent

import (
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Security only (PATCH-DASH-001 slice 9, AD-008). The agent decides nothing about
// which packages are installed: it asks the root helper for a version 4 request
// and reports the record the helper wrote. Every precheck here is advisory and is
// made again by root. The path has no reboot decision, no extra updater, no hold
// handling and no recovery of the old store. A run that did not finish is reported
// as it ended and blocks the next Security only until Repair package state or
// Patch everything has run.

const helperNoAnswerInstallText = "The maintenance helper did not answer in time. Nothing was installed. Try again later."

// isNewModeUpdate reports whether an os_update asks for one of the new patch
// actions. Such a command never takes the recovery path of the old store.
func isNewModeUpdate(payload models.CommandPayload) bool {
	if payload.Action != models.ActionOSUpdate {
		return false
	}
	mode, _ := payload.Params[models.ParamMode].(string)
	return models.IsNewOSUpdateMode(mode)
}

// markerMode is the mode that the in-flight marker keeps for a command of a new
// mode, and "" for every other command.
func markerMode(payload models.CommandPayload) string {
	if !isNewModeUpdate(payload) {
		return ""
	}
	mode, _ := payload.Params[models.ParamMode].(string)
	return mode
}

// newModeAgentHardMax is the agent's own limit of a command of a new mode. It is
// the latest end of a run that ends by itself plus one minute, so the agent never
// gives up on a run that root can still finish and verify (S9-03). It stays 5
// minutes below the server's deadline of 40 minutes (models.DeadlineSlack) and
// below nothing else: the unit ends at 35 minutes.
var newModeAgentHardMax = maintenance.PlanRunEndsByItself() + time.Minute

// detachedObserveGrace is how long an installing run is observed after the agent's own
// limit, so that its record is reported and its host key freed (S9-14). The unit ends
// a run at 35:00 and has 90 s to stop, which is 36:30 from its start; the grace takes
// the observation to 36:55 at the most, still below the 40:00 of the server's own
// deadline. After it, the command is handed back as detached as before and the next
// start of the agent recovers it.
var detachedObserveGrace = 2 * time.Minute

// executeSecurityOnly runs one os_update with mode security_only. The order is the
// design's: the closed parameters, R1 (patching on), R4 (apt), R3 (the helper
// accepts version 4), R18 (the run limit), the records directory, and then the
// detached path of Check now.
func (a *Agent) executeSecurityOnly(cr *cmdRun) commandExecResult {
	ctx, payload := cr.ctx, cr.payload
	if err := models.CheckOSUpdateParams(payload.Params, true); err != nil {
		return precheckFailure(err.Error())
	}
	if mode, _ := payload.Params[models.ParamMode].(string); mode != models.OSUpdateModeSecurityOnly {
		return precheckFailure(models.ErrOSUpdateParams.Error() + ": not a Security only request")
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
		return precheckFailure(helperNoAnswerInstallText)
	}
	if !ok || !helperAccepts(caps, maintenance.PlanVersionSecurityOnly) {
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
	req := maintenance.PlanRequest{Version: maintenance.PlanVersionSecurityOnly, CommandID: payload.CommandID, Mode: maintenance.PlanModeSecurityOnly}
	res := a.runDetachedPlan(ctx, req, seams)
	if !res.Detached {
		// Packages may have changed: the next report shows the new state.
		res.postResult = a.triggerTelemetry
	}
	return res
}

// mapPlanRecord turns a finished record of any plan mode into a command result.
func mapPlanRecord(rec maintenance.PlanRecord) commandExecResult {
	if rec.Mode == maintenance.PlanModeSecurityOnly {
		return mapSecurityRecord(rec)
	}
	return mapCheckRecord(rec)
}

// mapSecurityRecord maps a Security only record by its closed fields (AD-008): the
// step comes from the result and the counts, never from text. The text of the
// record is root's own, sanitized and bounded by it.
func mapSecurityRecord(rec maintenance.PlanRecord) commandExecResult {
	code := rec.ExitCode
	r := commandExecResult{Status: models.ResultStatusError, Message: rec.Summary, ExitCode: &code, Output: rec.Output, Step: models.PatchStepVerifyFailed}
	leftOut := rec.LeftOutCount > 0 || rec.ListsDropped > 0
	switch {
	case rec.Result == maintenance.PlanResultRefused:
		r.Step = models.SanitizeStep(rec.Refusal)
		r.Output = ""
	case rec.Outcome == "success" && rec.Result == maintenance.PlanResultInstalled:
		r.Status = models.ResultStatusSuccess
		r.Step = models.PatchStepInstalled
		if leftOut {
			r.Step = models.PatchStepInstalledLeftOut
		}
	case rec.Outcome == "success" && rec.Result == maintenance.PlanResultNothing:
		r.Status = models.ResultStatusSuccess
		r.Step = models.PatchStepNothingToDo
		if leftOut {
			r.Step = models.PatchStepSecurityLeftOut
		}
		r.Output = ""
	case rec.Result == maintenance.PlanResultFailed:
		if models.IsPatchFailureStep(rec.Step) {
			r.Step = rec.Step
		}
	case rec.Outcome == "interrupted":
		r.Reason = models.ReasonRestarted
	}
	if r.Message == "" {
		r.Message = "Security only " + rec.Outcome + " at " + rec.Phase
	}
	return r
}
