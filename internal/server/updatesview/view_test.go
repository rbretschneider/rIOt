package updatesview

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// knownInput is a recent apt host with the given pending report.
func knownInput(report *models.UpdateInfo) HostInput {
	if report.PackageManager == "" {
		report.PackageManager = "apt"
	}
	if report.ListsFreshness == "" {
		report.ListsFreshness = models.ListsFresh
	}
	if report.LastCheckTime == nil {
		report.LastCheckTime = ptrTime(fixedNow.Add(-time.Hour))
	}
	return HostInput{
		DeviceID: "dev-1", Hostname: "host-a", Status: "online", OSFamily: "linux",
		UpdatesAt: ptrTime(fixedNow.Add(-time.Minute)), Updates: report,
	}
}

func buildOne(t *testing.T, in HostInput, opts Options) Host {
	t.Helper()
	resp := Build(fixedNow, []HostInput{in}, opts)
	require.Len(t, resp.Hosts, 1)
	return resp.Hosts[0]
}

// totals is what the dashboard sums: the package filter and the security flag.
func totals(h Host, typ string) (count, security int) {
	for _, it := range h.Items {
		if typ == "" || it.Type == typ {
			count += it.Count
			security += it.SecurityCount
		}
	}
	return count, security
}

func row(name, cur, newVer, security string) models.PendingUpdate {
	return models.PendingUpdate{Name: name, CurrentVer: cur, NewVer: newVer, Source: "stable", Security: security, IsSecurity: security == models.SecurityYes}
}

func TestBuild_PD_AC009_UpToDateOnlyWhenKnownAndNothingOutdated(t *testing.T) {
	host := buildOne(t, knownInput(&models.UpdateInfo{}), Options{})
	assert.Equal(t, "known", host.PackageState, "[AC-009] fixture host must be Known")
	assert.True(t, host.UpToDate, "[AC-009] a Known host with no outdated item is up to date")
	assert.Empty(t, host.Items, "[AC-009] it has no item")

	in := knownInput(&models.UpdateInfo{})
	in.Containers = Containers{Outdated: []Container{{ID: "c1", Name: "/web", Image: "example/web:1"}}, OutdatedTotal: 1}
	host = buildOne(t, in, Options{})
	assert.False(t, host.UpToDate, "[AC-009] one outdated container removes the up-to-date label")
	require.Len(t, host.Items, 1)
	assert.Equal(t, TypeContainer, host.Items[0].Type)
}

func TestBuild_PD_AC004_ZeroFromOldListsIsNeverUpToDate(t *testing.T) {
	in := knownInput(&models.UpdateInfo{LastCheckTime: ptrTime(fixedNow.Add(-60 * 24 * time.Hour))})
	host := buildOne(t, in, Options{})
	assert.Equal(t, "cant_tell", host.PackageState, "[AC-004] lists of 60 days are not proof of zero")
	assert.False(t, host.UpToDate, "[AC-004] a zero from old lists must never be up to date")
	assert.Equal(t, []string{"list_age_old"}, host.Reasons, "[AC-004] reason")
	require.NotNil(t, host.ListsRefreshedAt, "[AC-004] the list age is reported")
}

func TestBuild_PD_AC003_FailedCheckAndNoDataAndNeverSeen(t *testing.T) {
	failed := knownInput(&models.UpdateInfo{CheckFailed: true})
	host := buildOne(t, failed, Options{})
	assert.Equal(t, []string{"check_failed"}, host.Reasons, "[AC-003] failed check")
	assert.False(t, host.UpToDate, "[AC-003] failed check is not up to date")

	never := HostInput{DeviceID: "dev-2", Hostname: "host-b", Status: "offline", OSFamily: "linux"}
	host = buildOne(t, never, Options{})
	assert.Equal(t, "cant_tell", host.PackageState, "[AC-007] never-seen host")
	assert.Equal(t, []string{"no_data"}, host.Reasons, "[AC-007] no data")
	assert.False(t, host.UpToDate, "[AC-007] never-seen host is not up to date")
	assert.Nil(t, host.UpdatesAt, "[AC-007] no report time")
	assert.NotNil(t, host.Items, "items must be an empty list, never null")
}

func TestBuild_PD_AC008_UnsupportedHostNeverUpToDate(t *testing.T) {
	in := HostInput{DeviceID: "dev-w", Hostname: "win-a", Status: "online", OSFamily: "windows"}
	host := buildOne(t, in, Options{})
	assert.Equal(t, "not_supported", host.PackageState, "[AC-008] Windows is Not supported")
	assert.False(t, host.UpToDate, "[AC-008] Not supported is never up to date")
	assert.Empty(t, host.Reasons, "[AC-008] Not supported is outside the Can't tell reasons")
	assert.Equal(t, CodeNotApt, host.Actions.Check.Code, "[AC-008] no action on an unsupported host")
}

func TestBuild_PD_AC008_UnsupportedHostKeepsItsAgentAndContainerItems(t *testing.T) {
	in := HostInput{DeviceID: "dev-w", Hostname: "win-a", Status: "online", OSFamily: "windows", AgentVersion: "2.0.0"}
	host := buildOne(t, in, Options{LatestAgent: func(string) (string, bool) { return "2.1.0", true }})
	require.Len(t, host.Items, 1, "[AC-008] an outdated agent is outdated on every system")
	assert.Equal(t, TypeAgent, host.Items[0].Type)
	assert.False(t, host.UpToDate, "[AC-008] an unsupported host is not up to date even with no item")
}

func TestBuild_PD_AC010_OldAgentTotalsWithoutPackageNames(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 30, PendingSecurityCount: 7}
	host := buildOne(t, knownInput(report), Options{})

	packages, _ := totals(host, TypePackage)
	_, security := totals(host, TypePackage)
	assert.Equal(t, 30, packages, "[AC-010] the package filter states 30, not 37")
	assert.Equal(t, 7, security, "[AC-010] the security filter states 7")

	var summaries []Item
	for _, it := range host.Items {
		if it.Summary {
			summaries = append(summaries, it)
		}
	}
	require.Len(t, summaries, 2, "[AC-010] one summary for the packages and one for the security count")
	assert.Equal(t, "7 security updates; this agent does not say which", summaries[1].Name, "[AC-010] security summary text")
	assert.Equal(t, 0, summaries[1].Count, "[AC-010] a security summary adds no package")
	assert.Equal(t, 7, summaries[1].SecurityCount, "[AC-010] it adds the security total")
	assert.Equal(t, 30, summaries[0].Count, "[AC-010] the other summary carries all packages")
	assert.Equal(t, CodeAgentTooOld, host.Actions.SecurityOnly.Code, "[AC-010] the new actions are disabled with R2")
	for _, it := range host.Items {
		assert.Empty(t, it.Installed, "[AC-010] a missing value is absent, shown as Not reported")
	}
}

func TestBuild_PD_AC011_TotalSurvivesCutRows(t *testing.T) {
	rows := make([]models.PendingUpdate, 1000)
	for i := range rows {
		rows[i] = row(fmt.Sprintf("pkg-%04d", i), "1", "2", models.SecurityNo)
	}
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 5000, Updates: rows}
	host := buildOne(t, knownInput(report), Options{})
	count, _ := totals(host, TypePackage)
	assert.Equal(t, 5000, count, "[AC-011] the total of 5,000 is still shown with 1,000 rows listed")
	last := host.Items[len(host.Items)-1]
	assert.True(t, last.Summary, "[AC-011] the cut rows are one summary")
	assert.Equal(t, 4000, last.Count, "[AC-011] the summary counts the difference")
	assert.Equal(t, "4000 more packages", last.Name)
}

func TestBuild_PD_AC013_StaleListsKeepOnlySecurityPackages(t *testing.T) {
	rows := make([]models.PendingUpdate, 0, 38)
	for i := 0; i < 38; i++ {
		security := models.SecurityNo
		if i < 3 {
			security = models.SecurityYes
		}
		rows = append(rows, row(fmt.Sprintf("pkg-%02d", i), "1", "2", security))
	}
	report := &models.UpdateInfo{PackageManager: "apt", ListsFreshness: models.ListsStale, PendingUpdates: 38, PendingSecurityCount: 3, Updates: rows}
	host := buildOne(t, knownInput(report), Options{})

	assert.Equal(t, "cant_tell", host.PackageState, "[AC-013] stale lists make the host Can't tell")
	assert.Equal(t, []string{"lists_stale"}, host.Reasons)
	count, security := totals(host, TypePackage)
	assert.Equal(t, 3, count, "[AC-013] Package updates gains only the 3 security packages")
	assert.Equal(t, 3, security, "[AC-013] Security updates gains the 3")
	for _, it := range host.Items {
		assert.True(t, it.ListsOutOfDate, "[AC-013] the security rows are marked (lists out of date)")
		assert.False(t, it.Selectable, "[AC-037] a row from stale lists cannot be ticked")
		assert.Equal(t, NotSelectableListsStale, it.NotSelectable, "[AC-037] reason")
	}
}

func TestBuild_PD_AC013_StaleListsWithoutPackageFlags(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", ListsFreshness: models.ListsStale, PendingUpdates: 38, PendingSecurityCount: 3}
	host := buildOne(t, knownInput(report), Options{})
	count, security := totals(host, TypePackage)
	assert.Equal(t, 3, count, "[AC-013] the summary of a stale host adds N to the packages")
	assert.Equal(t, 3, security, "[AC-013] and N to the security count")
	require.Len(t, host.Items, 1)
	assert.True(t, host.Items[0].Summary)
}

func TestBuild_PD_AC014_PendingKernelAloneIsNoReboot(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", PendingKernelUpdate: true, PendingKernelVersion: "6.12", RebootRequired: false}
	host := buildOne(t, knownInput(report), Options{})
	assert.Empty(t, host.Items, "[AC-014] a pending kernel with reboot_required=false makes no reboot item")

	report.RebootRequired = true
	host = buildOne(t, knownInput(report), Options{})
	require.Len(t, host.Items, 1, "[AC-014] reboot_required=true makes one")
	assert.Equal(t, TypeReboot, host.Items[0].Type)
	assert.Equal(t, 1, host.Items[0].Count)
}

func TestBuild_PD_AC015_ContainersAreCountedAndUncheckedAreStated(t *testing.T) {
	in := knownInput(&models.UpdateInfo{})
	in.Containers = Containers{
		Outdated:      []Container{{ID: "c1", Name: "/web", Image: "registry.example/web:1"}},
		OutdatedTotal: 1,
		Unchecked:     3,
	}
	host := buildOne(t, in, Options{})
	assert.Equal(t, 3, host.ContainersUnchecked, "[AC-015] containers that could not be checked are stated")
	require.Len(t, host.Items, 1)
	assert.Equal(t, "web", host.Items[0].Name, "[AC-015] the container name has no slash")
	assert.Equal(t, "registry.example/web:1", host.Items[0].Source, "[AC-015] the image is the source")
}

func TestBuild_PD_AC015_ContainerCapIsOneSummary(t *testing.T) {
	var outdated []Container
	for i := 0; i < MaxOutdatedContainers; i++ {
		outdated = append(outdated, Container{ID: fmt.Sprintf("c%d", i), Name: fmt.Sprintf("web-%d", i)})
	}
	in := knownInput(&models.UpdateInfo{})
	in.Containers = Containers{Outdated: outdated, OutdatedTotal: 450}
	host := buildOne(t, in, Options{})
	count, _ := totals(host, TypeContainer)
	assert.Equal(t, 450, count, "[AC-015] the cut containers stay in the count")
	assert.Len(t, host.Items, MaxOutdatedContainers+1, "[AC-015] 200 containers and one summary")
}

func TestBuild_PD_AC015_ImageCredentialsAreMasked(t *testing.T) {
	in := knownInput(&models.UpdateInfo{})
	in.Containers = Containers{Outdated: []Container{{ID: "c1", Name: "web", Image: "app --token=sk-abcdefghijklmnopqrstuvwxyz0123456789"}}, OutdatedTotal: 1}
	host := buildOne(t, in, Options{})
	assert.NotContains(t, host.Items[0].Source, "sk-abcdefghijklmnopqrstuvwxyz0123456789", "[AC-015] the image is masked like in the containers endpoint")
}

func TestBuild_PD_AC018_EveryTypeIsAnItem(t *testing.T) {
	report := &models.UpdateInfo{
		PackageManager: "apt",
		ReleaseUpgrade: &models.ReleaseUpgrade{Status: models.FactStatusAvailable, Name: "Debian 14"},
		ExtraUpdaters: models.ExtraUpdaterList{
			{ID: "dietpi", Status: models.ExtraStatusUpdateAvailable, InstalledVersion: "9.20", AvailableVersion: "10.0"},
			{ID: "other", Status: models.ExtraStatusUpToDate},
		},
	}
	in := knownInput(report)
	in.AgentVersion = "2.80.0"
	host := buildOne(t, in, Options{LatestAgent: func(v string) (string, bool) { return "2.90.0", v == "2.80.0" }})

	byType := map[string]Item{}
	for _, it := range host.Items {
		byType[it.Type] = it
	}
	require.Len(t, host.Items, 3, "[AC-018] DietPi, release upgrade and agent make 3 items")
	assert.Equal(t, "dietpi", byType[TypeExtra].Name)
	assert.Equal(t, "9.20", byType[TypeExtra].Installed)
	assert.Equal(t, "10.0", byType[TypeExtra].Available)
	assert.Equal(t, "Debian 14", byType[TypeRelease].Available)
	assert.Equal(t, "2.80.0", byType[TypeAgent].Installed)
	assert.Equal(t, "2.90.0", byType[TypeAgent].Available)
	all, _ := totals(host, "")
	assert.Equal(t, 3, all, "[AC-018] the all-items number is 3")
}

func TestBuild_PD_AC018_NoAgentItemWithoutAVersionOrWhenCurrent(t *testing.T) {
	in := knownInput(&models.UpdateInfo{})
	host := buildOne(t, in, Options{LatestAgent: func(string) (string, bool) { return "9.9.9", true }})
	assert.Empty(t, host.Items, "[AC-018] a host whose agent version is unknown gets no agent item")

	in.AgentVersion = "dev"
	host = buildOne(t, in, Options{LatestAgent: func(string) (string, bool) { return "", false }})
	assert.Empty(t, host.Items, "[AC-018] no newer release, no item")
}

func TestBuild_PD_AC019_PackageRowFields(t *testing.T) {
	report := &models.UpdateInfo{
		PackageManager: "apt",
		PendingUpdates: 4, PendingSecurityCount: 1,
		HeldPackages: []string{"nginx"},
		OtherHolds:   &models.OtherHolds{Status: "ok", Packages: []string{"curl"}},
		Updates: []models.PendingUpdate{
			{Name: "apache2-bin", CurrentVer: "2.4.71-1", NewVer: "2.4.72-1", Source: "stable-security", Security: models.SecurityYes, IsSecurity: true},
			{Name: "nginx", CurrentVer: "1.0", NewVer: "1.1", Source: "stable", Security: models.SecurityNo},
			{Name: "curl", CurrentVer: "8.0", NewVer: "8.1", Source: "stable", Security: models.SecurityNo},
			{Name: "linux-image-6.12", CurrentVer: "6.12.1", NewVer: "6.12.2", Source: "stable", Security: models.SecurityNo, Class: "kernel"},
		},
	}
	host := buildOne(t, knownInput(report), Options{})
	require.Len(t, host.Items, 4)
	byName := map[string]Item{}
	for _, it := range host.Items {
		byName[it.Name] = it
	}

	apache := byName["apache2-bin"]
	assert.Equal(t, "2.4.71-1", apache.Installed, "[AC-019] installed version")
	assert.Equal(t, "2.4.72-1", apache.Available, "[AC-019] available version")
	assert.Equal(t, "stable-security", apache.Source, "[AC-019] source")
	assert.Equal(t, SecurityYes, apache.Security, "[AC-019] security flag")
	assert.True(t, apache.Selectable, "[AC-037] an ordinary package can be ticked")
	assert.Equal(t, 1, apache.SecurityCount)

	assert.True(t, byName["nginx"].Held, "[AC-037] a package held by rIOt is held")
	assert.False(t, byName["nginx"].Selectable, "[AC-037] a held package cannot be ticked")
	assert.Equal(t, NotSelectableHeld, byName["nginx"].NotSelectable, "[AC-037] reason held")
	assert.True(t, byName["curl"].Held, "[AC-037] a foreign hold counts as held")
	assert.Equal(t, "kernel", byName["linux-image-6.12"].Class, "[AC-019] reboot class")
	assert.Equal(t, NotSelectableRebootClass, byName["linux-image-6.12"].NotSelectable, "[AC-037] reason reboot_class")
	assert.False(t, byName["linux-image-6.12"].Held, "[AC-037] a kernel is not held by being a kernel")
}

func TestBuild_PD_AC037_NameOutsideTheGrammarCannotBeTicked(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 3, Updates: []models.PendingUpdate{
		row("Upper", "1", "2", models.SecurityNo),
		row("-oX=y", "1", "2", models.SecurityNo),
		row("ok-name", "1", "2", models.SecurityNo),
	}}
	host := buildOne(t, knownInput(report), Options{})
	assert.Equal(t, NotSelectableInvalidName, host.Items[0].NotSelectable, "[AC-037] upper case")
	assert.Equal(t, NotSelectableInvalidName, host.Items[1].NotSelectable, "[AC-037] an option-like name")
	assert.True(t, host.Items[2].Selectable, "[AC-037] a valid name")
}

func TestBuild_PD_AC037_DnfRowsCannotBeTicked(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "dnf", PendingUpdates: 1, Updates: []models.PendingUpdate{row("bash", "", "5.2", models.SecurityNo)}}
	host := buildOne(t, knownInput(report), Options{})
	assert.False(t, host.Items[0].Selectable, "[AC-037] Patch selected is apt only")
	assert.Equal(t, CodeNotApt, host.Actions.Selected.Code, "[AC-037] and the action says why")
}

func TestBuild_PD_AC019_SameNameForTwoArchitecturesHasTwoIDs(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 2, Updates: []models.PendingUpdate{
		row("libc6", "1", "2", models.SecurityNo), row("libc6", "1", "2", models.SecurityNo),
	}}
	host := buildOne(t, knownInput(report), Options{})
	assert.NotEqual(t, host.Items[0].ID, host.Items[1].ID, "[AC-019] an item ID is unique within a host")
}

func TestBuild_PD_AC054_HostAndOSNamesLoseBidirectionalControls(t *testing.T) {
	out := Build(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), []HostInput{
		{DeviceID: "d1", Hostname: "web\u202e10-bd", OSName: "Deb\u2066ian\n12"},
	}, Options{})

	require.Len(t, out.Hosts, 1)
	assert.Equal(t, "web10-bd", out.Hosts[0].Hostname)
	assert.Equal(t, "Debian12", out.Hosts[0].OSName)
}

func TestBuild_PD_AC054_HostileTextIsDataNotMarkup(t *testing.T) {
	// The ingest cleans control and bidirectional characters. What remains, such
	// as HTML, is passed on unchanged and rendered as a text node by the web.
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 1, Updates: []models.PendingUpdate{
		row("<img src=x onerror=alert(1)>", "<b>1</b>", "2", models.SecurityNo),
	}}
	host := buildOne(t, knownInput(report), Options{})
	assert.Equal(t, "<img src=x onerror=alert(1)>", host.Items[0].Name, "[AC-054] the name is data and is not rewritten")
	assert.False(t, host.Items[0].Selectable, "[AC-054] and it cannot be ticked")
}

func TestBuild_PD_AC016_OfflineHostKeepsLastKnownNumbersWithTheirAge(t *testing.T) {
	report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 2, PendingSecurityCount: 1, Updates: []models.PendingUpdate{
		row("a", "1", "2", models.SecurityYes), row("b", "1", "2", models.SecurityNo),
	}, LastCheckTime: ptrTime(fixedNow.Add(-15 * 24 * time.Hour))}
	in := knownInput(report)
	in.Status = "offline"
	in.UpdatesAt = ptrTime(fixedNow.Add(-15 * 24 * time.Hour))
	host := buildOne(t, in, Options{})
	count, security := totals(host, TypePackage)
	assert.Equal(t, 2, count, "[AC-016] last known packages stay in the numbers")
	assert.Equal(t, 1, security, "[AC-016] last known security count stays")
	assert.Equal(t, "cant_tell", host.PackageState, "[AC-016] but the host is Can't tell")
	assert.Contains(t, host.Reasons, "report_old", "[AC-016] with the report age as a reason")
	assert.False(t, host.UpToDate, "[AC-016] and never a success state")
	require.NotNil(t, host.UpdatesAt)
	assert.Equal(t, fixedNow.Add(-15*24*time.Hour), *host.UpdatesAt, "[AC-016] the report time is given so the age can be shown")
}

func TestBuild_PD_AC073_RepairSuggested(t *testing.T) {
	cases := []struct {
		name string
		run  *RunFact
		pm   string
		want bool
	}{
		{"no run", nil, "apt", false},
		{"failed full run", &RunFact{Mode: "full", Status: "failed"}, "apt", true},
		{"timed out run", &RunFact{Mode: "full", Status: "timed_out"}, "apt", true},
		{"later success", &RunFact{Mode: "full", Status: "succeeded"}, "apt", false},
		{"refused with a broken package state", &RunFact{Mode: "security_only", Status: "failed", Step: "refused_package_state_broken"}, "apt", true},
		{"refused with a broken state whatever its status", &RunFact{Mode: "selected", Status: "succeeded", Step: "refused_package_state_broken"}, "apt", true},
		{"a full run cannot claim a refusal by its step", &RunFact{Mode: "full", Status: "succeeded", Step: "refused_package_state_broken"}, "apt", false},
		{"not apt", &RunFact{Mode: "full", Status: "failed"}, "dnf", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := knownInput(&models.UpdateInfo{PackageManager: tc.pm})
			in.Run = tc.run
			assert.Equal(t, tc.want, buildOne(t, in, Options{}).RepairSuggested, "[AC-073] repair_suggested")
		})
	}
}

func TestBuild_PD_AC010_AutoPatchNeedsTheDeviceFlagAndAnEnabledMode(t *testing.T) {
	in := knownInput(&models.UpdateInfo{})
	in.AutoPatch = true
	assert.True(t, buildOne(t, in, Options{AutoPatchOn: true}).AutoPatch, "auto_patch is true when both are on")
	assert.False(t, buildOne(t, in, Options{AutoPatchOn: false}).AutoPatch, "a disabled server mode switches it off")
	in.AutoPatch = false
	assert.False(t, buildOne(t, in, Options{AutoPatchOn: true}).AutoPatch, "so does the device flag")
}

func TestBuild_PD_AC010_CountsNeverCountAnItemTwice(t *testing.T) {
	cases := []struct {
		name    string
		report  models.UpdateInfo
		total   int
		secrets int
	}{
		{"rows with flags", models.UpdateInfo{PendingUpdates: 3, PendingSecurityCount: 1, Updates: []models.PendingUpdate{
			row("a", "1", "2", models.SecurityYes), row("b", "1", "2", models.SecurityNo), row("c", "1", "2", models.SecurityNo)}}, 3, 1},
		{"rows without flags and a security total", models.UpdateInfo{PendingUpdates: 2, PendingSecurityCount: 2, Updates: []models.PendingUpdate{
			{Name: "a", NewVer: "2"}, {Name: "b", NewVer: "2"}}}, 2, 2},
		{"legacy boolean only", models.UpdateInfo{PendingUpdates: 1, PendingSecurityCount: 1, Updates: []models.PendingUpdate{
			{Name: "a", NewVer: "2", IsSecurity: true}}}, 1, 1},
		{"cut rows keep their security rows", models.UpdateInfo{PendingUpdates: 10, PendingSecurityCount: 4, Updates: []models.PendingUpdate{
			row("a", "1", "2", models.SecurityYes), row("b", "1", "2", models.SecurityYes)}}, 10, 4},
		{"total below the rows is raised", models.UpdateInfo{PendingUpdates: 0, PendingSecurityCount: 0, Updates: []models.PendingUpdate{
			row("a", "1", "2", models.SecurityNo)}}, 1, 0},
		{"negative security total", models.UpdateInfo{PendingUpdates: 1, PendingSecurityCount: -4, Updates: []models.PendingUpdate{
			row("a", "1", "2", models.SecurityNo)}}, 1, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := tc.report
			host := buildOne(t, knownInput(&report), Options{})
			count, security := totals(host, TypePackage)
			assert.Equal(t, tc.total, count, "[AC-010] package total")
			assert.Equal(t, tc.secrets, security, "[AC-010] security total")
		})
	}
}

func TestBuild_PD_AC056_SizeOfTheAnswerIsBounded(t *testing.T) {
	// 500 hosts with the largest report an ingest keeps: 1,000 rows each, and
	// 200 outdated containers. No host may add more than 1,000 + 1 + 200 + 1
	// package, container and summary items plus the few fixed ones.
	rows := make([]models.PendingUpdate, models.MaxUpdateRows)
	for i := range rows {
		rows[i] = row(fmt.Sprintf("package-%04d", i), "1.0", "2.0", models.SecurityNo)
	}
	var outdated []Container
	for i := 0; i < MaxOutdatedContainers; i++ {
		outdated = append(outdated, Container{ID: fmt.Sprintf("c%d", i), Name: fmt.Sprintf("container-%d", i)})
	}
	hosts := make([]HostInput, 500)
	for i := range hosts {
		report := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 100000, PendingSecurityCount: 50,
			RebootRequired: true, Updates: rows,
			ReleaseUpgrade: &models.ReleaseUpgrade{Status: models.FactStatusAvailable, Name: "Release"}}
		hosts[i] = knownInput(report)
		hosts[i].DeviceID = fmt.Sprintf("dev-%03d", i)
		hosts[i].Containers = Containers{Outdated: outdated, OutdatedTotal: 5000}
	}
	resp := Build(fixedNow, hosts, Options{})
	maxPerHost := models.MaxUpdateRows + 2 + 1 + 1 + models.MaxExtraUpdaters + MaxOutdatedContainers + 1 + 1
	for _, h := range resp.Hosts {
		assert.LessOrEqual(t, len(h.Items), maxPerHost, "[AC-056] a host lists at most %d items", maxPerHost)
	}
}

func TestBuild_PD_AC056_RowBudgetFoldsIntoSummariesAndKeepsEveryTotal(t *testing.T) {
	mk := func(id string, n, secure int) HostInput {
		rows := make([]models.PendingUpdate, 0, n)
		for i := 0; i < n; i++ {
			s := models.SecurityNo
			if i < secure {
				s = models.SecurityYes
			}
			rows = append(rows, row(fmt.Sprintf("pkg-%s-%d", id, i), "1", "2", s))
		}
		in := knownInput(&models.UpdateInfo{PackageManager: "apt", PendingUpdates: n, PendingSecurityCount: secure, Updates: rows})
		in.DeviceID = id
		return in
	}
	resp := Build(fixedNow, []HostInput{mk("a", 7, 3), mk("b", 4, 4), mk("c", 5, 0)}, Options{PackageRowBudget: 6})

	listed := 0
	for _, h := range resp.Hosts {
		for _, it := range h.Items {
			if !it.Summary {
				listed++
			}
		}
	}
	assert.Equal(t, 6, listed, "[AC-056] at most the budget of package rows is listed in one answer")

	wantCount := map[string]int{"a": 7, "b": 4, "c": 5}
	wantSecurity := map[string]int{"a": 3, "b": 4, "c": 0}
	for _, h := range resp.Hosts {
		count, security := totals(h, TypePackage)
		assert.Equal(t, wantCount[h.DeviceID], count, "[AC-056] host %s: the cut rows stay in the package total", h.DeviceID)
		assert.Equal(t, wantSecurity[h.DeviceID], security, "[AC-056] host %s: the cut rows stay in the security total", h.DeviceID)
	}
}

func TestBuild_PD_AC056_RowBudgetOnAStaleHostKeepsItsSecurityTotal(t *testing.T) {
	rows := []models.PendingUpdate{row("s1", "1", "2", models.SecurityYes), row("s2", "1", "2", models.SecurityYes), row("p1", "1", "2", models.SecurityNo)}
	in := knownInput(&models.UpdateInfo{PackageManager: "apt", ListsFreshness: models.ListsStale, PendingUpdates: 3, PendingSecurityCount: 2, Updates: rows})
	host := Build(fixedNow, []HostInput{in}, Options{PackageRowBudget: 1}).Hosts[0]
	count, security := totals(host, TypePackage)
	assert.Equal(t, 2, count, "[AC-056] a stale host counts only its security packages, also when cut")
	assert.Equal(t, 2, security, "[AC-056] and keeps its security total")
}

func TestBuild_PD_AC056_ContainerBudget(t *testing.T) {
	mk := func(id string) HostInput {
		in := knownInput(&models.UpdateInfo{})
		in.DeviceID = id
		in.Containers = Containers{Outdated: []Container{{ID: id + "1", Name: "a"}, {ID: id + "2", Name: "b"}, {ID: id + "3", Name: "c"}}, OutdatedTotal: 3}
		return in
	}
	resp := Build(fixedNow, []HostInput{mk("x"), mk("y")}, Options{ContainerBudget: 4})
	listed := 0
	for _, h := range resp.Hosts {
		count, _ := totals(h, TypeContainer)
		assert.Equal(t, 3, count, "[AC-056] host %s keeps all its outdated containers in the count", h.DeviceID)
		for _, it := range h.Items {
			if !it.Summary {
				listed++
			}
		}
	}
	assert.Equal(t, 4, listed, "[AC-056] at most the budget of containers is listed in one answer")
}
