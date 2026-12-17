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

	stoppedSummary = "Security only was stopped. Packages may have changed, the result was not verified, and some packages may now be marked as manually installed. Use Repair package state, then Check now."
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
		notCompared: r.rec.NotCompared, key: lists.KeySentence(), sources: lists.Sources()}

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

	// 8. The result, then the section is closed, then the one refresh after it, and
	// only then the record is final: the record holds the notes of that refresh and
	// no other command runs after it is closed (AD-004, S9-09).
	var step string
	switch {
	case cutShort:
		step = models.PatchStepInstallFailed
		summary := installTimeoutSummary
		if !attempt.Output.TimedOut {
			summary = installStoppedSummary
		}
		if !attempt.Started {
			summary = installNotStartedSummary
		}
		r.setFailed(step, summary+marksSentence(facts), nil, nil)
	case verr != nil:
		var diff *maintenance.InstallDifference
		var names []string
		if errors.As(verr, &diff) {
			names = diff.Names
		}
		step = models.PatchStepVerifyFailed
		summary := verifyFailedSummary(verr, r.rec.Plan)
		if !attempt.Output.Succeeded() {
			step, summary = models.PatchStepInstallFailed, installFailedSummary
		}
		r.setFailed(step, summary+marksSentence(facts), verr, names)
	case r.markInstalled(sec, verified):
		r.rec.Summary = installedSummary(r.rec.Plan, facts)
	default:
		step = models.PatchStepVerifyFailed
		r.setFailed(step, "Failed: the result could not be verified. "+repairAdvice+marksSentence(facts), nil, nil)
	}
	r.closeSection()
	r.postRefresh(ctx, fpBefore, fpBeforeErr)
	if step == "" {
		return r.rec, r.finishWith("success", 0, nil)
	}
	return r.rec, r.finishWith("error", 1, errors.New(step))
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
	installTimeoutSummary    = "Failed: the install did not finish in time and was stopped. Packages may be partly installed. Use Repair package state, then Check now."
	installStoppedSummary    = "Failed: the install was stopped before it ended, because a process of the install was still running when apt had finished. Packages may be partly installed. Use Repair package state, then Check now."
	installNotStartedSummary = "Failed: the install could not be run. Packages may be partly installed. Use Repair package state, then Check now."
	installFailedSummary     = "Failed: the install did not succeed. Packages may be partly installed. Use Repair package state, then Check now."

	patchEverything = "Use Patch everything."
)

const checkUnfinishedHead = "Failed: the packages were installed, but the check afterwards did not finish. " + repairAdvice

const repairAdvice = "Use Repair package state."

// verifyFailedSummary is the text of a failed proof after an install that ended well
// (ADD 6.5, FRD AC-049). verr is what Verify returned; plan is what was installed.
// A result that differs names the packages; a check that did not finish says that the
// packages were installed and lists the changes, or says that they could not be read.
func verifyFailedSummary(verr error, plan []maintenance.PlanItem) string {
	var diff *maintenance.InstallDifference
	if !errors.As(verr, &diff) {
		return checkUnfinishedHead + "\nrIOt could not read what was installed."
	}
	if len(diff.Names) > 0 {
		return "Failed: the result differs from the plan: " + models.ListNames(diff.Names) + ". " + repairAdvice
	}
	if diff.CheckUnfinished {
		return checkUnfinishedHead + "\nInstalled: " + changeList(plan) + "."
	}
	return "Failed: the result differs from the plan: apt reports that the package state is not sound. " + repairAdvice
}

// resultFacts is what the texts of a result need to know, all of it from the
// library or from the record, none of it from apt's own words.
type resultFacts struct {
	left           maintenance.LeftOutSummary
	dropped        int
	droppedSources string
	sources        string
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

// reasonText says why an update that a counted security list offers was not
// installed. It never says that the update is not a security update: a list that
// counts offered it (S9-02). "From a list that is not counted" is the one reason
// that a dropped list gives.
var reasonText = map[string]string{
	maintenance.LeftOutHeld:      "held",
	maintenance.LeftOutKernelGPU: "kernel/GPU",
	maintenance.LeftOutFamily:    "needs the rest of its family",
	maintenance.LeftOutUncounted: "from a list that is not counted as security",
	maintenance.LeftOutOther:     "kept back by apt or held back by a pin",
}

// maxDetailBytes bounds the reason of one left-out package.
const maxDetailBytes = 160

// leftOutText names what was not installed, grouped by reason, at most
// models.MaxRefusalNames names in all. A reason of the library (the family, the
// member that is held or pinned) follows the name in brackets.
func leftOutText(s maintenance.LeftOutSummary) string {
	order := []string{maintenance.LeftOutHeld, maintenance.LeftOutKernelGPU, maintenance.LeftOutFamily,
		maintenance.LeftOutOther, maintenance.LeftOutUncounted}
	var parts []string
	shown := 0
	for _, reason := range order {
		var names []string
		for _, it := range s.Items {
			if it.Reason != reason || !maintenance.ValidPackageName(it.Name) {
				continue
			}
			name := it.Name
			if d := strings.TrimSpace(maintenance.BoundedRecordText(it.Detail, maxDetailBytes)); d != "" {
				name += " (" + d + ")"
			}
			names = append(names, name)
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

func allHeld(s maintenance.LeftOutSummary) bool {
	for _, it := range s.Items {
		if it.Reason != maintenance.LeftOutHeld {
			return false
		}
	}
	return len(s.Items) > 0
}

// notInstalledSentence is the sentence of ADD 6.5 about the updates that were not
// installed: how many, and the way out. M includes what a list that was dropped
// would have offered; with M = 0 and a dropped list the sentence says that there
// may be more.
func notInstalledSentence(f resultFacts) string {
	m := f.left.Count()
	if m == 0 {
		if f.left.ListsDropped || f.dropped > 0 {
			return "A security list was not counted, so there may be more security updates. " + patchEverything
		}
		return ""
	}
	s := plural(m, "security update was", "security updates were") + " not installed. "
	switch {
	case allHeld(f.left):
		return s + "They are held on this host."
	}
	return s + patchEverything
}

// marksSentence says what could not be done with the automatic marks after an
// install, with the names when they are known.
func marksSentence(f resultFacts) string {
	if !f.marksFailed {
		return ""
	}
	if len(f.markNames) > 0 {
		return " Now marked as manually installed: " + models.ListNames(f.markNames) + "."
	}
	return " rIOt could not check which packages are now marked as manually installed."
}

// extraLines are the lines that Security only adds where they apply (ADD 6.5).
func extraLines(f resultFacts) []string {
	var out []string
	if f.left.Count() > 0 {
		out = append(out, "Not installed: "+leftOutText(f.left)+".")
	}
	switch {
	case f.sources != "" && f.key != "":
		out = append(out, "Security lists from: "+maintenance.BoundedRecordText(f.sources, 300)+" ("+maintenance.BoundedRecordText(f.key, 200)+").")
	case f.sources != "":
		out = append(out, "Security lists from: "+maintenance.BoundedRecordText(f.sources, 300)+".")
	case f.key != "":
		out = append(out, "Security lists: "+maintenance.BoundedRecordText(f.key, 200)+".")
	}
	if f.dropped > 0 && f.droppedSources != "" {
		out = append(out, "Not counted as security: "+maintenance.BoundedRecordText(f.droppedSources, 300)+" (signing key not named or not the distribution's).")
	}
	if f.notCompared > 0 {
		out = append(out, "Not compared: "+plural(f.notCompared, "package is", "packages are")+" rebuilt by the Raspberry Pi repository. "+
			"Use Patch everything for their updates.")
	}
	return out
}

func joinLines(first string, f resultFacts) string {
	lines := append([]string{first}, extraLines(f)...)
	return strings.Join(lines, "\n")
}

// nothingSummary says "No security updates are available" only when the library
// proved it (SEC-017); otherwise it says what it did not install and why.
func nothingSummary(f resultFacts) string {
	if f.left.NoneAvailableProven() {
		if f.notCompared > 0 {
			return joinLines("Nothing to do. No security updates are available for the packages that could be compared.", f)
		}
		return joinLines("Nothing to do. No security updates are available.", f)
	}
	first := notInstalledSentence(f)
	if first == "" {
		first = "Nothing was installed."
	}
	return joinLines(first, f)
}

// maxChangesShown is the number of version changes the first lines name.
const maxChangesShown = 10

// changeList is "name old -> new" for at most maxChangesShown items, then "and N
// more". Every token and version in it passed the grammar of the record.
func changeList(plan []maintenance.PlanItem) string {
	var parts []string
	for i, it := range plan {
		if i >= maxChangesShown {
			break
		}
		if it.Before == "" {
			parts = append(parts, it.Token+" "+it.After)
			continue
		}
		parts = append(parts, it.Token+" "+it.Before+" -> "+it.After)
	}
	text := strings.Join(parts, ", ")
	if more := len(plan) - len(parts); more > 0 {
		text += " and " + itoa(more) + " more"
	}
	return text
}

func installedSummary(plan []maintenance.PlanItem, f resultFacts) string {
	head := "Installed " + plural(len(plan), "package", "packages")
	list := changeList(plan)
	if sentence := notInstalledSentence(f); sentence != "" {
		return joinLines(head+". "+sentence+"\nInstalled: "+list+"."+marksSentence(f), f)
	}
	return joinLines(head+": "+list+"."+marksSentence(f), f)
}
