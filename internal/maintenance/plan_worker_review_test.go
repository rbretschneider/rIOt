package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6).

// Covers AC-038, NFR-005: output of any size and any bytes ends as a record that validates, within
// its limits, so that the result can always be archived and read by the agent.
func TestPlanWorker_PD_AC038_HugeAndHostileOutputStillMakesAValidBoundedRecord(t *testing.T) {
	cases := map[string]CommandResult{
		"ten MiB of Hit lines":          {Output: strings.Repeat("Hit:1 http://deb.example/ stable InRelease\n", 250_000)},
		"invalid UTF-8 and NUL":         {Output: "Hit:1 http://x/\n\xff\xfe\x00bad\xc3\n"},
		"multi-byte cut at the limit":   {Output: strings.Repeat("é", PlanQuietOutputBytes)},
		"a failure marker in the cut":   {Output: strings.Repeat("x", 3*PlanQuietOutputBytes) + "\nErr:1 http://x/ stable InRelease\n"},
		"cut by the runner, no marker":  {Output: strings.Repeat("y", 2*PlanQuietOutputBytes), Truncated: true},
		"a single line without newline": {Output: strings.Repeat("z", 10<<20)},
	}
	for name, res := range cases {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig()
			r.runner.res = res
			rec, _ := r.worker.Run(context.Background(), checkRequest())
			if len(r.store.finished) != 1 {
				t.Fatalf("[AC-038] %s: no finished record was written", name)
			}
			fin := r.store.finished[0]
			if err := fin.Validate(); err != nil {
				t.Fatalf("[AC-038] %s: the record does not validate: %v", name, err)
			}
			if len(fin.Output) > PlanQuietOutputBytes {
				t.Errorf("[AC-038] %s: output %d bytes, limit %d", name, len(fin.Output), PlanQuietOutputBytes)
			}
			if data, err := json.Marshal(fin); err != nil || len(data) > fin.RecordLimit() {
				t.Errorf("[AC-038] %s: the record cannot be written: %d bytes, limit %d, %v", name, len(data), fin.RecordLimit(), err)
			}
			if rec.Result == PlanResultRefreshed && (res.Truncated || strings.Contains(res.Output, "Err:1")) {
				t.Errorf("[AC-040] %s: an output with a failure marker or cut by the runner must not read as refreshed", name)
			}
		})
	}
}

// Covers AC-040: a failure at the end of a long output is still named in the stored record (the
// summary and the "list age not reset" note come after the cut).
func TestPlanWorker_PD_AC040_TheListAgeNoteSurvivesTheCut(t *testing.T) {
	r := newPlanRig()
	r.runner.res = CommandResult{Output: strings.Repeat("Hit:1 http://x/\n", 20_000) + "Err:2 http://y/ stable InRelease\n  no route\n", ExitCode: 0}
	rec, err := r.worker.Run(context.Background(), checkRequest())
	if err == nil || rec.Result != PlanResultFailed {
		t.Fatalf("[AC-040] want failed, got %+v, %v", rec, err)
	}
	if !strings.Contains(rec.Output, "list age not reset") {
		t.Errorf("[AC-040] the note that the list age was kept is cut away:\n%.300s", rec.Output)
	}
}

// Covers AC-078, NFR-003: a fault at the start (the record cannot be begun, the directory cannot be
// read) starts no apt command and gives no record.
func TestPlanWorker_PD_AC078_NoCommandWhenTheRecordCannotBeBegun(t *testing.T) {
	r := newPlanRig()
	r.store.beginErr = errors.New("no space left on device")
	_, err := r.worker.Run(context.Background(), checkRequest())
	if err == nil {
		t.Fatal("[AC-078] a run that cannot write its record must fail")
	}
	if len(r.runner.calls) != 0 || r.touched != 0 || len(r.restored) != 0 {
		t.Errorf("[AC-078] nothing may run or be stamped: calls %v touched %d restored %d", r.runner.calls, r.touched, len(r.restored))
	}
}

// Covers AC-039, S1-03: a clock that jumped. A start 9:59 ahead still counts, one 10:00 ahead does not.
func TestPlanWorker_PD_AC039_ClockStepsAroundTheWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset time.Duration
		refuse bool
	}{
		{"started 9:59 ahead of the clock", 10*time.Minute - time.Second, true},
		{"started 10:00 ahead of the clock", 10 * time.Minute, false},
		{"started 9:59 ago", -(10*time.Minute - time.Second), true},
		{"started 10:00 ago", -10 * time.Minute, false},
		{"started 3 hours ago (clock went forward)", -3 * time.Hour, false},
		{"started 3 hours ahead (clock went back)", 3 * time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPlanRig()
			r.store.starts = []time.Time{planClock.Add(tc.offset)}
			rec, _ := r.worker.Run(context.Background(), checkRequest())
			if got := rec.Result == PlanResultRefused; got != tc.refuse {
				t.Errorf("[AC-039] refused = %v, want %v (%+v)", got, tc.refuse, rec)
			}
			if tc.refuse && len(r.runner.calls) != 0 {
				t.Errorf("[AC-039] a refusal must run no command: %v", r.runner.calls)
			}
			if tc.refuse && rec.Validate() != nil {
				t.Errorf("[AC-039] the refusal record must validate: %v", rec.Validate())
			}
		})
	}
}

// Covers AC-038: the worker refuses a command other than the strict refresh even if a caller asks;
// the runner contract is the allow function.
func TestCheckCommandAllowed_PD_AC038_NoInstallVerbIsEverAllowed(t *testing.T) {
	for _, verb := range []string{"install", "upgrade", "dist-upgrade", "full-upgrade", "remove", "purge", "autoremove", "clean", "-f", "--fix-broken", "dpkg", "download"} {
		args := append(append([]string{}, checkRefreshArgs()...), verb)
		if CheckCommandAllowed(aptGetBinary, args) {
			t.Errorf("[AC-038] %q appended to the refresh must not be allowed", verb)
		}
		if CheckCommandAllowed(aptGetBinary, append([]string{verb}, checkRefreshArgs()...)) {
			t.Errorf("[AC-038] %q before the refresh must not be allowed", verb)
		}
	}
}

type deadlineRunner struct {
	fakePlanRunner
	deadline time.Time
	has      bool
}

func (d *deadlineRunner) RunQuiet(ctx context.Context, path string, args []string) (CommandResult, error) {
	d.deadline, d.has = ctx.Deadline()
	return d.fakePlanRunner.RunQuiet(ctx, path, args)
}

// Covers AC-070, NFR-005: the refresh runs under a deadline of the 5 minutes of CheckRefreshLimit,
// inside the budget of 6 minutes, so a stalled refresh cannot hold the unit for ever.
func TestPlanWorker_PD_AC070_TheRefreshRunsUnderItsDeadline(t *testing.T) {
	r := newPlanRig()
	dr := &deadlineRunner{}
	r.worker.Runner = dr
	before := time.Now()
	if _, err := r.worker.Run(context.Background(), checkRequest()); err != nil {
		t.Fatal(err)
	}
	if !dr.has {
		t.Fatal("[AC-070] the refresh runs without a deadline")
	}
	left := dr.deadline.Sub(before)
	if left > CheckRefreshLimit+time.Second || left < CheckRefreshLimit-10*time.Second {
		t.Errorf("[AC-070] the refresh deadline is %v away, want about %v", left, CheckRefreshLimit)
	}
	// An outer deadline that is shorter wins.
	r2 := newPlanRig()
	dr2 := &deadlineRunner{}
	r2.worker.Runner = dr2
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, _ = r2.worker.Run(ctx, checkRequest())
	if !dr2.has || dr2.deadline.Sub(before) > time.Minute+time.Second {
		t.Errorf("[AC-070] the caller's shorter deadline must still bound the refresh: %v", dr2.deadline.Sub(before))
	}
}

// Covers AC-038: the record is saved with phase "refresh" before the command runs, so an agent that
// looks while the refresh runs sees the phase; the first Save is the refresh phase.
func TestPlanWorker_PD_AC038_ThePhaseIsSavedBeforeTheCommand(t *testing.T) {
	r := newPlanRig()
	var phaseAtRun string
	r.runner.res = CommandResult{}
	r.worker.Runner = runnerFunc(func(ctx context.Context, path string, args []string) (CommandResult, error) {
		if n := len(r.store.saved); n > 0 {
			phaseAtRun = r.store.saved[n-1].Phase
		}
		return CommandResult{}, nil
	})
	if _, err := r.worker.Run(context.Background(), checkRequest()); err != nil {
		t.Fatal(err)
	}
	if phaseAtRun != "refresh" {
		t.Errorf("[AC-038] the phase when the command started was %q, want refresh", phaseAtRun)
	}
}

type runnerFunc func(context.Context, string, []string) (CommandResult, error)

func (f runnerFunc) RunQuiet(ctx context.Context, p string, a []string) (CommandResult, error) {
	return f(ctx, p, a)
}

type finishFailsStore struct{ fakePlanStore }

func (f *finishFailsStore) Finish(PlanRecord) error { return errors.New("no space left on device") }

// Covers AC-038, NFR-003: when the result cannot be archived the run reports the fault (the unit
// ends with a failure) even though the refresh itself worked.
func TestPlanWorker_PD_AC038_AnArchiveFaultIsReported(t *testing.T) {
	r := newPlanRig()
	st := &finishFailsStore{}
	r.worker.Store = st
	if _, err := r.worker.Run(context.Background(), checkRequest()); err == nil || !strings.Contains(err.Error(), "persist check result") {
		t.Errorf("[AC-038] a result that cannot be stored must be an error, got %v", err)
	}
}

// Covers NFR-003: a worker without its store or runner refuses instead of panicking.
func TestPlanWorker_PD_AC038_UnconfiguredWorkerRefuses(t *testing.T) {
	w := &PlanWorker{Now: func() time.Time { return planClock }}
	if _, err := w.Run(context.Background(), checkRequest()); err == nil {
		t.Error("[NFR-003] an unconfigured worker must return an error")
	}
}

// Covers AC-065 (R18 wording): "Try again in N minutes" is the moment at which fewer than L runs are
// recent. With more recent runs than the limit, and with starts in any order, it is the
// (n-L+1)th oldest that counts, not the oldest and not the first listed.
func TestRunLimitWait_PD_AC065_MoreRecentRunsThanTheLimitAndAnyOrder(t *testing.T) {
	now := planClock
	var starts []time.Time
	for i := 0; i < 14; i++ { // 50, 49, ... 37 minutes ago
		starts = append(starts, now.Add(-time.Duration(50-i)*time.Minute))
	}
	if got := RunLimitWait(starts, now, 12); got != 12*time.Minute {
		t.Errorf("[AC-065] 14 recent runs, limit 12: the 3rd oldest (48 minutes ago) counts, wait %v, want 12m", got)
	}
	shuffled := []time.Time{starts[7], starts[0], starts[13], starts[3], starts[1], starts[12], starts[5], starts[2], starts[9], starts[4], starts[11], starts[6], starts[10], starts[8]}
	if got := RunLimitWait(shuffled, now, 12); got != 12*time.Minute {
		t.Errorf("[AC-065] the order of the starts must not matter, wait %v, want 12m", got)
	}
	if got := RunLimitWait(starts, now, 14); got != 10*time.Minute {
		t.Errorf("[AC-065] limit 14: the oldest counts, wait %v, want 10m", got)
	}
	if got := RunLimitWait(starts, now, 15); got != 0 {
		t.Errorf("[AC-065] fewer than the limit are recent: wait %v, want 0", got)
	}
	if got := RunLimitWait(append([]time.Time{now.Add(-3 * time.Hour)}, starts[:11]...), now, 12); got != 0 {
		t.Errorf("[AC-065] a run older than 60 minutes does not count: wait %v, want 0", got)
	}
}

// Covers AC-039 (R7 wording): with several recent Check starts the wait is for the newest one.
func TestCheckWait_PD_AC039_TheNewestStartDecides(t *testing.T) {
	now := planClock
	for _, order := range [][]time.Time{
		{now.Add(-9 * time.Minute), now.Add(-2 * time.Minute)},
		{now.Add(-2 * time.Minute), now.Add(-9 * time.Minute)},
		{now.Add(-2 * time.Minute), now.Add(-9 * time.Minute), now.Add(-30 * time.Minute)},
	} {
		if got := checkWait(order, now); got != 8*time.Minute {
			t.Errorf("[AC-039] the newest start (2 minutes ago) leaves the window in 8 minutes, got %v for %v", got, order)
		}
	}
	if got := checkWait([]time.Time{now.Add(-10 * time.Minute)}, now); got != 0 {
		t.Errorf("[AC-039] a start exactly 10:00 ago does not count, got %v", got)
	}
}
