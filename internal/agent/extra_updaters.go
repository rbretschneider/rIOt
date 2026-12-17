package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/extraupd"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Extra updaters in the OS patch flow (EXTRA-UPD-001, AD-010 and AD-011). The
// agent never runs an updater: it detects what is present, works out whether an
// updater is enabled, asks the root worker for it with a version 2 request when
// it is, and reports what the worker recorded. Every privileged decision is
// made again by the worker from root-owned facts.

// extraFactsTTL is how long the root-side facts are reused when none of the
// files they come from has changed.
const extraFactsTTL = 10 * time.Minute

// maxCapabilitiesBytes bounds the helper's answer to --capabilities.
const maxCapabilitiesBytes = 256

var capabilityID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// helperCaps is what `riot-maintenance --capabilities` printed.
type helperCaps struct {
	versions []int
	updaters []string
}

// supports reports whether the installed helper accepts a version 2 request
// that names id.
func (c helperCaps) supports(id string) bool {
	version2 := false
	for _, v := range c.versions {
		if v == maintenance.RequestVersionExtra {
			version2 = true
		}
	}
	if !version2 {
		return false
	}
	for _, u := range c.updaters {
		if u == id {
			return true
		}
	}
	return false
}

// parseCapabilities is a closed parser: at most 256 bytes, exactly the two keys
// request-versions and extra-updaters, in that order. Anything else means an old
// or unknown helper (AD-002).
func parseCapabilities(out string) (helperCaps, bool) {
	var caps helperCaps
	if out == "" || len(out) > maxCapabilitiesBytes {
		return caps, false
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 2 {
		return caps, false
	}
	versions, ok := strings.CutPrefix(lines[0], "request-versions=")
	if !ok {
		return caps, false
	}
	updaters, ok := strings.CutPrefix(lines[1], "extra-updaters=")
	if !ok {
		return caps, false
	}
	for _, v := range strings.Split(versions, ",") {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 9 {
			return helperCaps{}, false
		}
		caps.versions = append(caps.versions, n)
	}
	if updaters != "" {
		for _, u := range strings.Split(updaters, ",") {
			if !capabilityID.MatchString(u) {
				return helperCaps{}, false
			}
			caps.updaters = append(caps.updaters, u)
		}
	}
	return caps, true
}

// extraFacts are the root-side facts readiness is computed from.
type extraFacts struct {
	caps   helperCaps
	capsOK bool

	policy   []string
	policyOK bool

	unit   maintenance.UnitState
	unitOK bool

	at  time.Time
	key string
}

// extraState is the agent's per-process extra-updater state.
type extraState struct {
	mu    sync.Mutex
	facts extraFacts
	have  bool
	// fs overrides the filesystem detection reads; nil is the real root. Tests only.
	fs extraupd.FS

	// The helper's capabilities alone, cached on the same stat signature and
	// time limit as facts, for the patch_actions report (PATCH-DASH-001 AD-010).
	caps     helperCaps
	capsOK   bool
	capsAt   time.Time
	capsKey  string
	capsHave bool
	// capsAsked is when a question last got no answer; a report waits capsReportPause
	// before it asks again.
	capsAsked    time.Time
	capsAskedKey string
}

// patchActionEntry ties one new patch action to the request version a helper
// must accept for it, and says whether this agent can send that request.
type patchActionEntry struct {
	action        string
	helperVersion int
	agentSends    bool
}

// patchActionTable lists the new patch actions in report order. agentSends says
// whether this agent has code that writes the request: Check now (version 3)
// does since slice 6, Security only (version 4) since slice 9; there is none yet for
// version 5, so it must not announce it even when the helper accepts it.
// The slice that adds each request flips its entry.
var patchActionTable = []patchActionEntry{
	{models.PatchActionCheck, 3, true},
	{models.PatchActionSecurityOnly, 4, true},
	{models.PatchActionSelected, 5, false},
}

// derivePatchActions returns the actions that both the agent sends and the
// helper accepts, in table order, never nil. An unreadable helper answer
// (capsOK false) supports none.
func derivePatchActions(table []patchActionEntry, caps helperCaps, capsOK bool) []string {
	actions := []string{}
	for _, entry := range table {
		if !capsOK || !entry.agentSends {
			continue
		}
		for _, v := range caps.versions {
			if v == entry.helperVersion {
				actions = append(actions, entry.action)
				break
			}
		}
	}
	// An agent that sends Security only, whose helper answered and accepts other new
	// actions but not this one, says so with a marker. The server then names the
	// helper (re-run install.sh) instead of the agent, which a slice 6 agent with a
	// version 3 helper would also need: it reports the same [check] without the
	// marker. An empty list stays "old helper" as before. It is a marker, never an
	// action (S9).
	for _, entry := range table {
		if capsOK && len(actions) > 0 && entry.action == models.PatchActionSecurityOnly && entry.agentSends && !slices.Contains(actions, entry.action) {
			actions = append(actions, models.PatchActionAgentSecurityOnly)
		}
	}
	return actions
}

// capsReportPause is how long a report waits before it asks the helper again after
// a question that got no answer. A command may always ask (once per call).
const capsReportPause = 60 * time.Second

// helperAnswerError marks a failure of the capabilities question that still is an
// answer about the helper: it is not there, fails the trust check or cannot be
// executed. It is kept like any other answer (PATCH-DASH-001 S6-02).
type helperAnswerError struct{ err error }

func (e helperAnswerError) Error() string { return e.err.Error() }
func (e helperAnswerError) Unwrap() error { return e.err }

// helperDidAnswer says whether the outcome of one question is an answer: the
// helper printed its text, or exited by itself with any code, or is provably
// absent. The 5 second limit, a signal, a cancelled caller and any other start
// error are not answers and are never kept.
func helperDidAnswer(err error) bool {
	if err == nil {
		return true
	}
	var marked helperAnswerError
	if errors.As(err, &marked) {
		return true
	}
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.Exited()
}

// helperCapabilities returns the helper's --capabilities answer, reused for ten
// minutes while the helper, the policy file and the drop-in are unchanged. It
// runs no package manager and needs no root.
//
// answered is false when no real answer exists: the question failed without one
// and there is no earlier answer for the same file signature. Then ok is false and
// the caller must not read it as "the helper is too old". After a question
// without an answer the last real answer for the same signature is used, whatever
// its age; a report asks again after capsReportPause at the earliest, a command
// (command true) may always ask. A cancelled caller never starts the pause.
func (a *Agent) helperCapabilities(ctx context.Context, command bool) (caps helperCaps, ok, answered bool) {
	m := a.maintenance()
	key := ""
	if m.signature != nil {
		key = m.signature()
	}
	now := a.clock().Now()
	a.extra.mu.Lock()
	if a.extra.capsHave && key != "" && key == a.extra.capsKey && now.Sub(a.extra.capsAt) < extraFactsTTL {
		caps, ok = a.extra.caps, a.extra.capsOK
		a.extra.mu.Unlock()
		return caps, ok, true
	}
	earlier := func() (helperCaps, bool, bool) {
		if a.extra.capsHave && key != "" && key == a.extra.capsKey {
			return a.extra.caps, a.extra.capsOK, true
		}
		return helperCaps{}, false, false
	}
	if !command && !a.extra.capsAsked.IsZero() && a.extra.capsAskedKey == key && now.Sub(a.extra.capsAsked) < capsReportPause {
		caps, ok, answered = earlier()
		a.extra.mu.Unlock()
		return caps, ok, answered
	}
	a.extra.mu.Unlock()

	var err error = errors.New("no capabilities function")
	var out []byte
	if m.capabilities != nil {
		out, err = m.capabilities(ctx)
	}
	if ctx.Err() == nil && !helperDidAnswer(err) {
		a.extra.mu.Lock()
		a.extra.capsAsked, a.extra.capsAskedKey = now, key
		caps, ok, answered = earlier()
		a.extra.mu.Unlock()
		return caps, ok, answered
	}
	if ctx.Err() != nil && !helperDidAnswer(err) {
		a.extra.mu.Lock()
		caps, ok, answered = earlier()
		a.extra.mu.Unlock()
		return caps, ok, answered
	}
	if err == nil {
		caps, ok = parseCapabilities(string(out))
	}
	a.extra.mu.Lock()
	a.extra.caps, a.extra.capsOK, a.extra.capsAt, a.extra.capsKey, a.extra.capsHave = caps, ok, now, key, true
	a.extra.capsAsked = time.Time{}
	a.extra.mu.Unlock()
	return caps, ok, true
}

// reportableActions is what updates.patch_actions says when the helper did not
// answer and nothing earlier is known: every action this agent can send, because
// root decides again at each request (S6-02).
func reportableActions(table []patchActionEntry) []string {
	actions := []string{}
	for _, entry := range table {
		if entry.agentSends {
			actions = append(actions, entry.action)
		}
	}
	return actions
}

// stampPatchActions sets updates.patch_actions on an apt or dnf report: the new
// actions the helper accepts and this agent sends, so absent means an old agent
// and an empty list an old helper (PATCH-DASH-001 AD-010). dnf hosts never use
// the helper and report an empty list. Other hosts report nothing.
func (a *Agent) stampPatchActions(ctx context.Context, info *models.UpdateInfo) {
	var actions []string
	switch info.PackageManager {
	case "apt":
		caps, ok, answered := a.helperCapabilities(ctx, false)
		if answered {
			actions = derivePatchActions(patchActionTable, caps, ok)
		} else {
			actions = reportableActions(patchActionTable)
		}
	case "dnf":
		actions = []string{}
	default:
		return
	}
	info.PatchActions = models.NewPatchActionList(actions...)
}

func (a *Agent) extraFS() extraupd.FS {
	if a.extra.fs != nil {
		return a.extra.fs
	}
	return extraupd.OSRoot()
}

// extraRootFacts reads the helper capabilities, the root policy and the unit's
// effective backstop. They are reused for ten minutes while the helper, the
// policy file and the drop-in are unchanged (stat signature).
func (a *Agent) extraRootFacts(ctx context.Context) extraFacts {
	m := a.maintenance()
	key := ""
	if m.signature != nil {
		key = m.signature()
	}
	now := a.clock().Now()
	a.extra.mu.Lock()
	if a.extra.have && key != "" && key == a.extra.facts.key && now.Sub(a.extra.facts.at) < extraFactsTTL {
		facts := a.extra.facts
		a.extra.mu.Unlock()
		// The helper answer has its own cache (helperCapabilities); a question that got no
		// answer is never kept here either, so DietPi stays unsupported_helper for that report only.
		facts.caps, facts.capsOK, _ = a.helperCapabilities(ctx, false)
		return facts
	}
	a.extra.mu.Unlock()

	facts := extraFacts{at: now, key: key}
	facts.caps, facts.capsOK, _ = a.helperCapabilities(ctx, false)
	if m.rootPolicy != nil {
		if data, err := m.rootPolicy(); err == nil {
			if ids, perr := extraupd.ParsePolicy(data); perr == nil {
				facts.policy, facts.policyOK = ids, true
			}
		}
	}
	if m.unitShow != nil {
		if out, err := m.unitShow(ctx); err == nil {
			if unit, perr := maintenance.ParseUnitShow(out); perr == nil {
				facts.unit, facts.unitOK = unit, true
			}
		}
	}
	if ctx.Err() != nil {
		return facts
	}
	kept := facts
	kept.caps, kept.capsOK = helperCaps{}, false
	a.extra.mu.Lock()
	a.extra.facts, a.extra.have = kept, true
	a.extra.mu.Unlock()
	return facts
}

// extraReadiness decides FR-024 for one present updater. The first matching
// reason wins, in AD-010's order.
func (a *Agent) extraReadiness(id string, src extraupd.Source, trustedOwner string, facts extraFacts) string {
	listed := false
	for _, v := range a.config.Commands.EnabledExtraUpdaters() {
		if v == id {
			listed = true
		}
	}
	switch {
	case !listed:
		return models.ExtraReadinessNotOptedIn
	case !a.config.Commands.AllowPatching:
		return models.ExtraReadinessPatchingDisabled
	case !facts.capsOK || !facts.caps.supports(id):
		return models.ExtraReadinessUnsupportedHelper
	case !facts.policyOK || !extraupd.PolicyListsImplemented(facts.policy, id):
		return models.ExtraReadinessRootSideMissing
	case !facts.unitOK || facts.unit.RuntimeMax < maintenance.ExtraMinBackstop || facts.unit.PrivateTmp != "no" || facts.unit.MountFlags != "":
		return models.ExtraReadinessRootSideMissing
	case !src.Readable || src.Owner != trustedOwner:
		return models.ExtraReadinessNonDefaultUpdateSource
	}
	return models.ExtraReadinessEnabled
}

// stampExtraReadiness fills Readiness on telemetry entries (FR-024).
func (a *Agent) stampExtraReadiness(ctx context.Context, list []models.ExtraUpdater) {
	if len(list) == 0 {
		return
	}
	facts := a.extraRootFacts(ctx)
	fs := a.extraFS()
	for i := range list {
		list[i].Readiness = a.readinessOf(list[i].ID, fs, facts)
	}
}

func (a *Agent) readinessOf(id string, fs extraupd.FS, facts extraFacts) string {
	u, ok := extraupd.Lookup(id)
	if !ok {
		return models.ExtraReadinessNotOptedIn
	}
	return a.extraReadiness(id, u.Source(fs), u.Apply().TrustedOwner, facts)
}

// extraEntry is one present updater in a run plan.
type extraEntry struct {
	entry     models.ExtraUpdater
	readiness string
}

// extraPlan is what one os_update does about extra updaters (AD-010).
type extraPlan struct {
	mode     string
	present  []extraEntry
	excluded bool
	budget   bool
	// request lists the enabled updaters, in registry order, for a version 2
	// request. Empty means a version 1 request.
	request []string
}

func (p *extraPlan) sendsV2() bool { return p != nil && len(p.request) > 0 }

// planExtras detects the present updaters and decides what the request carries.
// It returns nil for repair mode and on hosts with no present updater, so those
// runs are exactly what they were before this story (FR-026, FR-066).
func (a *Agent) planExtras(ctx context.Context, mode string, params map[string]interface{}) *extraPlan {
	if mode == "repair" {
		return nil
	}
	fs := a.extraFS()
	present := extraupd.DetectAll(ctx, fs)
	if len(present) == 0 {
		return nil
	}
	plan := &extraPlan{mode: mode, budget: models.ExtraUpdaterBudget(params)}
	plan.excluded, _ = params[models.ParamExcludeExtraUpdaters].(bool)
	facts := a.extraRootFacts(ctx)
	for _, e := range present {
		e.Readiness = a.readinessOf(e.ID, fs, facts)
		plan.present = append(plan.present, extraEntry{entry: e, readiness: e.Readiness})
		if e.Readiness == models.ExtraReadinessEnabled && plan.budget && !plan.excluded {
			plan.request = append(plan.request, e.ID)
		}
	}
	return plan
}

// aptWordsOf says how the apt part of a finished run is worded in the first line
// of a message.
func aptWordsOf(r commandExecResult) string {
	switch {
	case r.Status == models.ResultStatusSuccess:
		return "succeeded"
	case r.Reason == models.ReasonRestarted:
		return "interrupted"
	}
	return "failed"
}

// applyExtraV1Lines adds the per-updater lines to the result of a run that sent
// a version 1 request, where the worker recorded nothing about updaters
// (AD-010). Status is re-read after the run so a skipped update shows what is
// still pending.
func (a *Agent) applyExtraV1Lines(ctx context.Context, commandID string, plan *extraPlan, r commandExecResult) commandExecResult {
	if plan == nil || plan.sendsV2() || r.Detached || r.Step == models.StepPrecheck {
		return r
	}
	aptOK := r.Status == models.ResultStatusSuccess
	fresh := map[string]models.ExtraUpdater{}
	for _, e := range extraupd.DetectAll(ctx, a.extraFS()) {
		fresh[e.ID] = e
	}
	var words, details []string
	for _, p := range plan.present {
		e := p.entry
		if now, ok := fresh[e.ID]; ok {
			e.Status, e.UnknownReason, e.AvailableVersion = now.Status, now.UnknownReason, now.AvailableVersion
		}
		outcome, reason := "", ""
		switch {
		case !aptOK:
			reason = maintenance.SkipAptNotSuccessful
		case plan.excluded:
			reason = "excluded_by_operator"
		case p.readiness != models.ExtraReadinessEnabled:
			reason = maintenance.SkipNotEnabled
		case e.Status == models.ExtraStatusUnknown:
			reason = maintenance.SkipStatusUnknown
		case e.Status == models.ExtraStatusUpToDate:
			reason = maintenance.SkipNothingPending
		default:
			// Enabled and pending, but the server did not extend this run's budget,
			// so the worker was never asked (AF-7). Nothing started, so the run
			// stays successful and the refusal is reported as an event
			// (DIETPI-PATH-001 FR-012, FR-014).
			reason = maintenance.SkipInsufficientTime
			a.extraRefusalEvent(commandID, e.ID, reason)
		}
		outcome = "skipped (" + reason + ")"
		words = append(words, e.ID+": "+outcome)
		line := e.ID + ": " + outcome
		if reason == maintenance.SkipNotEnabled {
			line += "; readiness: " + p.readiness
		}
		if reason == maintenance.SkipInsufficientTime {
			line += "; the server did not allow the extended time for this run"
		}
		details = append(details, line)
	}
	if len(words) == 0 {
		return r
	}
	first := "apt: " + aptWordsOf(r) + "; " + strings.Join(words, "; ")
	msg := first
	if r.Message != "" {
		msg += "\n" + r.Message
	}
	r.Message = msg + "\n" + strings.Join(details, "\n")
	return r
}

// extraRebootEntry is the pseudo-entry a scheduled run adds to
// RebootClassApplied when an updater succeeded and a reboot is now required
// (OQ-A5, DEC-008). It is the updater's own identifier.
func extraRebootEntries(rec maintenance.Record) []string {
	if rec.Version != maintenance.RequestVersionExtra || !rec.IncludeRebootClass || rec.Mode == "repair" || rec.Outcome != "success" {
		return nil
	}
	var out []string
	for _, u := range rec.ExtraUpdaters {
		if u.Outcome == maintenance.UpdaterSuccess && u.RebootRequiredAfter {
			out = append(out, u.ID)
		}
	}
	return out
}

// extraStepName is the progress step of an updater, matching models.StepPattern.
func extraStepName(id string, outcome string) string {
	name := "extra_" + strings.ReplaceAll(id, "-", "_")
	if outcome != "" {
		name += "_" + outcome
	}
	return name
}

// reportExtraProgress emits, from a root record, one start and one end progress
// step and agent event per updater that ran, at most once each across agent
// restarts (FR-044, FR-045). Both are recorded durably first: when the marker
// cannot be written, nothing is sent.
func (a *Agent) reportExtraProgress(cr *cmdRun, commandID string, rec maintenance.Record) {
	for _, u := range rec.ExtraUpdaters {
		if u.Refused() {
			// A refusal never started, so there is no start event and no step:
			// one warning end event carries the reason (FR-014).
			a.extraRefusalEvent(commandID, u.ID, u.Reason)
			continue
		}
		if u.StartedAt == nil && u.Outcome != maintenance.UpdaterRunning {
			continue
		}
		a.extraEvent(cr, commandID, u.ID, "start", "")
		if u.Outcome != maintenance.UpdaterRunning {
			a.extraEvent(cr, commandID, u.ID, "end", u.Outcome)
		}
	}
}

// extraRefusalEvent sends the one warning extra_updater_finished event of an
// updater the step refused to start. It shares the durable "<id>:end" marker of
// the normal end event, so it is sent at most once per command and updater,
// across restarts. When the marker cannot be written nothing is sent.
func (a *Agent) extraRefusalEvent(commandID, id, reason string) {
	if a.inflight == nil {
		return
	}
	added, err := a.inflight.AddExtraEvent(commandID, id+":end")
	if err != nil {
		slog.Warn("extra updater: event marker not durable; event not sent", "command_id", commandID, "updater", id, "error", err)
		return
	}
	if !added {
		return
	}
	evt := &models.AgentEvent{
		Type: models.EventExtraUpdaterFinished, Severity: models.SeverityWarning,
		Message:   fmt.Sprintf("%s update skipped: %s", id, reason),
		CommandID: commandID, Updater: id, Outcome: maintenance.UpdaterSkipped, Reason: reason,
	}
	slog.Warn("extra updater step refused", "command_id", commandID, "updater", id, "reason", reason)
	a.notifyEvent(func(ctx context.Context) {
		if err := a.tr.ReportEvent(ctx, evt); err != nil {
			slog.Warn("extra updater: event not delivered", "type", evt.Type, "updater", id, "error", err)
		}
	})
}

func (a *Agent) extraEvent(cr *cmdRun, commandID, id, kind, outcome string) {
	if a.inflight == nil {
		return
	}
	added, err := a.inflight.AddExtraEvent(commandID, id+":"+kind)
	if err != nil {
		slog.Warn("extra updater: event marker not durable; event not sent", "command_id", commandID, "updater", id, "error", err)
		return
	}
	if !added {
		return
	}
	evt := &models.AgentEvent{CommandID: commandID, Updater: id}
	if kind == "start" {
		evt.Type, evt.Severity = models.EventExtraUpdaterStarted, models.SeverityInfo
		evt.Message = fmt.Sprintf("%s update started", id)
		slog.Info("extra updater step started", "command_id", commandID, "updater", id)
		if cr != nil {
			cr.Step(extraStepName(id, ""))
		}
	} else {
		evt.Type, evt.Outcome = models.EventExtraUpdaterFinished, outcome
		evt.Severity = models.SeverityWarning
		if outcome == maintenance.UpdaterSuccess {
			evt.Severity = models.SeverityInfo
		}
		evt.Message = fmt.Sprintf("%s update finished: %s", id, outcome)
		slog.Info("extra updater step finished", "command_id", commandID, "updater", id, "outcome", outcome)
		if cr != nil {
			cr.Step(extraStepName(id, outcome))
		}
	}
	a.notifyEvent(func(ctx context.Context) {
		if err := a.tr.ReportEvent(ctx, evt); err != nil {
			slog.Warn("extra updater: event not delivered", "type", evt.Type, "updater", id, "error", err)
		}
	})
}

// extraProgressStep is the step an observer announces while a record shows a
// running updater, instead of the generic verify step, so the dashboard keeps
// naming the updater for the whole step.
func extraProgressStep(phase string) string {
	if id, ok := strings.CutPrefix(phase, "extra_run:"); ok && capabilityID.MatchString(id) {
		return extraStepName(id, "")
	}
	return models.StepVerify
}
