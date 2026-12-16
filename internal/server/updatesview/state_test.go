package updatesview

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// fixedNow is the injected clock of every test in this package.
var fixedNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func ptrTime(t time.Time) *time.Time { return &t }

// freshReport is a report of an apt host that is in every way recent.
func freshReport() *models.UpdateInfo {
	return &models.UpdateInfo{
		PackageManager: "apt",
		ListsFreshness: models.ListsFresh,
		LastCheckTime:  ptrTime(fixedNow.Add(-time.Hour)),
	}
}

func reasons(s State) []Reason { return s.Reasons }

func TestComputeState_PD_AC003_FailedCheckIsCantTellNotZero(t *testing.T) {
	report := freshReport()
	report.CheckFailed = true
	state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow.Add(-time.Minute)}, fixedNow)
	assert.Equal(t, StateCantTell, state.Package, "[AC-003] a failed package check must never read as zero updates")
	assert.Equal(t, []Reason{ReasonCheckFailed}, reasons(state), "[AC-003] the reason must be the failed check")
}

func TestComputeState_PD_AC004_FreshListsOfSixtyDaysAreCantTell(t *testing.T) {
	report := freshReport()
	report.LastCheckTime = ptrTime(fixedNow.Add(-60 * 24 * time.Hour))
	state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow.Add(-time.Minute)}, fixedNow)
	assert.Equal(t, StateCantTell, state.Package, "[AC-004] lists reported fresh but refreshed 60 days ago are not proof of zero")
	assert.Equal(t, []Reason{ReasonListAgeOld}, reasons(state), "[AC-004] the reason must be the list age")
}

func TestComputeState_PD_AC005_ReportAgeBoundary(t *testing.T) {
	cases := []struct {
		name string
		age  time.Duration
		want PackageState
	}{
		{"exactly 24 hours is recent", 24 * time.Hour, StateKnown},
		{"24 hours and 1 minute is old", 24*time.Hour + time.Minute, StateCantTell},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := ComputeState(StateInput{OSFamily: "linux", Report: freshReport(), ReportAt: fixedNow.Add(-tc.age)}, fixedNow)
			assert.Equal(t, tc.want, state.Package, "[AC-005] report age %s", tc.age)
			if tc.want == StateCantTell {
				assert.Equal(t, []Reason{ReasonReportOld}, reasons(state), "[AC-005] only the report age applies")
			}
		})
	}
}

func TestComputeState_PD_AC005_ListAgeBoundary(t *testing.T) {
	cases := []struct {
		name string
		age  time.Duration
		want PackageState
	}{
		{"exactly 7 days is recent", 7 * 24 * time.Hour, StateKnown},
		{"7 days and 1 minute is old", 7*24*time.Hour + time.Minute, StateCantTell},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := freshReport()
			report.LastCheckTime = ptrTime(fixedNow.Add(-tc.age))
			state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow.Add(-time.Minute)}, fixedNow)
			assert.Equal(t, tc.want, state.Package, "[AC-005] list age %s", tc.age)
		})
	}
}

func TestComputeState_PD_AC006_ListTimeInTheFuture(t *testing.T) {
	cases := []struct {
		name  string
		ahead time.Duration
		want  PackageState
	}{
		{"1 hour ahead", time.Hour, StateCantTell},
		{"exactly 5 minutes ahead is clock skew", 5 * time.Minute, StateKnown},
		{"5 minutes and 1 second ahead", 5*time.Minute + time.Second, StateCantTell},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := freshReport()
			report.LastCheckTime = ptrTime(fixedNow.Add(tc.ahead))
			state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow.Add(-time.Minute)}, fixedNow)
			assert.Equal(t, tc.want, state.Package, "[AC-006] list time %s ahead", tc.ahead)
			if tc.want == StateCantTell {
				assert.Equal(t, []Reason{ReasonListAgeFuture}, reasons(state), "[AC-006] the reason must be the future list time")
			}
		})
	}
}

func TestComputeState_PD_AC007_NoReportIsNoData(t *testing.T) {
	state := ComputeState(StateInput{OSFamily: "linux"}, fixedNow)
	assert.Equal(t, StateCantTell, state.Package, "[AC-007] a host without a stored report is Can't tell")
	assert.Equal(t, []Reason{ReasonNoData}, reasons(state), "[AC-007] the reason must be no data")
}

func TestComputeState_PD_AC008_UnsupportedSystems(t *testing.T) {
	for _, family := range []string{models.OSFamilyWindows, models.OSFamilyMacOS} {
		for _, withReport := range []bool{false, true} {
			in := StateInput{OSFamily: family}
			if withReport {
				in.Report, in.ReportAt = &models.UpdateInfo{}, fixedNow.Add(-90*24*time.Hour)
			}
			state := ComputeState(in, fixedNow)
			assert.Equal(t, StateNotSupported, state.Package, "[AC-008][AC-072] %s with report=%v must be Not supported, even with every report expired", family, withReport)
			assert.Empty(t, state.Reasons, "[AC-008] Not supported has no Can't tell reasons")
		}
	}
}

func TestComputeState_PD_AC072_EmptyFamilyDecidedByThePackageManager(t *testing.T) {
	noManager := ComputeState(StateInput{Report: &models.UpdateInfo{}, ReportAt: fixedNow}, fixedNow)
	assert.Equal(t, StateNotSupported, noManager.Package, "[AC-072] an empty os_family with a report that has no package manager is Not supported")

	other := ComputeState(StateInput{Report: &models.UpdateInfo{PackageManager: "pacman"}, ReportAt: fixedNow}, fixedNow)
	assert.Equal(t, StateNotSupported, other.Package, "[AC-072] a package manager other than apt or dnf is Not supported")

	none := ComputeState(StateInput{}, fixedNow)
	assert.Equal(t, StateCantTell, none.Package, "[AC-072] an empty os_family without any report is Can't tell, not Not supported")
	assert.Equal(t, []Reason{ReasonNoData}, none.Reasons)
}

func TestComputeState_PD_AC004_ListFreshnessOfApt(t *testing.T) {
	cases := []struct {
		name      string
		freshness models.ListsFreshness
		want      []Reason
	}{
		{"fresh", models.ListsFresh, []Reason{}},
		{"stale", models.ListsStale, []Reason{ReasonListsStale}},
		{"unknown", models.ListsUnknown, []Reason{ReasonListsUnknown}},
		{"absent", "", []Reason{ReasonListsUnknown}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := freshReport()
			report.ListsFreshness = tc.freshness
			state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow}, fixedNow)
			assert.Equal(t, tc.want, state.Reasons, "[AC-004] freshness %q on apt", tc.freshness)
		})
	}
}

func TestComputeState_PD_AC004_DnfHasNoListFreshness(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "dnf", LastCheckTime: ptrTime(fixedNow.Add(-time.Hour))}
	state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow}, fixedNow)
	assert.Equal(t, StateKnown, state.Package, "[AC-004] list freshness is an apt rule only; dnf has the check time")
}

func TestComputeState_PD_AC010_OldAgentWithoutListTimeIsCantTell(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", ListsFreshness: models.ListsFresh, PendingUpdates: 30}
	state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow}, fixedNow)
	assert.Equal(t, []Reason{ReasonListAgeUnknown}, state.Reasons, "[AC-010] an agent that reports no list time leaves the list age unknown (U4)")
}

func TestComputeState_PD_AC008_AllReasonsAreCollected(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", ListsFreshness: models.ListsStale, CheckFailed: true,
		LastCheckTime: ptrTime(fixedNow.Add(-30 * 24 * time.Hour))}
	state := ComputeState(StateInput{OSFamily: "linux", Report: report, ReportAt: fixedNow.Add(-48 * time.Hour)}, fixedNow)
	assert.Equal(t, []Reason{ReasonReportOld, ReasonListsStale, ReasonListAgeOld, ReasonCheckFailed}, state.Reasons,
		"[AC-008] when several reasons apply, all must be given, in the order of the FRD")
}
