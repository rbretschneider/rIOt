package maintenance

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Added by QA Engineer (PATCH-DASH-001 slice 2). Gaps found in the engineer's
// tests: every restore test used one fixed "before" value, so a worker that read
// the times only once, or put back the first value after the second refresh,
// passed them all.

// sequencedListAge answers each read with the next value, like a host whose
// times moved between the two refreshes of one run.
type sequencedListAge struct {
	values   []ListAge
	reads    int
	restored []ListAge
}

func (s *sequencedListAge) read() (ListAge, error) {
	i := s.reads
	s.reads++
	if i >= len(s.values) {
		i = len(s.values) - 1
	}
	return s.values[i], nil
}

func (s *sequencedListAge) restore(age ListAge) error {
	s.restored = append(s.restored, age)
	return nil
}

func twoMoments() (first, second ListAge) {
	a := time.Date(2026, 10, 16, 3, 0, 0, 0, time.UTC)
	b := time.Date(2026, 12, 15, 3, 0, 1, 0, time.UTC)
	return ListAge{Dir: a, Stamp: a.Add(time.Hour), StampExists: true}, ListAge{Dir: b, Stamp: b, StampExists: true}
}

// Covers AC-067
func TestWorker_PD_AC067_QA_EachRefreshPutsBackItsOwnBeforeValue(t *testing.T) {
	first, second := twoMoments()
	cases := []struct {
		name         string
		own, post    string
		wantRestored []ListAge
		wantStamps   int
	}{
		{"both fail", partialFailureOutput, partialFailureOutput, []ListAge{first, second}, 0},
		{"own fails, post-run clean", partialFailureOutput, cleanRefreshOutput, []ListAge{first}, 1},
		{"own clean, post-run fails", cleanRefreshOutput, partialFailureOutput, []ListAge{second}, 1},
	}
	for _, c := range cases {
		g := newListAgeRig()
		seq := &sequencedListAge{values: []ListAge{first, second}}
		g.w.ListTimes, g.w.RestoreListTimes = seq.read, seq.restore
		g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: c.own}}
		g.runner.results[callPostRefresh] = scriptedResult{res: CommandResult{Output: c.post}}
		g.run(t)
		if !reflect.DeepEqual(seq.restored, c.wantRestored) {
			t.Errorf("[AC-067][C10] %s: restored %v, want %v (each refresh puts back what was read right before it)", c.name, seq.restored, c.wantRestored)
		}
		if *g.stamps != c.wantStamps {
			t.Errorf("[AC-067][C10] %s: stamped %d times, want %d", c.name, *g.stamps, c.wantStamps)
		}
	}
}

// Covers AC-067
func TestWorker_PD_AC067_QA_V2EachRefreshPutsBackItsOwnBeforeValue(t *testing.T) {
	first, second := twoMoments()
	cases := []struct {
		name         string
		own, post    string
		wantRestored []ListAge
		wantStamps   int
	}{
		{"own fails, post-run clean", partialFailureOutput, cleanRefreshOutput, []ListAge{first}, 1},
		{"own clean, post-run fails", cleanRefreshOutput, partialFailureOutput, []ListAge{second}, 1},
	}
	for _, c := range cases {
		g := newDRRig(t)
		g.runner.after[upgradeKey] = g.cfg.bump
		seq := &sequencedListAge{values: []ListAge{first, second}}
		g.w.ListTimes, g.w.RestoreListTimes = seq.read, seq.restore
		g.pr.refreshResult[1] = CommandResult{Output: c.own}
		g.pr.refreshResult[2] = CommandResult{Output: c.post}
		rec := mustRun(t, g, false)
		if !reflect.DeepEqual(seq.restored, c.wantRestored) {
			t.Errorf("[AC-067][C10] v2 %s: restored %v, want %v", c.name, seq.restored, c.wantRestored)
		}
		if g.touch.calls != c.wantStamps {
			t.Errorf("[AC-067][C10] v2 %s: stamped %d times, want %d", c.name, g.touch.calls, c.wantStamps)
		}
		if rec.Outcome != "success" {
			t.Errorf("[AC-067] v2 %s: outcome %q, want success", c.name, rec.Outcome)
		}
	}
}

// A failing own refresh (non-zero exit) also ends the stored output with the
// AD-007 line. The engineer's report names only the post-run pins; this pins the
// own-refresh case too, so the behaviour is a decision and not an accident.
// Covers AC-067
func TestWorker_PD_AC067_QA_OwnRefreshExitFailureEndsOutputWithTheLine(t *testing.T) {
	g := newListAgeRig()
	g.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: "E: Could not get lock", ExitCode: 100}, err: errors.New("refresh failed")}
	rec, _ := g.w.Execute(t.Context(), testRequest())
	if !strings.HasSuffix(rec.Output, "\n[refresh]\nE: Could not get lock"+listAgeNotReset) {
		t.Errorf("[AC-067] output of a failed own refresh ends %q", rec.Output)
	}
	if rec.Outcome != "error" || rec.ExitCode != 100 || rec.Summary != "refresh failed: refresh failed" {
		t.Errorf("[AC-067] outcome, exit code or summary changed: %q %d %q", rec.Outcome, rec.ExitCode, rec.Summary)
	}
}

// The AD-007 line is the only text the list-age handling may add to the output
// of a refresh that was complete: a clean refresh with the seams wired must give
// the byte-identical record of a worker with no list-age seams at all.
// Covers AC-067
func TestWorker_PD_AC067_QA_CleanRunRecordIsIdenticalWithSeamsWired(t *testing.T) {
	bare := newListAgeRig()
	bare.w.ListTimes, bare.w.RestoreListTimes = nil, nil
	bare.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	bare.runner.results[callPostRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	want := bare.run(t)

	wired := newListAgeRig()
	wired.runner.results[callRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	wired.runner.results[callPostRefresh] = scriptedResult{res: CommandResult{Output: cleanRefreshOutput}}
	got := wired.run(t)

	if !reflect.DeepEqual(got, want) {
		t.Errorf("[AC-067] wiring the list-age seams changed the record of a clean run\n got: %+v\nwant: %+v", got, want)
	}
	if !reflect.DeepEqual(wired.store.records, bare.store.records) {
		t.Errorf("[AC-067] wiring the list-age seams changed an intermediate record")
	}
}
