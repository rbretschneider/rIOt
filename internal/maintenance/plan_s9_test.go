package maintenance

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Tests of the protocol, budget and text pieces that slice 9 adds to the helper
// (PATCH-DASH-001 ADD 5.3, 6.5, AD-004, AD-006).

func s9Record(mode, result string) PlanRecord {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	rec := PlanRecord{Version: 4, CommandID: uuid.NewString(), Mode: mode, StartedAt: start, UpdatedAt: end, FinishedAt: &end,
		Phase: "finished", Outcome: "success", Result: result, Summary: "s"}
	return rec
}

func installedRecord() PlanRecord {
	rec := s9Record(PlanModeSecurityOnly, PlanResultInstalled)
	rec.Plan = []PlanItem{{Token: "sec-a", Arch: "all", Before: "1", After: "2"}}
	return rec
}

func TestPlanRecord_PD_AC043_SecurityOnlyRecordsValidateClosed(t *testing.T) {
	if err := installedRecord().Validate(); err != nil {
		t.Fatalf("[AC-043] a good installed record is refused: %v", err)
	}
	nothing := s9Record(PlanModeSecurityOnly, PlanResultNothing)
	nothing.LeftOutCount, nothing.LeftOutNames, nothing.ListsDropped, nothing.NotCompared = 2, []string{"linux-image-6.1.0-1-amd64"}, 1, 3
	if err := nothing.Validate(); err != nil {
		t.Fatalf("[AC-043] a good nothing record is refused: %v", err)
	}
	failed := installedRecord()
	failed.Outcome, failed.Result, failed.Step, failed.ExitCode = "error", PlanResultFailed, "verify_failed", 1
	failed.Difference = []PlanItem{{Token: "sec-a"}}
	if err := failed.Validate(); err != nil {
		t.Fatalf("[AC-043] a good failed record is refused: %v", err)
	}
	refused := s9Record(PlanModeSecurityOnly, PlanResultRefused)
	refused.Outcome, refused.Refusal, refused.ExitCode = "error", "refused_busy", 1
	if err := refused.Validate(); err != nil {
		t.Fatalf("[AC-043] a good refused record is refused: %v", err)
	}

	bad := map[string]func(*PlanRecord){
		"installed without a plan":          func(r *PlanRecord) { r.Plan = nil },
		"installed with a difference":       func(r *PlanRecord) { r.Difference = []PlanItem{{Token: "x1"}} },
		"installed with a step":             func(r *PlanRecord) { r.Step = "install_failed" },
		"plan item with a bad token":        func(r *PlanRecord) { r.Plan[0].Token = "Sec_A\n" },
		"plan item with a bad version":      func(r *PlanRecord) { r.Plan[0].After = "2 ; rm" },
		"plan item without an end version":  func(r *PlanRecord) { r.Plan[0].After = "" },
		"plan item with a bad arch":         func(r *PlanRecord) { r.Plan[0].Arch = "A/B" },
		"plan over the limit":               func(r *PlanRecord) { r.Plan = make([]PlanItem, MaxPlanItems+1) },
		"negative count":                    func(r *PlanRecord) { r.LeftOutCount = -1 },
		"huge count":                        func(r *PlanRecord) { r.NotCompared = maxPlanCount + 1 },
		"more names than counted":           func(r *PlanRecord) { r.LeftOutNames = []string{"abc"} },
		"a name that is not a package name": func(r *PlanRecord) { r.LeftOutCount, r.LeftOutNames = 1, []string{"ab‮c"} },
		"too many names":                    func(r *PlanRecord) { r.LeftOutCount, r.LeftOutNames = 1000, make([]string, MaxLeftOutNames+1) },
		"a success record with a refusal":   func(r *PlanRecord) { r.Refusal = "refused_busy" },
		"a plan on a check record":          func(r *PlanRecord) { r.Mode, r.Version, r.Result = PlanModeCheck, 3, PlanResultRefreshed },
		"installed on a version 3 record":   func(r *PlanRecord) { r.Version = 3 },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			r := installedRecord()
			mutate(&r)
			if err := r.Validate(); err == nil {
				t.Errorf("[AC-043] %s was accepted: %+v", name, r)
			}
		})
	}

	nothingPlan := s9Record(PlanModeSecurityOnly, PlanResultNothing)
	nothingPlan.Plan = []PlanItem{{Token: "sec-a", After: "2"}}
	if nothingPlan.Validate() == nil {
		t.Error("[AC-043] a nothing record must carry no plan")
	}
	failedNoStep := installedRecord()
	failedNoStep.Outcome, failedNoStep.Result, failedNoStep.ExitCode = "error", PlanResultFailed, 1
	if failedNoStep.Validate() == nil {
		t.Error("[AC-043] a failed Security only record needs a known failure step")
	}
	refusedWithPlan := refused
	refusedWithPlan.Plan = []PlanItem{{Token: "sec-a", After: "2"}}
	if refusedWithPlan.Validate() == nil {
		t.Error("[AC-043] a refused record carries no plan")
	}
}

var refused = func() PlanRecord {
	r := s9Record(PlanModeSecurityOnly, PlanResultRefused)
	r.Outcome, r.Refusal, r.ExitCode = "error", "refused_busy", 1
	return r
}()

func TestPlanRecord_PD_AC043_ACheckRecordIsByteForByteWhatItWas(t *testing.T) {
	rec := s9Record(PlanModeCheck, PlanResultRefreshed)
	rec.Version = 3
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"step", "plan", "difference", "left_out", "left_out_names", "lists_dropped", "not_compared"} {
		if strings.Contains(string(data), `"`+key+`"`) {
			t.Errorf("[AC-043] a version 3 record holds the new key %q: %s", key, data)
		}
	}
	withField := rec
	withField.LeftOutCount = 1
	if withField.Validate() == nil {
		t.Error("[AC-043] a version 3 record must not carry a field of the installing modes")
	}
}

func TestPlanRecord_PD_AC040_NothingIsQuietAndInstalledAndFailedAreNot(t *testing.T) {
	cases := map[string]struct {
		rec  PlanRecord
		want bool
	}{
		"check":     {s9Record(PlanModeCheck, PlanResultRefreshed), true},
		"refused":   {refused, true},
		"nothing":   {s9Record(PlanModeSecurityOnly, PlanResultNothing), true},
		"installed": {installedRecord(), false},
		"failed":    {func() PlanRecord { r := installedRecord(); r.Result = PlanResultFailed; return r }(), false},
		"running":   {func() PlanRecord { r := installedRecord(); r.Result = ""; r.Outcome = "running"; return r }(), false},
	}
	for name, c := range cases {
		if got := c.rec.Quiet(); got != c.want {
			t.Errorf("[AC-040] %s: Quiet %v, want %v", name, got, c.want)
		}
	}
	if q, p := s9Record(PlanModeSecurityOnly, PlanResultNothing), installedRecord(); q.RecordLimit() != MaxPlanQuietRecordBytes || p.RecordLimit() != MaxPlanRecordBytes ||
		q.OutputLimit() != PlanQuietOutputBytes || p.OutputLimit() != PlanOutputBytes {
		t.Error("[AC-040] quiet records get the small limits, the others the large ones")
	}
}

func TestPlanBudget_PD_AC070_TheSumsMatchTheDesign(t *testing.T) {
	if got := PlanLimitBeforeDownload(PlanKindSecurityOnly, true); got > 14*time.Minute+45*time.Second {
		t.Errorf("[AC-070] the steps before the download add up to %s, the design allows 14:45", got)
	}
	if got := PlanLimitBeforeDownload(PlanKindSecurityOnly, false); got != 13*time.Minute {
		t.Errorf("[AC-070] without pins the steps before the download add up to %s, want 13:00", got)
	}
	if got := PlanLimitBeforeDownload(PlanKindSecurityOnly, true); got != 14*time.Minute+30*time.Second {
		t.Errorf("[AC-070] with pins the steps before the download add up to %s, want 14:30", got)
	}
	if got := PlanLimitAfterInstall(); got != 3*time.Minute+15*time.Second {
		t.Errorf("[AC-070] the steps after the install add up to %s, want 3:15", got)
	}
	if got := PlanRunEndsByItself(); got != 33*time.Minute+55*time.Second || got >= PlanUnitLimit {
		t.Errorf("[AC-070] a run whose install ends by itself ends at %s, want 33:55 and under the unit's %s", got, PlanUnitLimit)
	}
	if got := PlanRunEndsStopped(); got != 33*time.Minute+45*time.Second || got >= PlanUnitLimit {
		t.Errorf("[AC-070] a run whose install is stopped ends at %s, want 33:45 and under the unit's %s", got, PlanUnitLimit)
	}
	if installReserve != 15*time.Minute || PlanPostRefreshMinimum != 7*time.Minute {
		t.Errorf("[AC-070] install reserve %s, post-refresh minimum %s; the design says 15 and 7 minutes", installReserve, PlanPostRefreshMinimum)
	}
}

func TestPlanBudget_PD_AC070_AptCommandCountsAndThePackageLimit(t *testing.T) {
	cases := []struct {
		pins, marks bool
		want        int
	}{{false, false, 7}, {true, false, 8}, {false, true, 8}, {true, true, 9}}
	for _, c := range cases {
		if got := PlanAptCommands(PlanKindSecurityOnly, c.pins, c.marks); got != c.want {
			t.Errorf("[AC-070] Security only with pins %v marks %v ran %d apt commands, the design says %d", c.pins, c.marks, got, c.want)
		}
	}
	if got := PlanAptCommands(PlanKindSelected, false, false); got != 6 {
		t.Errorf("[AC-070] Patch selected without pins or marks is %d commands, want 6", got)
	}
	if got := PackageLimitFormula(600, PlanMeasuredPackages, PlanMeasuredSeconds); got != PlanPackageLimit || PlanPackageLimit != 110 {
		t.Errorf("[AC-070] the formula gives %d, the limit is %d, the design says 110", got, PlanPackageLimit)
	}
	if PlanPackageLimit >= MaxPlanTokens {
		t.Errorf("[AC-070] the package limit %d must stay under the cap %d", PlanPackageLimit, MaxPlanTokens)
	}
	if maxPlanPackages != MaxPlanTokens {
		t.Errorf("[AC-070] the formula's cap %d differs from MaxPlanTokens %d", maxPlanPackages, MaxPlanTokens)
	}
	if PackageLimitFormula(0, 1, 1) != 0 || PackageLimitFormula(600, 0, 1) != 0 || PackageLimitFormula(600, 1, 0) != 0 {
		t.Error("[AC-070] a formula with a missing number must give 0, never a limit")
	}
	if got := PackageLimitFormula(1<<20, 1000, 1); got != MaxPlanTokens {
		t.Errorf("[AC-070] the formula is capped at %d, got %d", MaxPlanTokens, got)
	}
}

func TestPlanBudget_PD_AC070_LimitsAreTheTableOfTheDesign(t *testing.T) {
	want := map[string][2]time.Duration{
		"state": {limitState, 15 * time.Second}, "plan": {limitPlan, 2 * time.Minute}, "targets": {limitTargets, time.Minute},
		"list": {limitList, 30 * time.Second}, "nopins": {limitNoPins, 90 * time.Second}, "proof": {limitProof, 2 * time.Minute},
		"check": {limitCheck, 90 * time.Second}, "marks": {limitMarks, 75 * time.Second}, "refresh": {limitRefresh, 5 * time.Minute},
		"locks": {limitLocks, 2 * time.Minute}, "save": {limitSave, 15 * time.Second},
	}
	for name, p := range want {
		if p[0] != p[1] {
			t.Errorf("[AC-070] limit %s is %s, the table says %s", name, p[0], p[1])
		}
	}
}

func TestSanitizeRecordText_PD_AC057_RemovesWhatCanDeceiveAReader(t *testing.T) {
	in := "a\x1b[31mb‮c​d e f\x00g\rh\tk\nl\xffm"
	got := SanitizeRecordText(in)
	if got != "a[31mbcdefg\nh\tk\nl?m" {
		t.Errorf("[AC-057] sanitized to %q", got)
	}
	if !utf8.ValidString(got) {
		t.Error("[AC-057] the result must be valid UTF-8")
	}
	if got := BoundedRecordText(strings.Repeat("é", 100), 11); len(got) > 11 || !utf8.ValidString(got) {
		t.Errorf("[AC-057] a cut must keep a character boundary and the limit: %d bytes %q", len(got), got)
	}
	out := AppendRecordOutput("", strings.Repeat("x\n", 100000), 4096)
	if len(out) > 4096 {
		t.Errorf("[AC-057] appended output is %d bytes, over 4096", len(out))
	}
}

func TestSection_PD_AC079_ANilOrForeignProofConfirmsNothing(t *testing.T) {
	var s *Section
	if s.ConfirmsInstall(nil) || s.ConfirmsInstall(&VerifiedInstall{}) {
		t.Error("[AC-079] a nil section or an empty proof confirmed an install")
	}
	open := &Section{locks: nil}
	if open.ConfirmsInstall(&VerifiedInstall{sec: open}) {
		t.Error("[AC-079] a section without locks is closed and must confirm nothing")
	}
	other := &Section{}
	if open.ConfirmsInstall(&VerifiedInstall{sec: other}) {
		t.Error("[AC-079] a proof of another section must confirm nothing")
	}
}
