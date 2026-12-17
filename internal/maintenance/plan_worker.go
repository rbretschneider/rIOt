package maintenance

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// The worker of Check now (PATCH-DASH-001 AD-007, section 7.3). It refreshes the
// package lists and nothing else: exactly one apt command runs, no lock beyond
// the maintenance lock is taken, no package, hold or configuration is touched.
// The installing modes get a package of their own in slice 9; this worker stays
// in maintenance because it installs nothing.

const (
	aptGetBinary = "/usr/bin/apt-get"

	checkRefreshedSummary = "Lists refreshed, nothing installed."
	checkFailedSummary    = "Failed: the package lists could not be refreshed. Nothing was installed."
	checkInterruptSummary = "Check now was interrupted; the package lists may be partly refreshed. Nothing was installed."
	planStampNote         = "\n[lists_stamp]\ncould not update /var/lib/apt/lists timestamp: "
)

// checkRefreshArgs is the strict refresh of the new modes: no retries, and a
// partial failure ends with exit 100 (AD-007, X5). The same arguments as the
// plan library's refresh; v1 and v2 keep aptRefreshArgs.
func checkRefreshArgs() []string {
	return []string{"-o", "Acquire::Retries=0", "-o", "APT::Update::Error-Mode=any", "update"}
}

// CheckCommandAllowed is the only command Check now may run: the strict refresh.
// CommandAllowed, the check of the existing modes, does not know it.
func CheckCommandAllowed(path string, args []string) bool {
	return path == aptGetBinary && reflect.DeepEqual(args, checkRefreshArgs())
}

// PlanRunner runs the one command of Check now. The context carries its time
// limit; the implementation applies the short grace of a command that changes no
// package and bounds the captured output.
type PlanRunner interface {
	RunQuiet(ctx context.Context, path string, args []string) (CommandResult, error)
}

// PlanRecordStore is the part of PlanStore the worker uses.
type PlanRecordStore interface {
	CheckStarts() ([]time.Time, error)
	Begin(PlanRecord) error
	Save(PlanRecord) error
	Finish(PlanRecord) error
}

// PlanWorker runs a Check now request.
type PlanWorker struct {
	Store  PlanRecordStore
	Runner PlanRunner
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// TouchLists, ListTimes and RestoreListTimes are the list age wiring of Worker.
	TouchLists       func() error
	ListTimes        func() (ListAge, error)
	RestoreListTimes func(ListAge) error
}

func (w *PlanWorker) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// recordTime is the time written into updated_at and finished_at: the one rule of
// Worker.recordTime.
func (w *PlanWorker) recordTime(started time.Time) time.Time {
	return laterOfClock(w.now(), started)
}

// checkWait returns how long until the newest Check now start that counts leaves
// the 10-minute window, or 0 when none counts (R7).
func checkWait(starts []time.Time, now time.Time) time.Duration {
	var wait time.Duration
	for _, s := range starts {
		if InCheckWindow(s, now) {
			if d := s.Add(CheckInterval).Sub(now); d > wait {
				wait = d
			}
		}
	}
	return wait
}

// Run executes one Check now. It returns the final record. A refusal (R7) is a
// finished record and no error; a failed or interrupted refresh is a finished
// record and an error, so the unit ends with a failure as a failed run does.
// A fault before the record exists (an unusable directory, a damaged entry, a
// duplicate command) returns an error and writes nothing.
func (w *PlanWorker) Run(ctx context.Context, req PlanRequest) (rec PlanRecord, retErr error) {
	if err := ValidatePlanRequest(req); err != nil || req.Mode != PlanModeCheck {
		return rec, errors.New("the Check now worker accepts only a check request")
	}
	if w.Store == nil || w.Runner == nil {
		return rec, errors.New("check worker is not configured")
	}
	now := w.now()
	// The 10-minute rule is read before the record is begun, so this run does not
	// count itself. A fault reading the directory refuses the run.
	starts, err := w.Store.CheckStarts()
	if err != nil {
		return rec, err
	}
	wait := checkWait(starts, now)

	rec = PlanRecord{Version: req.Version, CommandID: req.CommandID, Mode: req.Mode,
		StartedAt: now, UpdatedAt: now, Phase: planPhaseAccepted, Outcome: "running"}
	if err := w.Store.Begin(rec); err != nil {
		return rec, err
	}
	if wait > 0 {
		minutes := int((wait + time.Minute - 1) / time.Minute)
		rec.Result, rec.Refusal = PlanResultRefused, models.RefusedCheckTooSoon
		rec.Summary = models.RefusalMessage(models.RefusedCheckTooSoon, minutes, nil)
		w.close(&rec, "error", 1)
		return rec, w.Store.Finish(rec)
	}

	runCtx, cancel := context.WithTimeout(ctx, CheckBudget)
	defer cancel()
	rec.Phase, rec.UpdatedAt = planPhaseRefresh, w.recordTime(rec.StartedAt)
	if err := w.Store.Save(rec); err != nil {
		return rec, fmt.Errorf("%w: phase %s: %v", errPersistence, planPhaseRefresh, err)
	}
	var ageBefore ListAge
	var ageErr error
	if w.ListTimes != nil {
		ageBefore, ageErr = w.ListTimes()
	}
	refreshCtx, stop := context.WithTimeout(runCtx, CheckRefreshLimit)
	out, runErr := w.Runner.RunQuiet(refreshCtx, aptGetBinary, checkRefreshArgs())
	stop()
	rec.Output, _ = appendBoundedLimit(rec.Output, "\n["+planPhaseRefresh+"]\n"+out.Output, false, PlanQuietOutputBytes)

	complete, note := settleRefresh(w.RestoreListTimes, ageBefore, ageErr, out, runErr)
	if !complete {
		rec.Output, _ = appendBoundedLimit(rec.Output, note, false, PlanQuietOutputBytes)
	} else if w.TouchLists != nil {
		if err := w.TouchLists(); err != nil {
			rec.Output, _ = appendBoundedLimit(rec.Output, planStampNote+boundedText(err.Error(), 200)+"\n", false, PlanQuietOutputBytes)
		}
	}
	switch {
	case ctx.Err() != nil:
		rec.Summary = checkInterruptSummary
		w.close(&rec, "interrupted", 1)
		retErr = errors.Join(errors.New("check interrupted"), ctx.Err())
	case !complete:
		rec.Result, rec.Summary = PlanResultFailed, checkFailedSummary
		code := out.ExitCode
		if code == 0 {
			code = 1
		}
		w.close(&rec, "error", code)
		retErr = errors.New("the package lists could not be refreshed")
	default:
		rec.Result, rec.Summary = PlanResultRefreshed, checkRefreshedSummary
		w.close(&rec, "success", 0)
	}
	if err := w.Store.Finish(rec); err != nil {
		retErr = errors.Join(retErr, fmt.Errorf("persist check result: %w", err))
	}
	return rec, retErr
}

// close sets the fields of a terminal record. Every time written is the later of
// the clock and the start.
func (w *PlanWorker) close(rec *PlanRecord, outcome string, exit int) {
	rec.Outcome, rec.Phase, rec.ExitCode = outcome, planPhaseFinished, exit
	rec.UpdatedAt = w.recordTime(rec.StartedAt)
	finished := rec.UpdatedAt
	rec.FinishedAt = &finished
}
