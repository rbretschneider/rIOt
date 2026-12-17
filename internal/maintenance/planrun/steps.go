package planrun

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

const (
	// installTextBytes bounds the install output a record keeps. Apt's own output
	// is untrusted text: it is sanitized, and only its end is kept.
	installTextBytes = 12 << 10

	stoppedSummary = "Security only was stopped. Packages may have changed and the result was not verified. Use Check now to see what is still waiting."
	stoppedBefore  = "Security only was stopped before it installed anything. Nothing was installed."
)

// stopped ends a run that stopped with the context (a service stop or a signal).
// Before the install it is a plain interruption; after it, the state is unknown.
func (r *run) stopped() (maintenance.PlanRecord, error) {
	if r.installStarted {
		return r.interrupted(stoppedSummary)
	}
	return r.interrupted(stoppedBefore)
}

// halt ends a run at a step that failed before the install was started: a stop is
// an interruption, anything else is the refusal the library named.
func (r *run) halt(ctx context.Context, err error) (maintenance.PlanRecord, error) {
	if ctx.Err() != nil {
		return r.stopped()
	}
	return r.refused(err)
}

func tailText(s string, n int) string {
	s = maintenance.SanitizeRecordText(s)
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return "[earlier output cut]\n" + s[cut:]
}

// execute is the run, step by step, in the order of the section interface.
func (r *run) execute(ctx context.Context) (maintenance.PlanRecord, error) {
	host, cfg := r.w.Host, r.config()
	if err := r.phase(phaseRefresh); err != nil {
		return r.rec, err
	}

	// 1. The cheap tests, before the refresh and without the locks.
	if err := maintenance.EarlyCheck(ctx, host, cfg, nil); err != nil {
		return r.halt(ctx, err)
	}

	// 2. The strict refresh. It is complete only by the one rule of AD-007; any
	// other end puts both list times back, whatever the cause.
	var before maintenance.ListAge
	var beforeErr error
	if r.w.ListTimes != nil {
		before, beforeErr = r.w.ListTimes()
	}
	fpBefore, fpBeforeErr := host.ConfigFingerprint()
	out, rerr := maintenance.RefreshLists(ctx, host, cfg)
	r.note("refresh", tailText(outputText(out), installTextBytes))
	complete, restoreNote := maintenance.SettleRefreshPlan(r.w.RestoreListTimes, before, beforeErr, out, rerr)
	if !complete {
		r.note("lists_stamp", restoreNote)
		if rerr == nil {
			rerr = &maintenance.Refusal{Code: maintenance.PlanRefuseRefreshFailed, Detail: "the refresh printed a failure or was cut"}
		}
		return r.halt(ctx, rerr)
	}
	if r.w.TouchLists != nil {
		if err := r.w.TouchLists(); err != nil {
			r.note("lists_stamp", "could not update /var/lib/apt/lists timestamp: "+maintenance.BoundedRecordText(err.Error(), 200))
		}
	}
	if ctx.Err() != nil {
		return r.stopped()
	}

	// 3. The locked section.
	sec, err := maintenance.OpenSection(ctx, host, cfg)
	if err != nil {
		return r.halt(ctx, err)
	}
	r.sec = sec
	cs, err := sec.ReadState(ctx)
	if err != nil {
		return r.halt(ctx, err)
	}
	fp, err := sec.PlanFull(ctx, cs)
	if err != nil {
		return r.halt(ctx, err)
	}
	lists, err := sec.ReadSecurityLists(ctx, fp)
	if err != nil {
		return r.halt(ctx, err)
	}
	target, err := sec.TargetSecurity(ctx, lists)
	if err != nil {
		return r.halt(ctx, err)
	}
	left := target.LeftOut()
	r.setLeftOut(left)
	r.rec.ListsDropped, r.rec.NotCompared = lists.DroppedCount(), lists.NotCompared()
	facts := resultFacts{left: left, dropped: lists.DroppedCount(), droppedSources: lists.DroppedSources(),
		notCompared: r.rec.NotCompared, key: lists.KeySentence()}

	// 4. Nothing to install is a finished result, not a failure.
	if target.Empty() {
		r.closeSection()
		r.rec.Result = maintenance.PlanResultNothing
		r.rec.Summary = nothingSummary(facts)
		return r.rec, r.finishWith("success", 0, nil)
	}

	// 5. The proof (the plan is saved inside it), the download and the install.
	confirmed, err := sec.Prove(ctx, target)
	if err != nil {
		return r.halt(ctx, err)
	}
	downloaded, err := sec.Download(ctx, confirmed)
	if err != nil {
		if ctx.Err() != nil {
			return r.stopped()
		}
		return r.refused(err)
	}
	if err := r.phase(phaseInstall); err != nil {
		return r.rec, err
	}
	attempt, err := sec.Install(ctx, downloaded)
	if err != nil {
		return r.halt(ctx, err)
	}
	r.installStarted = true
	r.note("install", tailText(outputText(attempt.Output), installTextBytes))
	if ctx.Err() != nil {
		return r.stopped()
	}
	cutShort := attempt.Output.TimedOut || attempt.Output.Interrupted

	// 6. The proof that the host holds exactly what was planned. An install that
	// did not end is not verified: the budget has no room for it.
	var verified *maintenance.VerifiedInstall
	var verr error
	if !cutShort {
		r.savePhaseBestEffort(phaseVerify)
		verified, verr = sec.Verify(ctx, attempt)
		if ctx.Err() != nil {
			return r.stopped()
		}
	}

	// 7. The automatic marks the install turned manual.
	var markNames []string
	r.savePhaseBestEffort(phaseMarks)
	names, merr := sec.RestoreMarks(ctx, attempt)
	if ctx.Err() != nil {
		return r.stopped()
	}
	if merr != nil || len(names) > 0 {
		markNames = names
		r.note("marks", "the automatic marks could not all be restored")
		facts.marksFailed, facts.markNames = true, markNames
	}

	var runErr error
	switch {
	case cutShort:
		_, runErr = r.failed(models.PatchStepInstallFailed, installTimeoutSummary, nil, nil)
	case verr != nil:
		var diff *maintenance.InstallDifference
		var names []string
		if errors.As(verr, &diff) {
			names = diff.Names
		}
		step, summary := models.PatchStepVerifyFailed, verifyFailedSummary(len(names))
		if !attempt.Output.Succeeded() {
			step, summary = models.PatchStepInstallFailed, installFailedSummary
		}
		_, runErr = r.failed(step, summary, verr, names)
	case r.markInstalled(sec, verified):
		r.rec.Summary = installedSummary(len(r.rec.Plan), facts)
		r.closeSection()
		r.postRefresh(ctx, fpBefore, fpBeforeErr)
		return r.rec, r.finishWith("success", 0, nil)
	default:
		_, runErr = r.failed(models.PatchStepVerifyFailed, verifyFailedSummary(0), nil, nil)
	}
	r.closeSection()
	r.postRefresh(ctx, fpBefore, fpBeforeErr)
	return r.rec, runErr
}

// markInstalled is the one place that writes the result "installed", and it does
// so only for a *VerifiedInstall that the still-open section itself returned.
func (r *run) markInstalled(sec *maintenance.Section, v *maintenance.VerifiedInstall) bool {
	if !sec.ConfirmsInstall(v) {
		return false
	}
	r.rec.Result = maintenance.PlanResultInstalled
	return true
}

// savePhaseBestEffort writes a phase after the install started. A failure cannot
// stop the run then: the install is done or running, and the result must still be
// written.
func (r *run) savePhaseBestEffort(name string) {
	if err := r.phase(name); err != nil {
		r.note("persist", maintenance.BoundedRecordText(err.Error(), 200))
	}
}

// postRefresh makes the one strict refresh after the section when the install
// changed the apt configuration and at least 7 of the 30 minutes are left. The
// result of the run does not depend on it; a refresh that is not complete puts the
// list times back.
func (r *run) postRefresh(ctx context.Context, fpBefore string, fpBeforeErr error) {
	if !r.installStarted || ctx.Err() != nil {
		return
	}
	host := r.w.Host
	fpAfter, err := host.ConfigFingerprint()
	if err == nil && fpBeforeErr == nil && fpAfter == fpBefore {
		return
	}
	if r.end.Sub(host.Now()) < maintenance.PlanPostRefreshMinimum {
		r.note(phaseRefresh2, "the apt configuration changed; too little time was left to refresh the lists again")
		return
	}
	var before maintenance.ListAge
	var beforeErr error
	if r.w.ListTimes != nil {
		before, beforeErr = r.w.ListTimes()
	}
	out, rerr := maintenance.RefreshLists(ctx, host, r.config())
	r.note(phaseRefresh2, tailText(outputText(out), installTextBytes))
	complete, restoreNote := maintenance.SettleRefreshPlan(r.w.RestoreListTimes, before, beforeErr, out, rerr)
	if !complete {
		r.note("lists_stamp", restoreNote)
		return
	}
	if r.w.TouchLists != nil {
		if err := r.w.TouchLists(); err != nil {
			r.note("lists_stamp", "could not update /var/lib/apt/lists timestamp: "+maintenance.BoundedRecordText(err.Error(), 200))
		}
	}
}

const (
	installTimeoutSummary = "Failed: the install did not finish in time and was stopped. Packages may be partly installed. Use Repair package state, then Check now."
	installFailedSummary  = "Failed: the install did not succeed. Packages may be partly installed. Use Repair package state, then Check now."
)

func verifyFailedSummary(n int) string {
	if n > 0 {
		return "Failed: the packages did not end as planned (" + itoa(n) + " differ). Use Repair package state, then Check now."
	}
	return "Failed: the result could not be verified. Use Repair package state, then Check now."
}

// resultFacts is what the texts of a result need to know, all of it from the
// library or from the record, none of it from apt's own words.
type resultFacts struct {
	left           maintenance.LeftOutSummary
	dropped        int
	droppedSources string
	notCompared    int
	key            string
	marksFailed    bool
	markNames      []string
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func plural(n int, one, many string) string {
	if n == 1 {
		return itoa(n) + " " + one
	}
	return itoa(n) + " " + many
}

var reasonText = map[string]string{
	maintenance.LeftOutHeld:      "held",
	maintenance.LeftOutKernelGPU: "kernel or GPU",
	maintenance.LeftOutFamily:    "needs the rest of its family",
	maintenance.LeftOutUncounted: "from a list that is not counted as security",
	maintenance.LeftOutOther:     "not part of the security set",
}

// leftOutText names what was left out, grouped by reason, at most
// models.MaxRefusalNames names in all.
func leftOutText(s maintenance.LeftOutSummary) string {
	order := []string{maintenance.LeftOutHeld, maintenance.LeftOutKernelGPU, maintenance.LeftOutFamily,
		maintenance.LeftOutUncounted, maintenance.LeftOutOther}
	var parts []string
	shown := 0
	for _, reason := range order {
		var names []string
		for _, it := range s.Items {
			if it.Reason == reason && maintenance.ValidPackageName(it.Name) {
				names = append(names, it.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		room := models.MaxRefusalNames - shown
		if room <= 0 {
			break
		}
		if len(names) > room {
			names = names[:room]
		}
		shown += len(names)
		parts = append(parts, reasonText[reason]+": "+strings.Join(names, ", "))
	}
	text := strings.Join(parts, "; ")
	if more := s.Count() - shown; more > 0 {
		text += " and " + itoa(more) + " more"
	}
	return text
}

const rebuiltText = "Packages rebuilt by the Raspberry Pi repository cannot be compared with the Debian lists."

func extraSentences(f resultFacts) string {
	var b strings.Builder
	if f.dropped > 0 && f.droppedSources != "" {
		b.WriteString(" Not counted as security: " + maintenance.BoundedRecordText(f.droppedSources, 300) + ".")
	}
	if f.notCompared > 0 {
		b.WriteString(" " + plural(f.notCompared, "installed package is", "installed packages are") + " rebuilt by the Raspberry Pi repository and could not be compared. " + rebuiltText)
	}
	if f.key != "" {
		b.WriteString(" " + maintenance.BoundedRecordText(f.key, 200) + ".")
	}
	if f.marksFailed {
		b.WriteString(" Some packages may now be marked as manually installed.")
		if len(f.markNames) > 0 {
			b.WriteString(" " + models.ListNames(f.markNames) + ".")
		}
	}
	return b.String()
}

// nothingSummary says "No security updates are available" only when the library
// proved it (SEC-017); otherwise it says what it did not install and why.
func nothingSummary(f resultFacts) string {
	if f.left.NoneAvailableProven() {
		if f.notCompared > 0 {
			return "No security updates are available for the packages that could be compared." + extraSentences(f)
		}
		return "No security updates are available." + extraSentences(f)
	}
	var b strings.Builder
	b.WriteString("Nothing was installed.")
	if f.left.Count() > 0 {
		b.WriteString(" " + plural(f.left.Count(), "update was", "updates were") + " left out: " + leftOutText(f.left) + ".")
	}
	b.WriteString(extraSentences(f))
	return b.String()
}

func installedSummary(n int, f resultFacts) string {
	var b strings.Builder
	b.WriteString("Installed " + plural(n, "security update", "security updates") + ".")
	if f.left.Count() > 0 {
		b.WriteString(" " + plural(f.left.Count(), "other update was", "other updates were") + " left out: " + leftOutText(f.left) + ".")
	}
	b.WriteString(extraSentences(f))
	return b.String()
}
