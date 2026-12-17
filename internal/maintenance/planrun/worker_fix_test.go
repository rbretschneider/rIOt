package planrun

// Tests of the fix round after the QA and security review of slice 9
// (docs/qa/PATCH-DASH-001-s9-qa-report.md, docs/security/PATCH-DASH-001-s9-code-review.md).
// Each test names the finding it closes.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// S9-02, C36: a security update that apt keeps back, or a pin holds back, is named
// as a security update that was not installed, with its reason and the way out. It
// is never called "not part of the security set".
func TestRun_PD_AC077_S902_AKeptBackSecurityUpdateIsNamedAsNotInstalled(t *testing.T) {
	q := newQAWorld(t, []pkg{
		{name: "sec-a", before: "1", after: "2", security: true, inP: true, upgradable: true},
		{name: "pin-b", before: "1", after: "2", security: true}, // offered by the list, not in F: a pin or apt keeps it back
	})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-077] result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	for _, want := range []string{"1 security update was not installed. Use Patch everything.", "pin-b", "kept back by apt or held back by a pin"} {
		if !strings.Contains(rec.Summary, want) {
			t.Errorf("[AC-077] the summary lacks %q:\n%s", want, rec.Summary)
		}
	}
	if strings.Contains(rec.Summary, "not part of the security set") {
		t.Errorf("[AC-077] a pending security update must never be called not part of the security set:\n%s", rec.Summary)
	}
}

// DEF-3: more than 10 changes are listed as ten and "and N more".
func TestRun_PD_AC029_DEF3_MoreThanTenChangesEndWithAndNMore(t *testing.T) {
	q := newQAWorld(t, secPkgs(12))
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-029] result %q err %v", rec.Result, err)
	}
	want := "Installed 12 packages: sec-001 1 -> 2, sec-002 1 -> 2"
	if !strings.HasPrefix(rec.Summary, want) || !strings.Contains(rec.Summary, "sec-010 1 -> 2 and 2 more.") || strings.Contains(rec.Summary, "sec-011") {
		t.Errorf("[AC-029] the first line must list ten changes and then say how many more:\n%s", rec.Summary)
	}
	one := newQAWorld(t, secPkgs(1))
	rec, _, _ = one.run(t)
	if !strings.HasPrefix(rec.Summary, "Installed 1 package: sec-001 1 -> 2.") {
		t.Errorf("[AC-029] one package reads singular: %q", rec.Summary)
	}
}

// ADD 6.5: if every update that was not installed is held, the last sentence says so
// instead of sending the owner to Patch everything, which would not install it either.
func TestRun_PD_AC077_ADD65_HeldUpdatesAreHeldOnThisHost(t *testing.T) {
	q := newQAWorld(t, []pkg{
		{name: "held-a", before: "1", after: "2", held: true, security: true},
		{name: "held-b", before: "1", after: "2", held: true, security: true},
	})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultNothing {
		t.Fatalf("[AC-077] result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	if !strings.HasPrefix(rec.Summary, "2 security updates were not installed. They are held on this host.") || strings.Contains(rec.Summary, "Use Patch everything") {
		t.Errorf("[AC-077] all held: %q", rec.Summary)
	}
}

// ADD 6.5: M = 0 with a dropped list says that there may be more; the lines of the
// sources and of the rebuilt packages carry their reason.
func TestResultText_PD_AC033_ADD65_DroppedListAndSourceLines(t *testing.T) {
	f := resultFacts{left: maintenance.LeftOutSummary{ListsDropped: true}, dropped: 1, droppedSources: "other.example",
		sources: "deb.example", key: maintenance.KeyTextNotNamed, notCompared: 2}
	got := installedSummary([]maintenance.PlanItem{{Token: "a", Before: "1", After: "2"}}, f)
	for _, want := range []string{
		"Installed 1 package. A security list was not counted, so there may be more security updates. Use Patch everything.\nInstalled: a 1 -> 2.",
		"\nSecurity lists from: deb.example (signing key not named in the apt source).",
		"\nNot counted as security: other.example (signing key not named or not the distribution's).",
		"\nNot compared: 2 packages are rebuilt by the Raspberry Pi repository. Use Patch everything for their updates.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("[AC-033] the text lacks %q:\n%s", want, got)
		}
	}
}

// S9-09: the section is closed and the refresh after the install has run before the
// record is final, on the installed path and on the failed path.
type orderHost struct {
	*qaWorld
	store *memStore
	seen  bool
	final bool
	open  int
}

func (h *orderHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	if h.world.installed && strings.HasSuffix(strings.Join(cmd.Args(), " "), " update") {
		h.seen, h.final, h.open = true, h.store.final != nil, h.locks.opened-h.locks.closed
	}
	return h.qaWorld.Run(ctx, cmd)
}

func TestRun_PD_AC060_S909_TheRecordIsFinalOnlyAfterTheSectionAndTheRefreshAreDone(t *testing.T) {
	for name, fail := range map[string]bool{"installed": false, "failed install": true} {
		t.Run(name, func(t *testing.T) {
			q := newQAWorld(t, secPkgs(1))
			q.world.fpAfterInstall = "fp2"
			if fail {
				q.world.installOut = maintenance.PlanOutput{ExitCode: 100, Stderr: "E: Sub-process /usr/bin/dpkg returned an error code (1)"}
			}
			store := &memStore{t: t}
			h := &orderHost{qaWorld: q, store: store}
			worker, _, _ := newWorker(t, q.world)
			worker.Store, worker.Host = store, h
			rec, _ := worker.Run(context.Background(), request())
			if !h.seen {
				t.Fatalf("[AC-060] the refresh after the install did not run; result %q", rec.Result)
			}
			if h.final || h.open != 0 {
				t.Errorf("[AC-060] when the refresh ran, the record was final=%v and %d lock sets were open", h.final, h.open)
			}
			if !strings.Contains(rec.Output, "[refresh_after]") {
				t.Errorf("[AC-060] the final record lacks the note of the refresh after the install:\n%s", rec.Output)
			}
			if fail && rec.Result != maintenance.PlanResultFailed {
				t.Errorf("[AC-060] result %q, want failed", rec.Result)
			}
		})
	}
}

// slowHost adds extra time to the clock for every command.
type slowHost struct {
	*qaWorld
	extra time.Duration
}

func (h *slowHost) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	h.world.now = h.world.now.Add(h.extra)
	return h.qaWorld.Run(ctx, cmd)
}

// S9-11: the cheap reads of the first step share one deadline of 15 seconds, as the
// budget table counts them. A host whose reads take 8 seconds each is stopped at the
// third command and nothing is refreshed, downloaded or installed.
func TestRun_PD_AC070_S911_TheEarlyReadsShareOneDeadline(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	h := &slowHost{qaWorld: q, extra: 7 * time.Second}
	worker, store, _ := newWorker(t, q.world)
	worker.Host = h
	rec, err := worker.Run(context.Background(), request())
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPlanUnverified {
		t.Fatalf("[AC-070] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if q.did(" update") || q.changed() || store.final == nil {
		t.Errorf("[AC-070] a slow first step must stop before the refresh: %v", q.ran)
	}
}

// S9-10: the end of the run and every time left are measured with Go's monotonic
// reading, so a wall clock that is set back cannot stretch the run past the unit
// limit. The times written into a record are UTC without that reading.
func TestRun_PD_AC070_S910_TheRunClockKeepsTheMonotonicReading(t *testing.T) {
	w := &Worker{Host: realClock{}}
	if got := w.now().String(); !strings.Contains(got, "m=") {
		t.Errorf("[AC-070] the run clock lost the monotonic reading: %s", got)
	}
	r := &run{w: w, started: w.now()}
	if at := r.at(); at.Location() != time.UTC || strings.Contains(at.String(), "m=") {
		t.Errorf("[AC-070] a record time must be plain UTC: %s", at)
	}
}

type realClock struct{ maintenance.Host }

func (realClock) Now() time.Time { return time.Now() }

// Sanity of the text of a stop before the install, which promises nothing about marks.
func TestRun_PD_AC077_S906_AStopBeforeTheInstallSaysNothingAboutMarks(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	ctx, cancel := context.WithCancel(context.Background())
	q.cancelAt, q.cancel = 2, cancel
	worker, _, _ := newWorker(t, q.world)
	worker.Host = q
	rec, _ := worker.Run(ctx, request())
	cancel()
	if strings.Contains(rec.Summary, "marked as manually") || !strings.Contains(rec.Summary, fmt.Sprint("Nothing was installed")) {
		t.Errorf("[AC-077] %q", rec.Summary)
	}
}
