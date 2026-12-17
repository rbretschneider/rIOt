package maintenance

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

type fakePlanStore struct {
	starts    []time.Time
	startsErr error
	beginErr  error
	begun     []PlanRecord
	saved     []PlanRecord
	finished  []PlanRecord
}

func (f *fakePlanStore) CheckStarts() ([]time.Time, error) { return f.starts, f.startsErr }
func (f *fakePlanStore) Begin(r PlanRecord) error {
	if f.beginErr != nil {
		return f.beginErr
	}
	f.begun = append(f.begun, r)
	return nil
}
func (f *fakePlanStore) Save(r PlanRecord) error   { f.saved = append(f.saved, r); return nil }
func (f *fakePlanStore) Finish(r PlanRecord) error { f.finished = append(f.finished, r); return nil }

type fakePlanRunner struct {
	calls [][]string
	res   CommandResult
	err   error
}

func (f *fakePlanRunner) RunQuiet(_ context.Context, path string, args []string) (CommandResult, error) {
	f.calls = append(f.calls, append([]string{path}, args...))
	return f.res, f.err
}

var planClock = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

type planRig struct {
	store    *fakePlanStore
	runner   *fakePlanRunner
	worker   *PlanWorker
	touched  int
	restored []ListAge
	before   ListAge
}

func newPlanRig() *planRig {
	r := &planRig{store: &fakePlanStore{}, runner: &fakePlanRunner{}, before: ListAge{Dir: planClock.Add(-48 * time.Hour), Stamp: planClock.Add(-47 * time.Hour), StampExists: true}}
	r.worker = &PlanWorker{Store: r.store, Runner: r.runner, Now: func() time.Time { return planClock },
		TouchLists:       func() error { r.touched++; return nil },
		ListTimes:        func() (ListAge, error) { return r.before, nil },
		RestoreListTimes: func(a ListAge) error { r.restored = append(r.restored, a); return nil }}
	return r
}

func checkRequest() PlanRequest {
	return PlanRequest{Version: PlanVersionCheck, CommandID: uuid.NewString(), Mode: PlanModeCheck}
}

func TestPlanWorker_PD_AC038_ExactlyOneCommandRuns(t *testing.T) {
	r := newPlanRig()
	rec, err := r.worker.Run(context.Background(), checkRequest())
	if err != nil {
		t.Fatalf("[AC-038] a clean refresh must succeed: %v", err)
	}
	want := [][]string{{"/usr/bin/apt-get", "-o", "Acquire::Retries=0", "-o", "APT::Update::Error-Mode=any", "update"}}
	if !reflect.DeepEqual(r.runner.calls, want) {
		t.Errorf("[AC-038] commands run = %v, want exactly the strict refresh %v", r.runner.calls, want)
	}
	if rec.Result != PlanResultRefreshed || rec.Outcome != "success" || rec.Summary != "Lists refreshed, nothing installed." {
		t.Errorf("[AC-038] record = %+v, want refreshed success with the FRD text", rec)
	}
	if r.touched != 1 || len(r.restored) != 0 {
		t.Errorf("[AC-038] a complete refresh stamps the lists once (touched %d) and restores nothing (%d)", r.touched, len(r.restored))
	}
	if len(r.store.finished) != 1 || r.store.finished[0].Validate() != nil {
		t.Errorf("[AC-038] the finished record must validate: %+v", r.store.finished)
	}
}

func TestCheckCommandAllowed_PD_AC038_OnlyTheStrictRefresh(t *testing.T) {
	if !CheckCommandAllowed("/usr/bin/apt-get", checkRefreshArgs()) {
		t.Fatal("[AC-038] the strict refresh must be allowed")
	}
	for _, args := range [][]string{
		{"-o", "Acquire::Retries=0", "update"}, // the refresh of v1 and v2
		{"update"}, {"upgrade"}, {"dist-upgrade"}, {"-y", "install", "x"},
		append(checkRefreshArgs(), "extra"), nil,
	} {
		if CheckCommandAllowed("/usr/bin/apt-get", args) {
			t.Errorf("[AC-038] %v must not be allowed", args)
		}
	}
	if CheckCommandAllowed("/usr/bin/dpkg", checkRefreshArgs()) || CheckCommandAllowed("apt-get", checkRefreshArgs()) {
		t.Error("[AC-038] only the absolute apt-get path is allowed")
	}
}

func TestPlanWorker_PD_AC040_EachFailureShapeFailsAndPutsTheAgeBack(t *testing.T) {
	cases := map[string]struct {
		res CommandResult
		err error
	}{
		"exit 100":            {CommandResult{ExitCode: 100}, errors.New("exit status 100")},
		"Err line, exit 0":    {CommandResult{Output: "Err:1 http://x/ stable InRelease\n  could not resolve\n"}, nil},
		"E: line, exit 0":     {CommandResult{Output: "E: Some index files failed to download.\n"}, nil},
		"apt 3 Error: line":   {CommandResult{Output: "Error: failed\n"}, nil},
		"W: Failed to fetch":  {CommandResult{Output: "W: Failed to fetch http://x/\n"}, nil},
		"Warning: Failed":     {CommandResult{Output: "Warning: Failed to fetch http://x/\n"}, nil},
		"cut output":          {CommandResult{Output: "ok\n", Truncated: true}, nil},
		"interrupted by time": {CommandResult{Interrupted: true, ExitCode: 1}, context.DeadlineExceeded},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig()
			r.runner.res, r.runner.err = tc.res, tc.err
			rec, err := r.worker.Run(context.Background(), checkRequest())
			if err == nil || rec.Result != PlanResultFailed || rec.Outcome != "error" {
				t.Fatalf("[AC-040] %s: want a failed record and an error, got %+v, %v", name, rec, err)
			}
			if r.touched != 0 {
				t.Errorf("[AC-040] %s: the lists must not be stamped", name)
			}
			if len(r.restored) != 1 || r.restored[0] != r.before {
				t.Errorf("[AC-040] %s: both list times must be put back to what was read, got %v", name, r.restored)
			}
			if !strings.Contains(rec.Output, "list age not reset") {
				t.Errorf("[AC-040] %s: the output must say the list age was not reset: %q", name, rec.Output)
			}
			if rec.Summary != "Failed: the package lists could not be refreshed. Nothing was installed." {
				t.Errorf("[AC-040] %s: summary %q", name, rec.Summary)
			}
			if rec.ExitCode == 0 {
				t.Errorf("[AC-040] %s: a failed run needs a non-zero exit code", name)
			}
		})
	}
}

func TestPlanWorker_PD_AC040_ServiceStopIsInterruptedNotFailed(t *testing.T) {
	r := newPlanRig()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.runner.res, r.runner.err = CommandResult{Interrupted: true, ExitCode: 1}, context.Canceled
	rec, err := r.worker.Run(ctx, checkRequest())
	if err == nil || rec.Outcome != "interrupted" || rec.Result != "" {
		t.Fatalf("[AC-040] a stopped service gives an interrupted record without a result, got %+v, %v", rec, err)
	}
	if len(r.restored) != 1 {
		t.Error("[AC-040] the list times are put back after an interrupted refresh too")
	}
	if rec.Validate() != nil {
		t.Errorf("[AC-040] the interrupted record must validate: %v", rec.Validate())
	}
}

func TestPlanWorker_PD_AC039_TheTenMinuteRuleOnBothSidesOfTheClock(t *testing.T) {
	cases := []struct {
		name    string
		start   time.Duration // relative to the clock
		refused bool
		minutes int
	}{
		{"9:59 ago is refused", -(10*time.Minute - time.Second), true, 1},
		{"10:00 ago is accepted", -10 * time.Minute, false, 0},
		{"now is refused", 0, true, 10},
		{"9:59 ahead is refused (clock went back)", 10*time.Minute - time.Second, true, 20},
		{"10:00 ahead is accepted", 10 * time.Minute, false, 0},
		{"two hours ago is accepted", -2 * time.Hour, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newPlanRig()
			r.store.starts = []time.Time{planClock.Add(tc.start)}
			rec, err := r.worker.Run(context.Background(), checkRequest())
			if tc.refused {
				if err != nil || rec.Result != PlanResultRefused || rec.Refusal != models.RefusedCheckTooSoon || rec.Outcome != "error" {
					t.Fatalf("[AC-039] want a quiet refused record, got %+v, %v", rec, err)
				}
				if len(r.runner.calls) != 0 {
					t.Errorf("[AC-039] a refused check must not refresh anything: %v", r.runner.calls)
				}
				if want := models.RefusalMessage(models.RefusedCheckTooSoon, tc.minutes, nil); rec.Summary != want {
					t.Errorf("[AC-039] summary %q, want %q", rec.Summary, want)
				}
				if rec.Validate() != nil {
					t.Errorf("[AC-039] refused record must validate: %v", rec.Validate())
				}
				return
			}
			if err != nil || rec.Result != PlanResultRefreshed || len(r.runner.calls) != 1 {
				t.Fatalf("[AC-039] want an accepted check, got %+v, %v, %d commands", rec, err, len(r.runner.calls))
			}
		})
	}
}

func TestPlanWorker_PD_AC039_ARefusedCheckDoesNotCountForTheNextOne(t *testing.T) {
	// CheckStarts leaves refused records out; the worker itself writes a refused
	// record for the second request, which the store then does not list.
	r := newPlanRig()
	r.store.starts = nil
	if _, err := r.worker.Run(context.Background(), checkRequest()); err != nil {
		t.Fatal(err)
	}
	if got := r.store.begun[0].Mode; got != PlanModeCheck {
		t.Errorf("[AC-039] begun record mode %q", got)
	}
}

func TestPlanWorker_PD_AC078_AFaultReadingTheDirectoryRefusesWithoutARecord(t *testing.T) {
	for name, store := range map[string]*fakePlanStore{
		"history unreadable": {startsErr: errors.New("damaged record")},
		"begin refused":      {beginErr: errors.New("already recorded")},
	} {
		r := newPlanRig()
		r.worker.Store = store
		if _, err := r.worker.Run(context.Background(), checkRequest()); err == nil {
			t.Errorf("[AC-078] %s: the new action must refuse", name)
		}
		if len(r.runner.calls) != 0 {
			t.Errorf("[AC-078] %s: nothing may run", name)
		}
	}
}

func TestPlanWorker_PD_AC079_ClockBehindTheStartStillGivesAValidRecord(t *testing.T) {
	r := newPlanRig()
	calls := 0
	r.worker.Now = func() time.Time {
		calls++
		if calls == 1 {
			return planClock
		}
		return planClock.Add(-2 * time.Hour)
	}
	rec, err := r.worker.Run(context.Background(), checkRequest())
	if err != nil {
		t.Fatalf("[AC-079] %v", err)
	}
	if !rec.UpdatedAt.Equal(rec.StartedAt) || !rec.FinishedAt.Equal(rec.StartedAt) {
		t.Errorf("[AC-079] updated_at %v and finished_at %v must equal started_at %v", rec.UpdatedAt, rec.FinishedAt, rec.StartedAt)
	}
	if err := rec.Validate(); err != nil {
		t.Errorf("[AC-079] %v", err)
	}
}

func TestPlanWorker_PD_AC038_OnlyACheckRequestIsAccepted(t *testing.T) {
	r := newPlanRig()
	for _, req := range []PlanRequest{
		{Version: 4, CommandID: uuid.NewString(), Mode: "security_only"},
		{Version: 3, CommandID: uuid.NewString(), Mode: "full"},
		{Version: 3, CommandID: "x", Mode: PlanModeCheck},
	} {
		if _, err := r.worker.Run(context.Background(), req); err == nil {
			t.Errorf("[AC-038] %+v must be refused", req)
		}
	}
	if len(r.runner.calls) != 0 || len(r.store.begun) != 0 {
		t.Error("[AC-038] a refused request runs nothing and writes nothing")
	}
}

func TestPlanBudget_PD_AC070_CheckLimitsFitTheirOuterLimits(t *testing.T) {
	if got, want := CheckRunTime(), 5*time.Minute+40*time.Second; got != want {
		t.Errorf("[AC-070] Check now takes %v at most, the design says %v", got, want)
	}
	if CheckRunTime() > CheckBudget || CheckBudget > CheckAgentLimit || CheckAgentLimit > models.ExecDeadline(models.ActionOSCheckUpdates, 0)-models.DeadlineSlack || CheckAgentLimit >= PlanUnitLimit {
		t.Errorf("[AC-070] the limits must nest: run %v <= budget %v <= agent %v < server deadline - slack, and < unit %v", CheckRunTime(), CheckBudget, CheckAgentLimit, PlanUnitLimit)
	}
	if models.AgentHardMax(models.ActionOSCheckUpdates, 0) != CheckAgentLimit {
		t.Error("[AC-070] the agent's limit for Check now is the default class's 9 minutes")
	}
	if CheckInterval != 10*time.Minute || PlanQuietGrace != 10*time.Second || CheckStopAllowance != 15*time.Second {
		t.Error("[AC-070] 10 minute rule, 10 s grace and 15 s stop allowance")
	}
}

func TestInCheckWindow_PD_AC039_SameKindOfRuleAsRecent(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want bool
	}{
		{-10 * time.Minute, false}, {-10*time.Minute + time.Second, true}, {0, true}, {10*time.Minute - time.Second, true}, {10 * time.Minute, false},
	} {
		if got := InCheckWindow(planClock.Add(tc.d), planClock); got != tc.want {
			t.Errorf("[AC-039] %v: got %v, want %v", tc.d, got, tc.want)
		}
	}
}

func TestRunLimitWait_PD_AC065_CountsToWhenFewerThanLimitAreRecent(t *testing.T) {
	var starts []time.Time
	for i := 0; i < 12; i++ {
		starts = append(starts, planClock.Add(-time.Duration(50-i)*time.Minute))
	}
	if got := RunLimitWait(starts, planClock, 12); got != 10*time.Minute {
		t.Errorf("[AC-065] 12 runs, the oldest 50 minutes ago: wait %v, want 10m", got)
	}
	if got := RunLimitWait(starts[:11], planClock, 12); got != 0 {
		t.Errorf("[AC-065] 11 runs are below the limit: wait %v", got)
	}
	// The clock went back: the oldest starts are ahead of it. N exceeds 60.
	var ahead []time.Time
	for i := 0; i < 12; i++ {
		ahead = append(ahead, planClock.Add(50*time.Minute))
	}
	if got := RunLimitWait(ahead, planClock, 12); got != 110*time.Minute {
		t.Errorf("[AC-065] after a clock that went back: wait %v, want 110m", got)
	}
}

// Covers AC-039 (ADD S6-04): the server counts from the END of the last check and root from its
// START, which is earlier, so the moment the server offers Check now again root accepts it too.
func TestCheckWait_PD_AC039_RootAcceptsWhenTheServerOffersTheButtonAgain(t *testing.T) {
	start := planClock
	for _, runFor := range []time.Duration{0, 20 * time.Second, 5 * time.Minute, 5*time.Minute + 40*time.Second} {
		end := start.Add(runFor)
		serverOffers := end.Add(10 * time.Minute)
		if wait := checkWait([]time.Time{start}, serverOffers); wait > 0 {
			t.Errorf("[AC-039] a check that ran %v: the server offers at %v, root still waits %v", runFor, serverOffers, wait)
		}
	}
}
