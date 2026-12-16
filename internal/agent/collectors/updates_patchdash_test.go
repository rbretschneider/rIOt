package collectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 3: per-package details, last check time, check_failed and
// platform. The fixtures under testdata are the recorded stdout of
// `LC_ALL=C apt list --upgradable` on apt 2.6.2 (Debian 12) and apt 3.0.4
// (Debian 13) against local file: archives with a security suite, a main suite,
// a package offered by both, a third-party suite and a suite-less archive.

func readAptFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(data)
}

var aptFixtures = []struct{ apt, file string }{
	{"apt 2.6.2", "apt_list_upgradable_apt2.6.2.txt"},
	{"apt 3.0.4", "apt_list_upgradable_apt3.0.4.txt"},
}

// fakeCommands answers collector commands by their full command line. A line
// that is not in the table fails the test, so a new command cannot slip in.
type fakeCommands struct {
	t     *testing.T
	reply map[string]fakeReply
	calls []string
	envs  map[string][]string
}

type fakeReply struct {
	stdout string
	code   int
	err    error
}

func newFakeCommands(t *testing.T, reply map[string]fakeReply) *fakeCommands {
	return &fakeCommands{t: t, reply: reply, envs: map[string][]string{}}
}

func (f *fakeCommands) run(_ context.Context, env []string, name string, args ...string) ([]byte, int, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, line)
	f.envs[line] = env
	r, ok := f.reply[line]
	if !ok {
		f.t.Fatalf("unexpected command %q", line)
	}
	return []byte(r.stdout), r.code, r.err
}

const (
	aptListCmd    = "apt list --upgradable"
	dpkgSelectCmd = "dpkg --get-selections"
	dpkgQueryCmd  = "dpkg-query -W -f=${Status} unattended-upgrades"
	dnfCheckCmd   = "dnf check-update -q"
	dnfSecCmd     = "dnf check-update -q --security"
	rpmCmd        = "rpm -qa --qf %{NAME}\n"
)

func aptCollector(t *testing.T, replies map[string]fakeReply) (*UpdatesCollector, *fakeCommands) {
	t.Helper()
	dir := t.TempDir()
	fake := newFakeCommands(t, replies)
	return &UpdatesCollector{
		runOut:                 fake.run,
		aptRoot:                aptTree(t),
		kernelRoot:             t.TempDir(),
		rebootRequiredPath:     filepath.Join(dir, "reboot-required"),
		rebootRequiredPkgsPath: filepath.Join(dir, "reboot-required.pkgs"),
		listsNow:               func() time.Time { return hours(3) },
	}, fake
}

func aptReplies(list string) map[string]fakeReply {
	return map[string]fakeReply{
		dpkgQueryCmd:  {code: 1},
		dpkgSelectCmd: {stdout: "bash\t\t\tinstall\ncurl\t\t\tinstall\n"},
		aptListCmd:    {stdout: list},
	}
}

func TestParseAptUpgradable_PD_AC001_ReportsBothVersionsSourceAndSecurity(t *testing.T) {
	t.Run("[AC-001] the line from the brief gives both versions, the suite and security yes", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\napache2-bin/stable-security 2.4.72-1~deb13u1 amd64 [upgradable from: 2.4.71-1~deb13u1]\n", info)

		require.Len(t, info.Updates, 1)
		assert.Equal(t, models.PendingUpdate{
			Name: "apache2-bin", CurrentVer: "2.4.71-1~deb13u1", NewVer: "2.4.72-1~deb13u1",
			IsSecurity: true, Source: "stable-security", Security: models.SecurityYes,
		}, info.Updates[0])
		assert.Equal(t, 1, info.PendingUpdates)
		assert.Equal(t, 1, info.PendingSecurityCount)
	})

	for _, fx := range aptFixtures {
		t.Run("[AC-001] recorded "+fx.apt+" output", func(t *testing.T) {
			info := &models.UpdateInfo{}
			parseAptUpgradable(readAptFixture(t, fx.file), info)

			want := map[string]struct{ source, security string }{
				"alpha":     {"stable-security", "yes"},
				"beta":      {"stable", "no"},
				"delta":     {"", ""},
				"epsilon":   {"third-party", "no"},
				"g++":       {"stable", "no"},
				"gamma":     {"stable,stable-security", "yes"},
				"libfoo++1": {"stable", "no"},
				"zeta":      {"stable-security", "yes"},
			}
			require.Len(t, info.Updates, len(want), "every package row of the listing is reported")
			for _, row := range info.Updates {
				exp, ok := want[row.Name]
				require.True(t, ok, "unexpected row %q", row.Name)
				assert.Equal(t, "1.0", row.CurrentVer, "%s: installed version", row.Name)
				assert.Equal(t, exp.source, row.Source, "%s: source", row.Name)
				assert.Equal(t, exp.security, row.Security, "%s: security", row.Name)
				assert.Equal(t, exp.security == "yes", row.IsSecurity, "%s: is_security follows security", row.Name)
			}
			assert.Equal(t, 8, info.PendingUpdates)
			assert.Equal(t, 3, info.PendingSecurityCount, "alpha, gamma and zeta come from a security suite")
		})
	}
}

func TestParseAptUpgradable_PD_AC001_SeveralOriginsAreOneRow(t *testing.T) {
	// Real line from the Proxmox host shape: one version offered by two archives.
	info := &models.UpdateInfo{}
	parseAptUpgradable("uuid-runtime/stable,stable-security 2.41.5-0+deb13u1 amd64 [upgradable from: 2.41.4-1]\n", info)

	require.Len(t, info.Updates, 1)
	assert.Equal(t, "stable,stable-security", info.Updates[0].Source, "the suite text is kept as apt printed it")
	assert.Equal(t, models.SecurityYes, info.Updates[0].Security, "one security suite among several is security")
	assert.Equal(t, 1, info.PendingSecurityCount, "the package is counted once")
}

func TestParseAptUpgradable_PD_AC001_OnlyTheSuiteDecidesSecurity(t *testing.T) {
	info := &models.UpdateInfo{}
	parseAptUpgradable("libfoo-security1/stable 1.1 amd64 [upgradable from: 1.0]\n"+
		"x/bookworm-security-extras 1 amd64 [upgradable from: 0]\n", info)

	require.Len(t, info.Updates, 2)
	assert.Equal(t, models.SecurityNo, info.Updates[0].Security, "a name containing -security is not a security suite")
	assert.Equal(t, models.SecurityNo, info.Updates[1].Security, "only a suite that ends in -security counts")
	assert.Equal(t, 0, info.PendingSecurityCount)
	assert.Equal(t, 2, info.PendingUpdates)
}

func TestParseAptUpgradable_PD_AC002_UnknownValuesStayEmpty(t *testing.T) {
	cases := []struct {
		name, line, source, security, current string
	}{
		{"suite unknown", "delta/unknown 4.0 all [upgradable from: 1.0]", "", "", "1.0"},
		{"suite empty", "delta/ 4.0 all [upgradable from: 1.0]", "", "", "1.0"},
		{"no installed version", "foo/stable 2.0 amd64", "stable", "no", ""},
		{"empty installed version", "foo/stable 2.0 amd64 [upgradable from: ]", "stable", "no", ""},
		{"unterminated installed version", "foo/stable 2.0 amd64 [upgradable from: 1.0", "stable", "no", ""},
		{"unknown next to a security suite is still security", "foo/unknown,stable-security 2.0 amd64 [upgradable from: 1]", "unknown,stable-security", "yes", "1"},
		{"unknown next to a normal suite is not known", "foo/stable,unknown 2.0 amd64 [upgradable from: 1]", "", "", "1"},
	}
	for _, tc := range cases {
		t.Run("[AC-002] "+tc.name, func(t *testing.T) {
			info := &models.UpdateInfo{}
			parseAptUpgradable(tc.line+"\n", info)

			require.Len(t, info.Updates, 1, "the package is still reported")
			row := info.Updates[0]
			assert.Equal(t, strings.SplitN(tc.line, "/", 2)[0], row.Name, "name")
			assert.Equal(t, tc.source, row.Source)
			assert.Equal(t, tc.security, row.Security, "an unknown value is empty, never \"no\"")
			assert.Equal(t, tc.current, row.CurrentVer)
			assert.Equal(t, 1, info.PendingUpdates)
		})
	}
}

func TestParseAptUpgradable_PD_AC002_NoiseIsNotARow(t *testing.T) {
	info := &models.UpdateInfo{}
	parseAptUpgradable("Listing... Done\r\n\nN: There is 1 additional version. Please use the '-a' option to see it.\n"+
		"WARNING: apt does not have a stable CLI interface.\nalpha/stable 2.0 all [upgradable from: 1.0]\r\n", info)

	require.Len(t, info.Updates, 1, "only the package row counts")
	assert.Equal(t, "alpha", info.Updates[0].Name)
	assert.Equal(t, "1.0", info.Updates[0].CurrentVer, "a trailing carriage return does not leak into a version")
	assert.Equal(t, 1, info.PendingUpdates)
}

func TestCollectAPT_PD_AC003_FailedCheckIsNotZero(t *testing.T) {
	cases := []struct {
		name  string
		reply fakeReply
	}{
		{"exit code 100", fakeReply{stdout: "Listing...\nalpha/stable 2.0 all [upgradable from: 1.0]\n", code: 100}},
		{"cannot run", fakeReply{err: errors.New("exec: not found"), code: -1}},
		{"killed at the deadline", fakeReply{err: context.DeadlineExceeded, code: -1}},
	}
	for _, tc := range cases {
		t.Run("[AC-003] apt list "+tc.name, func(t *testing.T) {
			replies := aptReplies("")
			replies[aptListCmd] = tc.reply
			c, _ := aptCollector(t, replies)
			info := &models.UpdateInfo{}

			c.collectAPT(context.Background(), info)

			assert.True(t, info.CheckFailed, "a failed check says so")
			assert.Equal(t, 0, info.PendingUpdates)
			assert.Empty(t, info.Updates, "output of a failed command is not read")
		})
	}

	t.Run("[AC-003] a good check is not failed, and an empty list is a real zero", func(t *testing.T) {
		c, _ := aptCollector(t, aptReplies("Listing...\n"))
		info := &models.UpdateInfo{}
		c.collectAPT(context.Background(), info)
		assert.False(t, info.CheckFailed)
		assert.Equal(t, 0, info.PendingUpdates)
	})

	t.Run("[AC-003] check_failed stays out of the JSON unless set", func(t *testing.T) {
		raw, err := json.Marshal(&models.UpdateInfo{})
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "check_failed")
		raw, err = json.Marshal(&models.UpdateInfo{CheckFailed: true})
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"check_failed":true`)
	})
}

func TestCollectAPT_PD_AC003_RunsTheSameCommandInTheCLocale(t *testing.T) {
	c, fake := aptCollector(t, aptReplies("Listing...\n"))
	c.collectAPT(context.Background(), &models.UpdateInfo{})

	assert.Equal(t, 1, countOf(fake.calls, aptListCmd), "exactly one apt command per cycle, as before")
	for _, call := range fake.calls {
		assert.False(t, strings.HasPrefix(call, "apt-get"), "no apt-get call: %q", call)
		assert.NotContains(t, call, "sudo", "the collector never needs root")
	}
	assert.Equal(t, []string{"LC_ALL=C"}, fake.envs[aptListCmd], "the listing is read in the C locale")
}

func countOf(calls []string, want string) int {
	n := 0
	for _, c := range calls {
		if c == want {
			n++
		}
	}
	return n
}

func TestCollectDNF_PD_AC003_OnlyExitZeroOrOneHundredIsACheck(t *testing.T) {
	const listing = "bash.x86_64   5.2.26-1.fc40   updates\ncurl.x86_64   8.9.1-1.fc40   updates-security\n"
	const security = "curl.x86_64   8.9.1-1.fc40   updates-security\n"
	now := hours(7)
	build := func(check, sec fakeReply) (*models.UpdateInfo, *UpdatesCollector) {
		fake := newFakeCommands(t, map[string]fakeReply{rpmCmd: {stdout: "bash\ncurl\n"}, dnfCheckCmd: check, dnfSecCmd: sec})
		c := &UpdatesCollector{
			runOut:   fake.run,
			listsNow: func() time.Time { return now },
			exitRun:  func(context.Context, string, ...string) (int, error) { return 0, nil },
		}
		info := &models.UpdateInfo{}
		c.collectDNF(context.Background(), info)
		return info, c
	}

	t.Run("[AC-003] exit 100 lists the updates and stamps the check time", func(t *testing.T) {
		info, _ := build(fakeReply{stdout: listing, code: 100}, fakeReply{stdout: security, code: 100})
		assert.False(t, info.CheckFailed)
		require.NotNil(t, info.LastCheckTime, "a check that exited 100 has a time")
		assert.Equal(t, now.UTC(), *info.LastCheckTime)
		require.Len(t, info.Updates, 2)
		assert.Equal(t, models.SecurityNo, info.Updates[0].Security)
		assert.Equal(t, models.SecurityYes, info.Updates[1].Security)
		assert.True(t, info.Updates[1].IsSecurity)
		assert.Equal(t, "updates-security", info.Updates[1].Source, "the repository is the source")
		assert.Equal(t, 1, info.PendingSecurityCount)
	})

	t.Run("[AC-003] exit 0 is a real zero with a check time", func(t *testing.T) {
		info, _ := build(fakeReply{code: 0}, fakeReply{code: 0})
		assert.False(t, info.CheckFailed)
		assert.Equal(t, 0, info.PendingUpdates)
		require.NotNil(t, info.LastCheckTime)
	})

	t.Run("[AC-003] exit 1 is a failed check with no time and no rows", func(t *testing.T) {
		info, _ := build(fakeReply{stdout: "Error: something\n", code: 1}, fakeReply{code: 0})
		assert.True(t, info.CheckFailed, "dnf exit 1 is check_failed, not zero updates")
		assert.Nil(t, info.LastCheckTime, "a failed check has no check time")
		assert.Empty(t, info.Updates)
		assert.Equal(t, 0, info.PendingUpdates)
	})

	t.Run("[AC-003] dnf that cannot run is a failed check", func(t *testing.T) {
		info, _ := build(fakeReply{err: errors.New("not found"), code: -1}, fakeReply{err: errors.New("not found"), code: -1})
		assert.True(t, info.CheckFailed)
		assert.Nil(t, info.LastCheckTime)
	})

	t.Run("[AC-003] a failed security query leaves security not known and fails the check", func(t *testing.T) {
		info, _ := build(fakeReply{stdout: listing, code: 100}, fakeReply{code: 1})
		assert.True(t, info.CheckFailed)
		require.Len(t, info.Updates, 2)
		assert.Empty(t, info.Updates[0].Security, "not known, never \"no\"")
		assert.Empty(t, info.Updates[1].Security)
	})
}

func TestApplyListsFreshness_PD_AC004_LastCheckTimeIsTheTimeFreshnessUsed(t *testing.T) {
	t.Run("[AC-004] fresh lists 60 days old report that old time next to fresh", func(t *testing.T) {
		root := aptTree(t)
		old := hours(0).Add(-60 * 24 * time.Hour)
		setMTime(t, filepath.Join(root, aptListsRel), old)
		for _, rel := range []string{"etc/apt/sources.list", "etc/apt/sources.list.d/debian.sources", "etc/apt/preferences.d/omvextras.pref"} {
			setMTime(t, filepath.Join(root, rel), old.Add(-time.Hour))
		}
		c := &UpdatesCollector{aptRoot: root, listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}

		c.applyListsFreshness(info)

		assert.Equal(t, models.ListsFresh, info.ListsFreshness, "the old lists still match the configuration")
		require.NotNil(t, info.LastCheckTime)
		assert.True(t, info.LastCheckTime.Equal(old), "last_check_time = %v, want the 60-day-old refresh %v", info.LastCheckTime, old)
		assert.Equal(t, time.UTC, info.LastCheckTime.Location(), "the time is sent in UTC")
	})

	t.Run("[AC-004] the later of the lists directory and the success stamp", func(t *testing.T) {
		root := aptTree(t)
		stamp := filepath.Join(root, aptStampRel)
		writeTestFile(t, stamp, "")
		setMTime(t, stamp, hours(2))
		c := &UpdatesCollector{aptRoot: root, listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}

		c.applyListsFreshness(info)

		require.NotNil(t, info.LastCheckTime)
		assert.True(t, info.LastCheckTime.Equal(hours(2)), "got %v, want the stamp time %v", info.LastCheckTime, hours(2))
	})

	t.Run("[AC-004] it equals what the freshness decision used", func(t *testing.T) {
		root := aptTree(t)
		_, _, used := listsAssess(root, hours(3), time.Now().Add(freshnessDeadline))
		c := &UpdatesCollector{aptRoot: root, listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}
		c.applyListsFreshness(info)
		require.NotNil(t, info.LastCheckTime)
		assert.True(t, info.LastCheckTime.Equal(used))
	})

	t.Run("[AC-004] an unreadable lists directory reports no time", func(t *testing.T) {
		c := &UpdatesCollector{aptRoot: t.TempDir(), listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}
		c.applyListsFreshness(info)
		assert.Equal(t, models.ListsStale, info.ListsFreshness)
		assert.Nil(t, info.LastCheckTime, "no lists directory means no known check time")
	})
}

func TestCollectAPT_PD_AC074_ProxmoxPlatformFromTheSelectionsAlreadyRead(t *testing.T) {
	cases := []struct {
		name, selections, want string
	}{
		{"pve-manager installed", "bash\t\t\tinstall\npve-manager\t\t\tinstall\n", models.PlatformProxmoxVE},
		{"pve-manager removed", "bash\t\t\tinstall\npve-manager\t\t\tdeinstall\n", ""},
		{"similar name", "pve-manager-extra\t\t\tinstall\nproxmox-ve\t\t\tinstall\n", ""},
		{"plain Debian", "bash\t\t\tinstall\n", ""},
	}
	for _, tc := range cases {
		t.Run("[AC-074] "+tc.name, func(t *testing.T) {
			replies := aptReplies("Listing...\n")
			replies[dpkgSelectCmd] = fakeReply{stdout: tc.selections}
			c, fake := aptCollector(t, replies)
			info := &models.UpdateInfo{}

			c.collectAPT(context.Background(), info)

			assert.Equal(t, tc.want, info.Platform)
			assert.Equal(t, 1, countOf(fake.calls, dpkgSelectCmd), "the package list is read once, no extra command")
		})
	}

	t.Run("[AC-074] unreadable selections give no platform", func(t *testing.T) {
		replies := aptReplies("Listing...\n")
		replies[dpkgSelectCmd] = fakeReply{stdout: "pve-manager\t\t\tinstall\n", code: 1}
		c, _ := aptCollector(t, replies)
		info := &models.UpdateInfo{}
		c.collectAPT(context.Background(), info)
		assert.Empty(t, info.Platform)
	})
}

func TestCollect_PD_AC011_AgentAppliesTheIngestLimits(t *testing.T) {
	var listing strings.Builder
	listing.WriteString("Listing...\n")
	hugeName := strings.Repeat("n", 10000)
	hugeVer := strings.Repeat("9", 10000)
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&listing, "%s%d/%s-security %s%d amd64 [upgradable from: %s]\n", hugeName, i, "bookworm", hugeVer, i, hugeVer)
	}
	info := &models.UpdateInfo{}
	parseAptUpgradable(listing.String(), info)
	require.Equal(t, 5000, info.PendingUpdates, "precondition: the parser saw every row")
	require.Equal(t, 5000, info.PendingSecurityCount)

	info.LimitReported()

	assert.Len(t, info.Updates, models.MaxUpdateRows, "at most 1,000 rows are sent")
	assert.Equal(t, 5000, info.PendingUpdates, "the reported total survives the cut")
	assert.Equal(t, 5000, info.PendingSecurityCount, "the security total was counted before the cut")
	for _, row := range info.Updates {
		assert.LessOrEqual(t, len([]rune(row.Name)), models.MaxUpdateTextRunes)
		assert.LessOrEqual(t, len([]rune(row.CurrentVer)), models.MaxUpdateTextRunes)
		assert.LessOrEqual(t, len([]rune(row.NewVer)), models.MaxUpdateTextRunes)
		assert.LessOrEqual(t, len([]rune(row.Source)), models.MaxUpdateTextRunes)
	}
}

func TestCollect_PD_AC011_TheCutKeepsSecurityRows(t *testing.T) {
	rows := func(n int) *models.UpdateInfo {
		info := &models.UpdateInfo{PendingUpdates: n}
		for i := 0; i < n; i++ {
			info.Updates = append(info.Updates, models.PendingUpdate{Name: fmt.Sprintf("p%04d", i), NewVer: "1", IsSecurity: i%100 == 99})
		}
		return info
	}

	long := rows(models.MaxUpdateRows + 500)
	keepSecurityRows(long)
	long.LimitReported()
	require.Len(t, long.Updates, models.MaxUpdateRows)
	for i, want := range []string{"p0099", "p0199", "p0299"} {
		assert.Equal(t, want, long.Updates[i].Name, "security rows come first, in their order")
	}
	kept := 0
	for _, row := range long.Updates {
		if row.IsSecurity {
			kept++
		}
	}
	assert.Equal(t, 15, kept, "every security row is sent, those past row 1,000 too")
	assert.Equal(t, "p0000", long.Updates[15].Name, "the other rows keep their order")

	short := rows(models.MaxUpdateRows)
	keepSecurityRows(short)
	assert.Equal(t, rows(models.MaxUpdateRows).Updates, short.Updates, "a list within the limit is not reordered")
}

// The size the new fields add to one report, measured on realistic rows (ADD
// section 11 estimates about 90 bytes per pending package).
func TestParseAptUpgradable_PD_AC011_AddedBytesPerRowAreMeasuredAndBounded(t *testing.T) {
	var listing strings.Builder
	listing.WriteString("Listing...\n")
	for i := 0; i < 200; i++ {
		switch i % 3 {
		case 0:
			fmt.Fprintf(&listing, "libapache2-mod-php8.4-%d/stable-security 2.4.%d-1~deb13u1 amd64 [upgradable from: 2.4.%d-1~deb13u1]\n", i, i+1, i)
		case 1:
			fmt.Fprintf(&listing, "uuid-runtime-%d/stable,stable-security 2.41.%d-0+deb13u1 amd64 [upgradable from: 2.41.%d-0+deb13u1]\n", i, i+1, i)
		default:
			fmt.Fprintf(&listing, "containerd-io-%d/trixie 2.4.%d-1~debian.13~trixie amd64 [upgradable from: 2.4.%d-1~debian.13~trixie]\n", i, i+1, i)
		}
	}
	info := &models.UpdateInfo{}
	parseAptUpgradable(listing.String(), info)
	require.Len(t, info.Updates, 200)

	// The old agent's rows: new version only.
	old := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 200, PendingSecurityCount: info.PendingSecurityCount}
	for _, row := range info.Updates {
		old.Updates = append(old.Updates, models.PendingUpdate{Name: row.Name, NewVer: row.NewVer})
	}
	current := &models.UpdateInfo{PackageManager: "apt", PendingUpdates: 200, PendingSecurityCount: info.PendingSecurityCount, Updates: info.Updates}

	oldRaw, err := json.Marshal(old)
	require.NoError(t, err)
	newRaw, err := json.Marshal(current)
	require.NoError(t, err)
	perRow := float64(len(newRaw)-len(oldRaw)) / 200
	t.Logf("200 pending packages: %d bytes before, %d after, %.1f bytes more per package, %d bytes more per report",
		len(oldRaw), len(newRaw), perRow, len(newRaw)-len(oldRaw))
	assert.LessOrEqual(t, perRow, 130.0, "the ADD estimates about 90 bytes more per package")
}
