package maintenance

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// PATCH-DASH-001 AD-007 at the worker: every refresh of version 1 and version 2
// is scanned, a failed one is not stamped, and both list times are put back.
// The package commands, the outcome and the summary stay as they were.

// partialFailureOutput is apt 2.6 or 3.0 after one unreachable source when the
// refresh is not run with APT::Update::Error-Mode=any: lines of failure, exit 0.
const partialFailureOutput = "Hit:1 http://deb.example.invalid/debian trixie InRelease\n" +
	"Err:2 http://127.0.0.1:9/debian trixie InRelease\n  Unable to connect to 127.0.0.1:9:\n" +
	"W: Failed to fetch http://127.0.0.1:9/debian/dists/trixie/InRelease  Unable to connect\n" +
	"W: Some index files failed to download. They have been ignored, or old ones used instead.\n"

// fakeListAge stands in for the two list times. It records what was restored.
type fakeListAge struct {
	before     ListAge
	readErr    error
	restoreErr error
	reads      int
	restored   []ListAge
}

func newFakeListAge() *fakeListAge {
	at := time.Date(2026, 10, 16, 3, 0, 0, 0, time.UTC)
	return &fakeListAge{before: ListAge{Dir: at, Stamp: at.Add(time.Hour), StampExists: true}}
}

func (f *fakeListAge) read() (ListAge, error) {
	f.reads++
	return f.before, f.readErr
}

func (f *fakeListAge) restore(age ListAge) error {
	f.restored = append(f.restored, age)
	return f.restoreErr
}

func (f *fakeListAge) wire(w *Worker) {
	w.ListTimes, w.RestoreListTimes = f.read, f.restore
}

// scriptedResult gives one command, by call index, its own result.
type scriptedResult struct {
	res CommandResult
	err error
}

// scriptedRunner records every command like recordingRunner and answers the
// call indexes in results; every other call succeeds with no output.
type scriptedRunner struct {
	calls   []invocation
	results map[int]scriptedResult
}

func (r *scriptedRunner) Run(_ context.Context, p string, a ...string) (CommandResult, error) {
	i := len(r.calls)
	r.calls = append(r.calls, invocation{p, append([]string(nil), a...)})
	if s, ok := r.results[i]; ok {
		return s.res, s.err
	}
	return CommandResult{}, nil
}

type listAgeRig struct {
	w      *Worker
	runner *scriptedRunner
	store  *memoryStore
	age    *fakeListAge
	stamps *int
}

// newListAgeRig is a version 1 worker that changes its apt configuration during
// the upgrade, so the post-run refresh (call 7) happens too.
func newListAgeRig() *listAgeRig {
	store := &memoryStore{}
	runner := &scriptedRunner{results: map[int]scriptedResult{}}
	w := &Worker{Store: store, Runner: runner, Now: func() time.Time { return time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC) }}
	w.Sources, _ = sourcesSequence("before-run", "after-upgrade")
	touch, stamps := countingTouch()
	w.TouchLists = touch
	age := newFakeListAge()
	age.wire(w)
	return &listAgeRig{w: w, runner: runner, store: store, age: age, stamps: stamps}
}

func (g *listAgeRig) run(t *testing.T) Record {
	t.Helper()
	rec, err := g.w.Execute(context.Background(), testRequest())
	if err != nil {
		t.Fatalf("run failed: %v (summary %q)", err, rec.Summary)
	}
	return rec
}

// withoutOutput blanks the field that AD-007 may extend, so that the rest of a
// record can be compared byte for byte.
func withoutOutput(rec Record) Record {
	rec.Output = ""
	return rec
}

func TestWorker_PD_AC067_CompleteRefreshesStampAndRestoreNothing(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	g.runner.results[callPostRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	rec := g.run(t)
	if *g.stamps != 2 {
		t.Errorf("[AC-067] lists stamped %d times, want 2 (own refresh and post-run refresh)", *g.stamps)
	}
	if len(g.age.restored) != 0 {
		t.Errorf("[AC-067] times put back after complete refreshes: %v", g.age.restored)
	}
	if strings.Contains(rec.Output, "[lists_stamp]") {
		t.Errorf("[AC-067] a complete refresh left a [lists_stamp] line: %q", rec.Output)
	}
}

func TestWorker_PD_AC067_ListTimesAreReadBeforeEachRefresh(t *testing.T) {
	g := newListAgeRig()
	g.run(t)
	if g.age.reads != 2 {
		t.Errorf("[AC-067] list times read %d times, want 2 (before the own refresh and before the post-run refresh)", g.age.reads)
	}
}

func TestWorker_PD_AC067_FullPartialFailureKeepsListAge(t *testing.T) {
	clean := newListAgeRig()
	cleanRec := clean.run(t)

	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: partialFailureOutput}}
	rec := g.run(t)

	if rec.Outcome != "success" || rec.ExitCode != 0 {
		t.Fatalf("[AC-067][C10] outcome %q exit %d, want success 0: a failed refresh must not change the run", rec.Outcome, rec.ExitCode)
	}
	if want := 1; *g.stamps != want {
		t.Errorf("[AC-067][C10] lists stamped %d times, want %d (only the complete post-run refresh)", *g.stamps, want)
	}
	if want := []ListAge{g.age.before}; !reflect.DeepEqual(g.age.restored, want) {
		t.Errorf("[AC-067][C10] restored %v, want exactly the times read before the refresh %v", g.age.restored, want)
	}
	if n := strings.Count(rec.Output, "[lists_stamp] a package list failed; list age not reset"); n != 1 {
		t.Errorf("[AC-067][C10] the record output has the list-age line %d times, want 1: %q", n, rec.Output)
	}
	if !reflect.DeepEqual(phasesOf(g.runner), phasesOf(clean.runner)) {
		t.Errorf("[AC-067] package commands changed\n got: %v\nwant: %v", phasesOf(g.runner), phasesOf(clean.runner))
	}
	if !reflect.DeepEqual(withoutOutput(rec), withoutOutput(cleanRec)) {
		t.Errorf("[AC-067] the record differs from a clean run beyond its output\n got: %+v\nwant: %+v", withoutOutput(rec), withoutOutput(cleanRec))
	}
}

func phasesOf(r *scriptedRunner) []string {
	var out []string
	for _, c := range r.calls {
		out = append(out, c.path+" "+strings.Join(c.args, " "))
	}
	return out
}

func TestWorker_PD_AC067_EveryMarkerStopsTheStamp(t *testing.T) {
	lines := []string{
		"Err:2 http://127.0.0.1:9/debian trixie InRelease",
		"E: Failed to fetch x",
		"Error: Failed to fetch x",
		"W: Failed to fetch x",
		"Warning: Failed to fetch x",
		"W: Some index files failed to download.",
		"Warning: Some index files failed to download.",
		"W: An error occurred during the signature verification.",
		"Warning: An error occurred during the signature verification.",
	}
	for _, line := range lines {
		g := newListAgeRig()
		g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: "Hit:1 x\n" + line + "\n"}}
		g.run(t)
		if *g.stamps != 1 || len(g.age.restored) != 1 {
			t.Errorf("[AC-067][C10] marker %q: stamped %d times (want 1), restored %d times (want 1)", line, *g.stamps, len(g.age.restored))
		}
	}
}

func TestWorker_PD_AC067_NewMessageStyleStopsTheStamp(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: "Hit:1 x\nWarning: Failed to fetch http://127.0.0.1:9/ Unable to connect\nWarning: Some index files failed to download. They have been ignored, or old ones used instead.\n"}}
	rec := g.run(t)
	if rec.Outcome != "success" {
		t.Fatalf("[AC-067][C24] outcome %q, want success", rec.Outcome)
	}
	if len(g.age.restored) != 1 {
		t.Errorf("[AC-067][C24] list times restored %d times, want 1 for an apt 3 refresh that only prints Warning:", len(g.age.restored))
	}
}

func TestWorker_PD_AC067_CutOutputStopsTheStamp(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput, Truncated: true}}
	g.run(t)
	if *g.stamps != 1 || len(g.age.restored) != 1 {
		t.Errorf("[AC-067] cut output: stamped %d times (want 1), restored %d times (want 1)", *g.stamps, len(g.age.restored))
	}
}

func TestWorker_PD_AC067_RefreshExitFailureRestoresAndKeepsItsOutcome(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: "E: Could not get lock", ExitCode: 100}, err: errors.New("refresh failed")}
	rec, err := g.w.Execute(context.Background(), testRequest())
	if err == nil || rec.Outcome != "error" || rec.ExitCode != 100 {
		t.Fatalf("[AC-067] a failed refresh must still end the run as before: %+v %v", rec, err)
	}
	if len(g.runner.calls) != callRefresh+1 {
		t.Errorf("[AC-067] a failed refresh must never upgrade; %d commands ran", len(g.runner.calls))
	}
	if *g.stamps != 0 || !reflect.DeepEqual(g.age.restored, []ListAge{g.age.before}) {
		t.Errorf("[AC-067][C10] stamped %d times (want 0), restored %v (want the times read before)", *g.stamps, g.age.restored)
	}
}

func TestWorker_PD_AC067_PostRunRefreshMarkerKeepsListAgeAndSummary(t *testing.T) {
	clean := newListAgeRig()
	cleanRec := clean.run(t)

	g := newListAgeRig()
	g.runner.results[callPostRefresh] = scriptedResult{res: CommandResult{Output: partialFailureOutput}}
	rec := g.run(t)

	if *g.stamps != 1 {
		t.Errorf("[AC-067][C10] lists stamped %d times, want 1 (the own refresh only)", *g.stamps)
	}
	if len(g.age.restored) != 1 {
		t.Errorf("[AC-067][C10] times restored %d times, want 1", len(g.age.restored))
	}
	if rec.Summary != cleanRec.Summary || rec.Outcome != cleanRec.Outcome {
		t.Errorf("[AC-067] the post-run refresh changed the outcome or summary: %q / %q vs %q / %q", rec.Outcome, rec.Summary, cleanRec.Outcome, cleanRec.Summary)
	}
	post, line := strings.Index(rec.Output, postRefreshMarker), strings.Index(rec.Output, "[lists_stamp] a package list failed")
	if post < 0 || line < post {
		t.Errorf("[AC-067] the list-age line (at %d) must follow [post_refresh] (at %d): %q", line, post, rec.Output)
	}
}

func TestWorker_PD_AC067_PuttingBackFailsOnlyInTheOutput(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: partialFailureOutput}}
	g.age.restoreErr = errors.New("read-only file system")
	rec := g.run(t)
	if rec.Outcome != "success" {
		t.Errorf("[AC-067] a failed restore changed the outcome to %q", rec.Outcome)
	}
	if !strings.Contains(rec.Output, "[lists_stamp] could not put the list age back: read-only file system") {
		t.Errorf("[AC-067] the output must say the times could not be put back: %q", rec.Output)
	}
	if *g.stamps != 1 {
		t.Errorf("[AC-067] a failed restore must not cause a stamp; stamped %d times, want 1 (post-run refresh)", *g.stamps)
	}
}

func TestWorker_PD_AC067_UnreadTimesAreNotGuessed(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: partialFailureOutput}}
	g.age.readErr = errors.New("lists directory is a link")
	rec := g.run(t)
	if len(g.age.restored) != 0 {
		t.Errorf("[AC-067] times restored from an unread value: %v", g.age.restored)
	}
	if !strings.Contains(rec.Output, "not read before the refresh: lists directory is a link") {
		t.Errorf("[AC-067] the output must say why nothing was put back: %q", rec.Output)
	}
	if rec.Outcome != "success" {
		t.Errorf("[AC-067] outcome %q, want success", rec.Outcome)
	}
}

func TestWorker_PD_AC067_RefreshThatNeverStartedRestoresNothing(t *testing.T) {
	g := newListAgeRig()
	g.store.failPhase = "refresh"
	_, err := g.w.Execute(context.Background(), testRequest())
	if err == nil {
		t.Fatal("[AC-067] a run whose refresh phase cannot be saved must fail")
	}
	if len(g.age.restored) != 0 || len(g.runner.calls) != callRefresh {
		t.Errorf("[AC-067] the refresh never started, yet restored %v after %d commands", g.age.restored, len(g.runner.calls))
	}
}

func TestWorker_PD_AC067_NoSeamsStillWithholdTheStamp(t *testing.T) {
	g := newListAgeRig()
	g.w.ListTimes, g.w.RestoreListTimes = nil, nil
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: partialFailureOutput}}
	rec := g.run(t)
	if *g.stamps != 1 {
		t.Errorf("[AC-067] lists stamped %d times, want 1 (post-run refresh only), whatever is wired", *g.stamps)
	}
	if strings.Contains(rec.Output, "could not put") {
		t.Errorf("[AC-067] no restore is wired, so none can have failed: %q", rec.Output)
	}
}

func TestWorker_PD_AC067_V2RefreshesAreScannedToo(t *testing.T) {
	clean := newDRRig(t)
	clean.runner.after[upgradeKey] = clean.cfg.bump
	cleanRec := mustRun(t, clean, false)

	g := newDRRig(t)
	g.runner.after[upgradeKey] = g.cfg.bump
	age := newFakeListAge()
	age.wire(g.w)
	g.pr.refreshResult[1] = CommandResult{Output: partialFailureOutput}
	g.pr.refreshResult[2] = CommandResult{Output: partialFailureOutput}
	rec := mustRun(t, g, false)

	if g.touch.calls != 0 {
		t.Errorf("[AC-067][C10] v2 stamped the lists %d times after two failed refreshes, want 0", g.touch.calls)
	}
	if len(age.restored) != 2 || age.reads != 2 {
		t.Errorf("[AC-067][C10] v2 read the times %d times and restored %d times, want 2 and 2", age.reads, len(age.restored))
	}
	if n := strings.Count(rec.Output, "[lists_stamp] a package list failed; list age not reset"); n != 2 {
		t.Errorf("[AC-067] the v2 output has the list-age line %d times, want 2: %q", n, rec.Output)
	}
	if !reflect.DeepEqual(withoutOutput(rec), withoutOutput(cleanRec)) {
		t.Errorf("[AC-067] the v2 record differs from a clean run beyond its output\n got: %+v\nwant: %+v", withoutOutput(rec), withoutOutput(cleanRec))
	}
	var refreshes []invocation
	for _, c := range g.runner.calls {
		if isRefresh(c) {
			refreshes = append(refreshes, c)
		}
	}
	if len(refreshes) != 2 || !reflect.DeepEqual(refreshes[0].args, []string{"-o", "Acquire::Retries=0", "update"}) {
		t.Errorf("[AC-067] v2 refresh commands changed: %v", refreshes)
	}
}
