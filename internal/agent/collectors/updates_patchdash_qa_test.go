package collectors

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer. PATCH-DASH-001 slice 3.
//
// The three fixtures below were recorded by QA with `LC_ALL=C apt list
// --upgradable` in debian:bookworm-slim (apt 2.6.2), debian:trixie-slim (apt
// 3.0.4) and ubuntu:24.04 (apt 2.8.4) against local file: archives. Beyond the
// developer's fixtures they hold a package on hold, a foreign-architecture
// package, a package offered by two archives, a package with `security` only in
// its name, and a suite-less archive. The Ubuntu file also has real
// "noble-updates,noble-security" and "noble-security" rows.

var qaAptFixtures = []struct{ apt, file string }{
	{"apt 2.6.2 Debian 12", "apt_list_upgradable_qa_apt2.6.2.txt"},
	{"apt 3.0.4 Debian 13", "apt_list_upgradable_qa_apt3.0.4.txt"},
	{"apt 2.8.4 Ubuntu 24.04", "apt_list_upgradable_qa_ubuntu24.04.txt"},
}

func qaRowsByName(info *models.UpdateInfo) map[string]models.PendingUpdate {
	rows := map[string]models.PendingUpdate{}
	for _, row := range info.Updates {
		rows[row.Name] = row
	}
	return rows
}

// Covers AC-001, AC-002
func TestParseAptUpgradable_PD_AC001_QA_RealAptOutputWithHoldForeignLocalAndTwoArchives(t *testing.T) {
	for _, fx := range qaAptFixtures {
		t.Run("[AC-001] "+fx.apt, func(t *testing.T) {
			info := &models.UpdateInfo{}
			parseAptUpgradable(readAptFixture(t, fx.file), info)
			rows := qaRowsByName(info)
			require.Equal(t, len(info.Updates), info.PendingUpdates, "every row is counted once")

			plain := rows["plain"]
			assert.Equal(t, models.PendingUpdate{Name: "plain", CurrentVer: "1.0", NewVer: "2.0", Source: "stable", Security: models.SecurityNo}, plain)

			twice := rows["twosrc"]
			assert.Equal(t, "stable,stable-security", twice.Source, "one version in two archives is one row with both suites")
			assert.Equal(t, models.SecurityYes, twice.Security)
			assert.True(t, twice.IsSecurity)

			only := rows["sec-only"]
			assert.Equal(t, "stable-security", only.Source)
			assert.True(t, only.IsSecurity)

			named := rows["name-security"]
			assert.Equal(t, models.SecurityNo, named.Security, "-security in the package name is not a security suite")
			assert.False(t, named.IsSecurity)

			held := rows["heldpkg"]
			assert.Equal(t, "2.0", held.NewVer, "apt lists a held package as upgradable, so it is a pending row")

			foreign := rows["foreign"]
			assert.Equal(t, "2.0", foreign.NewVer, "a foreign-architecture row keeps its name without the architecture")
			assert.Equal(t, "stable,stable", foreign.Source, "two sources files offering one suite are reported as printed")
			assert.Equal(t, models.SecurityNo, foreign.Security)

			unk := rows["unk"]
			assert.Empty(t, unk.Source, "suite unknown is not a source")
			assert.Empty(t, unk.Security, "suite unknown is not no")
			assert.False(t, unk.IsSecurity)
			assert.Equal(t, "1.0", unk.CurrentVer)

			assert.Contains(t, rows, "g++")
			assert.Contains(t, rows, "libfoo++1")
			assert.NotContains(t, rows, "local-only", "a package no archive offers is not upgradable")
			assert.NotContains(t, rows, "Listing...")
		})
	}

	t.Run("[AC-001] Ubuntu security pockets count, updates-only pockets do not", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable(readAptFixture(t, "apt_list_upgradable_qa_ubuntu24.04.txt"), info)
		want := 0
		for _, row := range info.Updates {
			if strings.Contains(row.Source, "noble-security") || strings.Contains(row.Source, "stable-security") {
				want++
			}
		}
		assert.Equal(t, want, info.PendingSecurityCount)
		assert.Greater(t, info.PendingSecurityCount, 3, "the recorded image has real noble-security rows")
		rows := qaRowsByName(info)
		assert.Equal(t, models.SecurityYes, rows["libssl3t64"].Security)
		assert.Equal(t, "noble-updates,noble-security", rows["libssl3t64"].Source)
		assert.Equal(t, models.SecurityYes, rows["tar"].Security)
	})
}

// Covers AC-002, AC-054
func TestParseAptUpgradable_PD_AC054_QA_HostileAndBrokenOutput(t *testing.T) {
	t.Run("[AC-002] empty output with exit 0 is a check with zero rows", func(t *testing.T) {
		c, _ := aptCollector(t, aptReplies(""))
		info := &models.UpdateInfo{}
		c.collectAPT(context.Background(), info)
		assert.False(t, info.CheckFailed, "documented: apt prints Listing... first, so an empty stdout with exit 0 is not told apart from a clean zero")
		assert.Equal(t, 0, info.PendingUpdates)
	})

	t.Run("[AC-002] the last row without a final newline is still read", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\nalpha/stable-security 2.0 amd64 [upgradable from: 1.0]\nbeta/stable 3.0 amd64 [upgradable from: 2.0]", info)
		require.Len(t, info.Updates, 2)
		assert.Equal(t, "beta", info.Updates[1].Name)
		assert.Equal(t, "2.0", info.Updates[1].CurrentVer)
		assert.Equal(t, 1, info.PendingSecurityCount)
	})

	t.Run("[AC-002] Windows line ends do not leak into the last field", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\r\nalpha/stable 2.0 amd64 [upgradable from: 1.0]\r\n", info)
		require.Len(t, info.Updates, 1)
		assert.Equal(t, "1.0", info.Updates[0].CurrentVer)
		assert.Equal(t, "stable", info.Updates[0].Source)
	})

	t.Run("[AC-002] an empty installed version or an unclosed bracket reads as not known", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("a/stable 2.0 amd64 [upgradable from: ]\nb/stable 2.0 amd64 [upgradable from: 1.0\nc/stable 2.0 amd64\n", info)
		require.Len(t, info.Updates, 3)
		for _, row := range info.Updates {
			assert.Empty(t, row.CurrentVer, row.Name)
		}
	})

	t.Run("[AC-054] invalid UTF-8, bidi, NUL and control text never reach the encoded report", func(t *testing.T) {
		text := "Listing...\n" +
			"ev\xffil‮name\x00/stable‮ 2.0\x1b[31m amd64 [upgradable from: 1.\x80\x810]\n"
		info := &models.UpdateInfo{}
		parseAptUpgradable(text, info)
		info.LimitReported()
		require.Len(t, info.Updates, 1)
		raw, err := json.Marshal(info)
		require.NoError(t, err)
		assert.True(t, utf8.Valid(raw))
		assert.NotContains(t, string(raw), "\\ufffd", "invalid bytes are removed, not replaced")
		assert.NotContains(t, string(raw), "\\u202e")
		assert.NotContains(t, string(raw), "\\u0000")
		assert.NotContains(t, string(raw), "\\u001b")
		assert.Equal(t, "evilname", info.Updates[0].Name)
	})

	t.Run("[AC-054] markup in package text stays text and is only length limited", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\n<img/src=x/onerror=alert(1)>/stable 2.0 amd64 [upgradable from: 1.0]\n", info)
		info.LimitReported()
		require.Len(t, info.Updates, 1, "a name with a slash is cut at the first slash; the rest is the suite")
		assert.Equal(t, "<img", info.Updates[0].Name)
	})

	t.Run("[AC-011] a ten megabyte line is cut to the limits, and costs one row", func(t *testing.T) {
		huge := strings.Repeat("x", 10<<20)
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\n"+huge+"/"+huge+" "+huge+" amd64 [upgradable from: "+huge+"]\n", info)
		require.Len(t, info.Updates, 1)
		info.LimitReported()
		row := info.Updates[0]
		assert.Len(t, []rune(row.Name), models.MaxUpdateTextRunes)
		assert.Len(t, []rune(row.NewVer), models.MaxUpdateTextRunes)
		assert.Len(t, []rune(row.Source), models.MaxUpdateTextRunes)
		assert.Len(t, []rune(row.CurrentVer), models.MaxUpdateTextRunes)
	})

	t.Run("[AC-002] a line with a name but no version is not a row", func(t *testing.T) {
		info := &models.UpdateInfo{}
		parseAptUpgradable("Listing...\nonlyname/stable\n/stable 2.0 amd64\n", info)
		assert.Empty(t, info.Updates)
		assert.Equal(t, 0, info.PendingUpdates)
	})
}

// Covers AC-004
func TestApplyListsFreshness_PD_AC004_QA_FutureStampAndMissingTree(t *testing.T) {
	t.Run("[AC-004] a stamp in the future is reported as it is, so the server can see it is ahead", func(t *testing.T) {
		root := aptTree(t)
		future := hours(3).Add(30 * 24 * time.Hour)
		setMTime(t, filepath.Join(root, aptListsRel), future)
		c := &UpdatesCollector{aptRoot: root, listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}

		c.applyListsFreshness(info)

		require.NotNil(t, info.LastCheckTime)
		assert.True(t, info.LastCheckTime.Equal(future), "the agent does not clamp; AD-010 U4 makes the server treat a time more than 5 minutes ahead as unknown")
	})

	t.Run("[AC-004] an apt root that is a file reports no time", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "afile")
		writeTestFile(t, file, "x")
		c := &UpdatesCollector{aptRoot: file, listsNow: func() time.Time { return hours(3) }}
		info := &models.UpdateInfo{}

		c.applyListsFreshness(info)

		assert.Nil(t, info.LastCheckTime, "no time that was not read")
	})
}

// Covers AC-003
func TestCollectDNF_PD_AC003_QA_PartialOutputOfAFailedCheckIsKeptWithTheFlag(t *testing.T) {
	const listing = "bash.x86_64   5.2.26-1.fc40   updates\ncurl.x86_64   8.9.1-1.fc40   updates-security\n"
	build := func(check, sec fakeReply) *models.UpdateInfo {
		fake := newFakeCommands(t, map[string]fakeReply{rpmCmd: {stdout: "bash\ncurl\n"}, dnfCheckCmd: check, dnfSecCmd: sec})
		c := &UpdatesCollector{runOut: fake.run, listsNow: func() time.Time { return hours(7) },
			exitRun: func(context.Context, string, ...string) (int, error) { return 0, nil }}
		info := &models.UpdateInfo{}
		c.collectDNF(context.Background(), info)
		return info
	}

	t.Run("[AC-003] exit 1 with usable rows keeps the rows and counts and sets check_failed", func(t *testing.T) {
		info := build(fakeReply{stdout: listing, code: 1}, fakeReply{stdout: "curl.x86_64 8.9.1-1.fc40 updates-security\n", code: 1})
		assert.True(t, info.CheckFailed)
		assert.Nil(t, info.LastCheckTime, "a failed check has no check time")
		assert.Equal(t, 2, info.PendingUpdates)
		assert.Equal(t, 1, info.PendingSecurityCount)
		assert.Len(t, info.Updates, 2)
	})

	t.Run("[AC-003] error text of a failed check is never a package", func(t *testing.T) {
		noise := "Error: something\nError: Failed to\nFailed to synchronize\nhttps://mirror.example/repo 404 gone\nCurl.error 28 x y\n"
		info := build(fakeReply{stdout: noise + listing, code: 1}, fakeReply{stdout: noise, code: 1})
		assert.True(t, info.CheckFailed)
		require.Len(t, info.Updates, 2)
		assert.Equal(t, "bash", info.Updates[0].Name)
		assert.Equal(t, 0, info.PendingSecurityCount)
	})

	t.Run("[AC-003] a failed security query proves yes for what it printed and no for nothing", func(t *testing.T) {
		info := build(fakeReply{stdout: listing, code: 100}, fakeReply{stdout: "curl.x86_64 8.9.1-1.fc40 updates-security\n", code: 1})
		assert.True(t, info.CheckFailed)
		assert.Equal(t, 2, info.PendingUpdates)
		assert.Equal(t, 1, info.PendingSecurityCount)
		require.Len(t, info.Updates, 2)
		assert.Empty(t, info.Updates[0].Security, "not known, never \"no\"")
		assert.Equal(t, models.SecurityYes, info.Updates[1].Security)
	})
}

// Covers AC-011, AC-074. Collect runs the real LookPath and the real release and
// reboot probes, so this test needs a Linux host with apt (CI's ubuntu runner,
// a Debian container). Everywhere else it skips.
func TestCollect_PD_AC011_QA_CollectItselfAppliesTheCutAndTheLimits(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Collect probes the real host package manager")
	}
	if _, err := exec.LookPath("apt"); err != nil {
		t.Skip("apt is not installed")
	}
	var listing strings.Builder
	listing.WriteString("Listing...\n")
	const rows = models.MaxUpdateRows + 500
	for i := 0; i < rows; i++ {
		suite := "stable"
		if i >= rows-3 { // the three security rows come last in apt's order
			suite = "stable-security"
		}
		fmt.Fprintf(&listing, "pkg%04d/%s 2.0 amd64 [upgradable from: 1.0]\n", i, suite)
	}
	replies := aptReplies(listing.String())
	c, _ := aptCollector(t, replies)

	got, err := c.Collect(context.Background())
	require.NoError(t, err)
	info := got.(*models.UpdateInfo)
	if info.PackageManager != "apt" {
		t.Skip("Collect chose " + info.PackageManager)
	}

	require.Len(t, info.Updates, models.MaxUpdateRows, "Collect sends at most 1,000 rows")
	assert.Equal(t, rows, info.PendingUpdates, "the total is counted before the cut")
	assert.Equal(t, 3, info.PendingSecurityCount)
	for i := 0; i < 3; i++ {
		assert.True(t, info.Updates[i].IsSecurity, "security rows are first at the cut (row %d)", i)
	}
}

// Covers AC-001
func TestParseAptUpgradable_PD_AC001_QA_AnySecuritySuiteInAnyPositionIsSecurity(t *testing.T) {
	cases := map[string]struct {
		suites   string
		security string
	}{
		"security first":           {"stable-security,stable", models.SecurityYes},
		"security last":            {"stable,stable-security", models.SecurityYes},
		"security in the middle":   {"a,b-security,c", models.SecurityYes},
		"security next to unknown": {"unknown,stable-security", models.SecurityYes},
		"security first, unknown":  {"stable-security,unknown", models.SecurityYes},
		"no security":              {"stable,stable-updates", models.SecurityNo},
		"suite only contains it":   {"security-stable", models.SecurityNo},
		"suite not ending in it":   {"stable-security-backports", models.SecurityNo},
	}
	for name, tc := range cases {
		t.Run("[AC-001] "+name, func(t *testing.T) {
			info := &models.UpdateInfo{}
			parseAptUpgradable("pkg/"+tc.suites+" 2.0 amd64 [upgradable from: 1.0]\n", info)
			require.Len(t, info.Updates, 1)
			assert.Equal(t, tc.security, info.Updates[0].Security)
			assert.Equal(t, tc.security == models.SecurityYes, info.Updates[0].IsSecurity)
			assert.Equal(t, tc.suites, info.Updates[0].Source)
		})
	}
}
