// Package planrun is the worker of Security only (PATCH-DASH-001 slice 9). It is
// the one place that uses the plan library of internal/maintenance, and it uses it
// only through the closed steps of the section interface: it never builds an apt
// command, never reads a package list as install tokens and never wraps the host.
// Everything it writes down about the run is a closed code, a validated token or a
// sanitized and bounded piece of text.
//
// Bounds of one run (ADD AD-004, planbudget.go): the run ends by itself at
// maintenance.PlanRunBudget (30 minutes) plus the steps after the install, at most
// 33:55 against a unit of 35 minutes; at most maintenance.PlanPackageLimit
// packages; at most maintenance.MaxLeftOutNames names; output of at most 24 KiB
// for a run that changed nothing and 64 KiB for any other; one strict refresh
// before the section, at most one after it; no retry of any command; no
// temporary file.
package planrun

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Phases written into the running record. They are free text for the journal; no
// reader branches on them.
const (
	phaseAccepted = "accepted"
	phaseRefresh  = "refresh"
	phasePlan     = "plan"
	phaseInstall  = "install"
	phaseVerify   = "verify"
	phaseMarks    = "marks"
	phaseRefresh2 = "refresh_after"
	phaseFinished = "finished"
)

// Store is the part of maintenance.PlanStore the worker uses.
type Store interface {
	Begin(maintenance.PlanRecord) error
	Save(maintenance.PlanRecord) error
	Finish(maintenance.PlanRecord) error
}

// Worker runs a Security only request.
type Worker struct {
	Store Store
	// Host is the machine. NewProduction sets maintenance.NewLinuxHost(); a test
	// supplies its own. Nothing in this package wraps it.
	Host maintenance.Host
	// Classify and Compare are collectors.ClassifyPackage and
	// collectors.CompareDebVersion in production.
	Classify func(string) string
	Compare  func(a, b string) int
	// PackageLimit is maintenance.PlanPackageLimit in production.
	PackageLimit int
	// ListTimes, RestoreListTimes and TouchLists are the list age wiring of the
	// existing workers (AD-007).
	ListTimes        func() (maintenance.ListAge, error)
	RestoreListTimes func(maintenance.ListAge) error
	TouchLists       func() error
}

// NewProduction is the worker of the helper: the one real host, the real
// classifier and the real comparison, and the limit of the design.
func NewProduction(store Store, listTimes func() (maintenance.ListAge, error),
	restore func(maintenance.ListAge) error, touch func() error) *Worker {
	return &Worker{
		Store: store, Host: maintenance.NewLinuxHost(),
		Classify: collectors.ClassifyPackage, Compare: collectors.CompareDebVersion,
		PackageLimit: maintenance.PlanPackageLimit,
		ListTimes:    listTimes, RestoreListTimes: restore, TouchLists: touch,
	}
}

var errNotConfigured = errors.New("the Security only worker is not configured")

// run is the state of one run.
type run struct {
	w       *Worker
	rec     maintenance.PlanRecord
	end     time.Time
	started time.Time
	// installStarted is true once the install command was started: from then on
	// the package state may have changed and the record is never "refused".
	installStarted bool
	// sec is the open section; closeSection closes it once.
	sec *maintenance.Section
}

// now is the host's clock as it is. It keeps Go's monotonic reading, so the end of
// the run and every time left are measured in real time even when the wall clock
// is set back during the run (S9-10). Times written into a record are made UTC
// by r.at and Run, which drop the reading.
func (w *Worker) now() time.Time { return w.Host.Now() }

// Run executes one Security only request and returns the final record. A refusal,
// "nothing" and "installed" are finished records and no error; a failed or an
// interrupted run is a finished record and an error, so the unit ends with a
// failure. A fault before the record exists writes nothing.
func (w *Worker) Run(ctx context.Context, req maintenance.PlanRequest) (maintenance.PlanRecord, error) {
	var zero maintenance.PlanRecord
	if err := maintenance.ValidatePlanRequest(req); err != nil || req.Mode != maintenance.PlanModeSecurityOnly {
		return zero, errors.New("the Security only worker accepts only a security_only request")
	}
	if w.Store == nil || w.Host == nil || w.Classify == nil || w.Compare == nil || w.PackageLimit < 1 {
		return zero, errNotConfigured
	}
	now := w.now()
	r := &run{w: w, started: now, end: now.Add(maintenance.PlanRunBudget)}
	r.rec = maintenance.PlanRecord{Version: req.Version, CommandID: req.CommandID, Mode: req.Mode,
		StartedAt: now.UTC(), UpdatedAt: now.UTC(), Phase: phaseAccepted, Outcome: "running"}
	if err := w.Store.Begin(r.rec); err != nil {
		return r.rec, err
	}
	defer r.closeSection()
	return r.execute(ctx)
}

func (r *run) closeSection() {
	if r.sec != nil {
		_ = r.sec.Close()
		r.sec = nil
	}
}

func (r *run) config() maintenance.SectionConfig {
	return maintenance.SectionConfig{
		PackageLimit: r.w.PackageLimit, End: r.end,
		SavePlan: r.savePlan, Classify: r.w.Classify, Compare: r.w.Compare,
	}
}

// at is the one rule for every time written into a record.
func (r *run) at() time.Time {
	return maintenance.LaterOfClock(r.w.now(), r.started).UTC()
}

func (r *run) phase(name string) error {
	r.rec.Phase, r.rec.UpdatedAt = name, r.at()
	if err := r.w.Store.Save(r.rec); err != nil {
		return fmt.Errorf("persist phase %s: %w", name, err)
	}
	return nil
}

// note appends a tagged, sanitized and bounded block of text to the output.
func (r *run) note(tag, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	r.rec.Output = maintenance.AppendRecordOutput(r.rec.Output, "\n["+tag+"]\n"+text+"\n", maintenance.PlanOutputBytes)
}

func outputText(o maintenance.PlanOutput) string {
	text := o.Stdout
	if o.Stderr != "" {
		text += "\n" + o.Stderr
	}
	return text
}

// savePlan is the plan callback of the section: the plan is written into the
// running record before the download starts. An error stops the run (R16).
func (r *run) savePlan(v maintenance.PlanView) error {
	items := make([]maintenance.PlanItem, 0, len(v.Changes))
	for _, c := range v.Changes {
		arch := c.Arch
		if arch == "" {
			arch = c.NewArch
		}
		items = append(items, maintenance.PlanItem{Token: c.Token, Arch: arch, Before: c.Old, After: c.New})
	}
	if len(items) > maintenance.MaxPlanItems {
		return errors.New("the plan is longer than a record may hold")
	}
	r.rec.Plan = items
	r.setLeftOut(v.LeftOut)
	if err := r.phase(phasePlan); err != nil {
		r.rec.Plan = nil
		return err
	}
	return nil
}

func (r *run) setLeftOut(s maintenance.LeftOutSummary) {
	r.rec.LeftOutCount, r.rec.LeftOutNames = s.Count(), nil
	for _, item := range s.Items {
		if len(r.rec.LeftOutNames) >= maintenance.MaxLeftOutNames {
			break
		}
		if maintenance.ValidPackageName(item.Name) {
			r.rec.LeftOutNames = append(r.rec.LeftOutNames, item.Name)
		}
	}
}

// finish writes the terminal record. The record is the later of the clock and the
// start; the output is cut to the limit of its class.
func (r *run) finish(outcome string, exit int) error {
	r.rec.Outcome, r.rec.Phase, r.rec.ExitCode = outcome, phaseFinished, exit
	r.rec.UpdatedAt = r.at()
	done := r.rec.UpdatedAt
	r.rec.FinishedAt = &done
	if r.rec.Quiet() {
		r.rec.Plan, r.rec.Difference = nil, nil
		if len(r.rec.Output) > maintenance.PlanQuietOutputBytes {
			r.rec.Output = maintenance.AppendRecordOutput("", r.rec.Output, maintenance.PlanQuietOutputBytes)
		}
	}
	r.rec.Summary = maintenance.BoundedRecordText(r.rec.Summary, 4000)
	return r.w.Store.Finish(r.rec)
}

// refused ends the run with a refusal. It is never called once the install was
// started: the package state may have changed then.
func (r *run) refused(err error) (maintenance.PlanRecord, error) {
	code := maintenance.RefusalCode(err)
	var names []string
	var ref *maintenance.Refusal
	if errors.As(err, &ref) {
		for _, n := range ref.Names {
			if maintenance.ValidToken(n) {
				names = append(names, n)
			}
		}
	}
	switch {
	case code == maintenance.ResultDownloadFailed:
		return r.failed(models.PatchStepDownloadFailed, "Failed: the updates could not be downloaded. Nothing was installed.", err, nil)
	case !models.IsRefusalCode(code):
		code = models.RefusedPlanUnverified
	}
	r.rec.Plan, r.rec.Difference = nil, nil
	r.rec.Result, r.rec.Refusal = maintenance.PlanResultRefused, code
	r.rec.Summary = models.RefusalMessageSecurityOnly(code, 0, names)
	if ref != nil && ref.Detail != "" && strings.HasPrefix(ref.Detail, "Security only needs ") && code == models.RefusedPlanUnverified {
		r.rec.Summary = "Nothing was installed. " + maintenance.BoundedRecordText(ref.Detail, 200) + "."
	}
	if ref != nil && ref.Detail != "" && code == models.RefusedSecurityUnknown {
		// R13 says why the security set is not known (S9-12).
		r.rec.Summary += "\nReason: " + maintenance.BoundedRecordText(ref.Detail, 200) + "."
	}
	if ref != nil && ref.Detail != "" {
		r.note("refusal", maintenance.BoundedRecordText(ref.Detail, 400))
	}
	return r.rec, r.finishWith("error", 1, nil)
}

// failed ends the run with a failed result and a closed step code.
func (r *run) failed(step, summary string, cause error, diff []string) (maintenance.PlanRecord, error) {
	r.setFailed(step, summary, cause, diff)
	return r.rec, r.finishWith("error", 1, errors.New(step))
}

// setFailed writes the failed result into the record without closing it. The run
// after an install closes the section and makes its refresh before the record is
// final (AD-004, S9-09).
func (r *run) setFailed(step, summary string, cause error, diff []string) {
	r.rec.Result, r.rec.Step, r.rec.Summary = maintenance.PlanResultFailed, step, summary
	r.rec.Difference = nil
	for _, d := range diff {
		if len(r.rec.Difference) >= maintenance.MaxPlanDifference {
			break
		}
		if maintenance.ValidToken(d) {
			r.rec.Difference = append(r.rec.Difference, maintenance.PlanItem{Token: d})
		}
	}
	if cause != nil {
		r.note("detail", maintenance.BoundedRecordText(cause.Error(), 600))
	}
}

func (r *run) interrupted(summary string) (maintenance.PlanRecord, error) {
	r.rec.Result, r.rec.Step, r.rec.Refusal, r.rec.Summary = "", "", "", summary
	return r.rec, r.finishWith("interrupted", 1, errors.New("security only interrupted"))
}

// finishWith persists the terminal record and joins a persistence fault to cause.
func (r *run) finishWith(outcome string, exit int, cause error) error {
	if err := r.finish(outcome, exit); err != nil {
		return errors.Join(cause, fmt.Errorf("persist security only result: %w", err))
	}
	return cause
}
