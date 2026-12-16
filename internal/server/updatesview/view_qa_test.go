package updatesview

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer: PATCH-DASH-001 slice 4. Gaps found by mutation checks
// and adversarial probing of the fleet updates builder.

// Covers AC-026 (order R3 before R1): a helper that is too old is reported before
// the switched-off patching, because it is the thing the operator can fix first.
func TestComputeActions_PD_AC026_QA_HelperTooOldComesBeforePatchingOff(t *testing.T) {
	in := readyInput()
	in.PatchActions = models.NewPatchActionList()
	in.AllowPatching = boolRef(false)
	got := ComputeActions(in, fixedNow)
	assert.Equal(t, CodeHelperTooOld, got.SecurityOnly.Code, "[AC-026] R3 is tested before R1")
	assert.Equal(t, CodeHelperTooOld, got.Check.Code, "[AC-026] R3 is tested before R1")
}

// Covers AC-026 (R1 reads only an explicit false): an agent that does not report
// allow_patching is not refused for it. Pins the documented choice.
func TestComputeActions_PD_AC026_QA_UnreportedAllowPatchingDoesNotRefuse(t *testing.T) {
	in := readyInput()
	in.AllowPatching = nil
	got := ComputeActions(in, fixedNow)
	assert.True(t, got.SecurityOnly.Available, "[AC-026] only an explicit allow_patching: false is R1")
	assert.True(t, got.Selected.Available)
	assert.True(t, got.Check.Available)
}

// Covers AC-039: retry_after_s is rounded up, so a client that waits that long
// is never refused again for the same limit.
func TestComputeActions_PD_AC039_QA_RetryAfterRoundsUp(t *testing.T) {
	in := readyInput()
	last := fixedNow.Add(-CheckInterval + 500*time.Millisecond)
	in.LastCheckAt = &last
	got := ComputeActions(in, fixedNow).Check
	assert.False(t, got.Available)
	assert.Equal(t, 1, got.RetryAfterS, "[AC-039] 0.5 s left is 1 s, never 0")
	assert.Equal(t, "Checked recently. Try again in 1 minute.", got.Message)
}

// Covers AC-026/AC-072: the report's own allow_patching and patch_actions reach
// the availability. Build used to be tested only with the helper's list as a
// constant, so a plumbing slip would have shown every action as refused or as
// available.
func TestBuild_PD_AC026_QA_ReportFlagsReachTheActions(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", AllowPatching: boolRef(false),
		PatchActions: models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly, models.PatchActionSelected)}
	host := buildOne(t, knownInput(report), Options{})
	assert.Equal(t, CodePatchingOff, host.Actions.Check.Code, "[AC-026] allow_patching false in the report is R1")

	report.AllowPatching = boolRef(true)
	host = buildOne(t, knownInput(report), Options{})
	assert.True(t, host.Actions.Check.Available, "[AC-026] patch_actions in the report make the actions available")
	assert.True(t, host.Actions.Selected.Available)
	assert.True(t, host.Actions.SecurityOnly.Available)

	report.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	host = buildOne(t, knownInput(report), Options{})
	assert.True(t, host.Actions.Check.Available)
	assert.Equal(t, CodeHelperTooOld, host.Actions.Selected.Code, "[AC-035] a helper that knows only Check now refuses the others with R3")
}

// Covers AC-007/AC-009: the JSON of a host never has null for the two lists the
// contract calls arrays, in every state.
func TestBuild_PD_AC009_QA_ReasonsAndItemsAreAlwaysArrays(t *testing.T) {
	known := buildOne(t, knownInput(&models.UpdateInfo{}), Options{})
	unsupported := buildOne(t, HostInput{DeviceID: "w", OSFamily: models.OSFamilyWindows}, Options{})
	nodata := buildOne(t, HostInput{DeviceID: "n", OSFamily: "linux"}, Options{})
	for name, h := range map[string]Host{"known": known, "not supported": unsupported, "no data": nodata} {
		raw, err := json.Marshal(h)
		require.NoError(t, err)
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(raw, &m))
		assert.NotEqual(t, "null", string(m["reasons"]), "[AC-009] %s: reasons is an array", name)
		assert.NotEqual(t, "null", string(m["items"]), "[AC-009] %s: items is an array", name)
	}
}

// Covers AC-019/AC-074: a GPU driver row is reported with its class and cannot be
// ticked. Only the kernel class was pinned before.
func TestBuild_PD_AC019_QA_GPUDriverRowIsRebootClassAndNotSelectable(t *testing.T) {
	r := row("nvidia-driver-550", "550.1", "550.2", models.SecurityNo)
	r.Class = "gpu_driver"
	host := buildOne(t, knownInput(&models.UpdateInfo{PendingUpdates: 1, Updates: []models.PendingUpdate{r}}), Options{})
	require.Len(t, host.Items, 1)
	assert.Equal(t, "gpu_driver", host.Items[0].Class)
	assert.False(t, host.Items[0].Selectable)
	assert.Equal(t, NotSelectableRebootClass, host.Items[0].NotSelectable)
}

// Covers AC-018: a release upgrade whose status is not "available" is no outdated
// item, so a host that is Known with "no release upgrade" can still be Up to date.
func TestBuild_PD_AC018_QA_ReleaseUpgradeThatIsNotAvailableIsNoItem(t *testing.T) {
	for _, status := range []string{models.FactStatusUnavailable, models.FactStatusNone, ""} {
		report := &models.UpdateInfo{ReleaseUpgrade: &models.ReleaseUpgrade{Status: status, Name: "Debian 14"}}
		host := buildOne(t, knownInput(report), Options{})
		assert.Empty(t, host.Items, "[AC-018] release status %q is no item", status)
		assert.True(t, host.UpToDate, "[AC-009] and the host is up to date")
	}
}

// Covers AC-008/AC-072: a host that is Not supported never lists packages, a
// reboot or a release upgrade, even when a report with such data is handed in
// (a Windows host that once ran a Linux agent, a stale row, a hostile report).
func TestBuild_PD_AC008_QA_UnsupportedHostListsNoPackageItemsFromAnyReport(t *testing.T) {
	for _, family := range []string{models.OSFamilyWindows, models.OSFamilyMacOS} {
		report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 3, PendingSecurityCount: 1, RebootRequired: true,
			ReleaseUpgrade: &models.ReleaseUpgrade{Status: models.FactStatusAvailable, Name: "X"},
			Updates:        []models.PendingUpdate{row("a", "1", "2", models.SecurityYes), row("b", "1", "2", models.SecurityNo)}}
		in := knownInput(report)
		in.OSFamily = family
		host := buildOne(t, in, Options{})
		assert.Equal(t, string(StateNotSupported), host.PackageState)
		assert.Empty(t, host.Items, "[AC-008] %s lists nothing from the report", family)
		assert.False(t, host.UpToDate)
	}
}

// Covers AC-011: a report whose total is lower than the rows it carries still
// counts every row, also when the row budget cuts the list. Build must not trust
// the total alone.
func TestBuild_PD_AC011_QA_TotalLowerThanTheRowsIsRaisedToTheRows(t *testing.T) {
	rows := []models.PendingUpdate{row("a", "1", "2", models.SecurityNo), row("b", "1", "2", models.SecurityNo), row("c", "1", "2", models.SecurityNo),
		row("d", "1", "2", models.SecurityNo), row("e", "1", "2", models.SecurityNo)}
	in := knownInput(&models.UpdateInfo{PendingUpdates: 2, Updates: rows})
	host := buildOne(t, in, Options{PackageRowBudget: 3})
	count, _ := totals(host, TypePackage)
	assert.Equal(t, 5, count, "[AC-011] five rows are five updates, whatever pending_updates says")
}

// Covers AC-015: an image written as a URL with a user and password is masked in
// the container item.
func TestBuild_PD_AC015_QA_ImageUrlPasswordIsMasked(t *testing.T) {
	in := knownInput(&models.UpdateInfo{})
	in.Containers = Containers{Outdated: []Container{{ID: "c1", Name: "web", Image: "https://user:hunter2secret@registry.example/web:1"}}, OutdatedTotal: 1}
	host := buildOne(t, in, Options{})
	assert.NotContains(t, host.Items[0].Source, "hunter2secret", "[AC-015] the password of a URL image is masked")
	assert.Contains(t, host.Items[0].Source, "registry.example/web:1", "[AC-015] the rest of the image stays readable")
}

// Covers AC-010/AC-013: property test. For random reports and budgets, the sums
// that the dashboard shows (count, security_count) equal the totals the agent
// reported, with the one rule of AD-009 for stale lists. A wrong "nothing to
// update" can only come from a sum that is lower than the report.
func TestBuild_PD_AC010_QA_SumsEqualTheReportedTotalsForRandomReports(t *testing.T) {
	rng := rand.New(rand.NewSource(20261215))
	for i := 0; i < 3000; i++ {
		n := rng.Intn(40)
		var rows []models.PendingUpdate
		listedSecurity := 0
		for j := 0; j < n; j++ {
			sec := []string{models.SecurityYes, models.SecurityNo, ""}[rng.Intn(3)]
			r := row(fmt.Sprintf("pkg-%d", rng.Intn(25)), "1", "2", sec) // names repeat: two architectures
			if sec == "" && rng.Intn(4) == 0 {
				r.IsSecurity = true // legacy flag only
			}
			if r.Security == models.SecurityYes || r.IsSecurity {
				listedSecurity++
			}
			rows = append(rows, r)
		}
		pending := n + rng.Intn(60)              // a total larger than the listed rows
		secTotal := listedSecurity + rng.Intn(5) // the agent counts at least the rows it flags
		if secTotal > pending {
			secTotal = pending
		}
		stale := rng.Intn(3) == 0
		report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: pending, PendingSecurityCount: secTotal, Updates: rows}
		if stale {
			report.ListsFreshness = models.ListsStale
		}
		in := knownInput(report)
		budget := 0
		if rng.Intn(2) == 0 {
			budget = 1 + rng.Intn(20)
		}
		host := buildOne(t, in, Options{PackageRowBudget: budget})

		wantSecurity := secTotal
		wantCount := pending
		if stale {
			wantCount = wantSecurity
		}
		count, security := totals(host, TypePackage)
		require.Equal(t, wantSecurity, security, "round %d: security sum (stale=%v budget=%d pending=%d sec=%d rows=%d flagged=%d)", i, stale, budget, pending, secTotal, n, listedSecurity)
		require.Equal(t, wantCount, count, "round %d: package sum (stale=%v budget=%d pending=%d sec=%d rows=%d flagged=%d)", i, stale, budget, pending, secTotal, n, listedSecurity)
		require.False(t, host.UpToDate && count > 0, "round %d: a host with pending packages is never up to date", i)
	}
}

// Covers AC-056: documents the visibility of the response budget. Hosts after the
// one that used the budget up still carry every total, in summary items. The
// answer has no field that says the list was cut; the summary text for security
// updates reads "this agent does not say which" even though the cause is the
// budget. This test pins the totals, which are what a wrong "nothing to update"
// would break.
func TestBuild_PD_AC056_QA_AHostBehindAnExhaustedBudgetStillShowsItsTotals(t *testing.T) {
	big := make([]models.PendingUpdate, 50)
	for i := range big {
		big[i] = row(fmt.Sprintf("big-%d", i), "1", "2", models.SecurityYes)
	}
	first := knownInput(&models.UpdateInfo{PendingUpdates: 50, PendingSecurityCount: 50, Updates: big})
	first.DeviceID, first.Hostname = "dev-a", "aaa"
	victim := knownInput(&models.UpdateInfo{PendingUpdates: 3, PendingSecurityCount: 2,
		Updates: []models.PendingUpdate{row("openssl", "1", "2", models.SecurityYes), row("libssl", "1", "2", models.SecurityYes), row("curl", "1", "2", models.SecurityNo)}})
	victim.DeviceID, victim.Hostname = "dev-b", "bbb"
	resp := Build(fixedNow, []HostInput{first, victim}, Options{PackageRowBudget: 50})

	h := resp.Hosts[1]
	assert.Equal(t, string(StateKnown), h.PackageState)
	count, security := totals(h, TypePackage)
	assert.Equal(t, 3, count, "[AC-056] the packages of the host behind the budget are counted")
	assert.Equal(t, 2, security, "[AC-056] and so are its security updates")
	assert.False(t, h.UpToDate, "[AC-056] and it is not up to date")
}
