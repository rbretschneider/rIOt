package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PATCH-DASH-001 slice 3: the optional report fields and the AD-011 limits.

// legacyUpdateInfo is the shape an older server decodes into: none of the new
// fields exist in it.
type legacyUpdateInfo struct {
	PackageManager string `json:"package_manager"`
	PendingUpdates int    `json:"pending_updates"`
	Updates        []struct {
		Name       string `json:"name"`
		CurrentVer string `json:"current_ver"`
		NewVer     string `json:"new_ver"`
		IsSecurity bool   `json:"is_security"`
	} `json:"updates"`
}

func TestUpdateInfo_PD_AC010_NewFieldsAreOptionalBothWays(t *testing.T) {
	t.Run("[AC-010] a report without the new fields encodes without their keys", func(t *testing.T) {
		raw, err := json.Marshal(&UpdateInfo{
			PackageManager: "apt", PendingUpdates: 1,
			Updates: []PendingUpdate{{Name: "curl", NewVer: "2", IsSecurity: true}},
		})
		require.NoError(t, err)
		for _, key := range []string{"source", "security", "check_failed", "platform", "patch_actions"} {
			assert.NotContains(t, string(raw), `"`+key+`"`, "key %q must be absent when not set", key)
		}
		assert.Contains(t, string(raw), `"current_ver":""`, "current_ver keeps its old shape")
	})

	t.Run("[AC-010] an old agent's report decodes with the new fields absent", func(t *testing.T) {
		var info UpdateInfo
		require.NoError(t, json.Unmarshal([]byte(`{"package_manager":"apt","pending_updates":30,"pending_security_count":7,"updates":[{"name":"a","current_ver":"","new_ver":"2","is_security":false}]}`), &info))
		assert.Nil(t, info.PatchActions, "absent patch_actions means an old agent")
		assert.False(t, info.CheckFailed)
		assert.Empty(t, info.Platform)
		assert.Nil(t, info.LastCheckTime)
		assert.Empty(t, info.Updates[0].Source)
		assert.Empty(t, info.Updates[0].Security)
	})

	t.Run("[AC-010] an old server ignores every new field", func(t *testing.T) {
		now := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
		raw, err := json.Marshal(&UpdateInfo{
			PackageManager: "apt", PendingUpdates: 1, LastCheckTime: &now, CheckFailed: true, Platform: PlatformProxmoxVE,
			PatchActions: NewPatchActionList(PatchActionCheck),
			Updates:      []PendingUpdate{{Name: "curl", CurrentVer: "1", NewVer: "2", IsSecurity: true, Source: "stable-security", Security: SecurityYes}},
		})
		require.NoError(t, err)

		var old legacyUpdateInfo
		require.NoError(t, json.Unmarshal(raw, &old), "unknown keys must not fail an older decoder")
		require.Len(t, old.Updates, 1)
		assert.Equal(t, "curl", old.Updates[0].Name)
		assert.Equal(t, "1", old.Updates[0].CurrentVer)
		assert.True(t, old.Updates[0].IsSecurity, "is_security stays for older servers")
	})
}

func TestPatchActionList_PD_AC052_AbsentEmptyAndListedStayDistinct(t *testing.T) {
	t.Run("[AC-052] an empty list is sent as [] and survives a round trip", func(t *testing.T) {
		raw, err := json.Marshal(&UpdateInfo{PatchActions: NewPatchActionList()})
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"patch_actions":[]`, "an old helper must read as [], not as an old agent")

		var back UpdateInfo
		require.NoError(t, json.Unmarshal(raw, &back))
		require.NotNil(t, back.PatchActions, "[] decodes to a present, empty list")
		assert.Empty(t, *back.PatchActions)
	})

	t.Run("[AC-052] a nil list inside a pointer is still sent as []", func(t *testing.T) {
		var nilList PatchActionList
		raw, err := json.Marshal(&UpdateInfo{PatchActions: &nilList})
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"patch_actions":[]`)
	})

	t.Run("[AC-052] known actions are kept in order", func(t *testing.T) {
		var info UpdateInfo
		require.NoError(t, json.Unmarshal([]byte(`{"patch_actions":["check","selected"]}`), &info))
		require.NotNil(t, info.PatchActions)
		assert.Equal(t, PatchActionList{"check", "selected"}, *info.PatchActions)
	})

	t.Run("[AC-052] null and a missing key both mean an old agent", func(t *testing.T) {
		var info UpdateInfo
		require.NoError(t, json.Unmarshal([]byte(`{"patch_actions":null}`), &info))
		assert.Nil(t, info.PatchActions)
	})
}

func TestPatchActionList_PD_AC052_HostileInputNeverFailsTheDecode(t *testing.T) {
	cases := map[string]string{
		"a string":         `"check"`,
		"a number":         `5`,
		"an object":        `{"check":true}`,
		"mixed types":      `["check",1,null,{"x":1},["selected"]]`,
		"unknown values":   `["format_disk","check","CHECK"]`,
		"many duplicates":  `["check","check","check","check","check","check","check","check","check","check"]`,
		"past the 8 limit": `["check","security_only","selected","check","security_only","selected","check","security_only","selected"]`,
	}
	for name, payload := range cases {
		t.Run("[AC-052] "+name, func(t *testing.T) {
			var info UpdateInfo
			require.NoError(t, json.Unmarshal([]byte(`{"patch_actions":`+payload+`}`), &info), "the ingest must not be rejected")
			require.NotNil(t, info.PatchActions, "a present key stays present")
			assert.LessOrEqual(t, len(*info.PatchActions), MaxPatchActions)
			for _, a := range *info.PatchActions {
				assert.Contains(t, []string{"check", "security_only", "selected"}, a)
			}
		})
	}

	t.Run("[AC-052] only the known actions of a mixed list survive", func(t *testing.T) {
		var info UpdateInfo
		require.NoError(t, json.Unmarshal([]byte(`{"patch_actions":["format_disk","check","check","CHECK",3]}`), &info))
		assert.Equal(t, PatchActionList{"check"}, *info.PatchActions)
	})
}

func TestCleanUpdateText_PD_AC054_RemovesControlAndBidirectionalCharacters(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain text is unchanged", "libc6-dev", "libc6-dev"},
		{"names with plus and tilde are unchanged", "g++ 2:1.0~rc1+dfsg", "g++ 2:1.0~rc1+dfsg"},
		{"control characters", "a\x00b\x07c\x1bd\te\nf\x7fg", "abcdefg"},
		{"right-to-left override", "pack\u202eage", "package"},
		{"isolates", "a\u2066b\u2069c", "abc"},
		{"direction marks", "a\u200eb\u200fc\u061cd", "abcd"},
		{"zero width characters", "ba\u200bsh\ufeff", "bash"},
		{"line and paragraph separators", "a\u2028b\u2029c", "abc"},
		{"markup is kept, it is rendered as text", "<b>x</b>", "<b>x</b>"},
		{"invalid UTF-8 is dropped", "a\xffb\xc3", "ab"},
		{"empty stays empty", "", ""},
	}
	for _, tc := range cases {
		t.Run("[AC-054] "+tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, CleanUpdateText(tc.in))
		})
	}
}

func TestCleanUpdateText_PD_AC011_CutsToOneHundredTwentyEightCharacters(t *testing.T) {
	t.Run("[AC-011] exactly 128 characters are kept whole", func(t *testing.T) {
		in := strings.Repeat("a", 128)
		assert.Equal(t, in, CleanUpdateText(in))
	})
	t.Run("[AC-011] 129 characters are cut to 128", func(t *testing.T) {
		assert.Equal(t, strings.Repeat("a", 128), CleanUpdateText(strings.Repeat("a", 129)))
	})
	t.Run("[AC-011] the cut counts characters and never splits one", func(t *testing.T) {
		got := CleanUpdateText(strings.Repeat("\u00e9", 200))
		assert.Equal(t, 128, len([]rune(got)))
		assert.True(t, strings.HasSuffix(got, "\u00e9"), "the last character is whole")
	})
	t.Run("[AC-011] removed characters do not use up the limit", func(t *testing.T) {
		got := CleanUpdateText(strings.Repeat("\u202e", 500) + strings.Repeat("b", 200))
		assert.Equal(t, strings.Repeat("b", 128), got)
	})
}

func TestLimitReported_PD_AC011_RowsTotalAndText(t *testing.T) {
	rows := func(n int) []PendingUpdate {
		out := make([]PendingUpdate, n)
		for i := range out {
			out[i] = PendingUpdate{Name: "pkg", NewVer: "2"}
		}
		return out
	}

	t.Run("[AC-011] 1,001 rows are cut to 1,000 and the total is kept", func(t *testing.T) {
		info := &UpdateInfo{PendingUpdates: 5000, Updates: rows(1001)}
		info.LimitReported()
		assert.Len(t, info.Updates, MaxUpdateRows)
		assert.Equal(t, 5000, info.PendingUpdates)
	})

	t.Run("[AC-011] exactly 1,000 rows are kept", func(t *testing.T) {
		info := &UpdateInfo{PendingUpdates: 1000, Updates: rows(1000)}
		info.LimitReported()
		assert.Len(t, info.Updates, 1000)
	})

	t.Run("[AC-011] the total is raised to the rows sent", func(t *testing.T) {
		info := &UpdateInfo{PendingUpdates: 3, Updates: rows(7)}
		info.LimitReported()
		assert.Equal(t, 7, info.PendingUpdates)
	})

	t.Run("[AC-011] the total is limited to 0 to 1,000,000", func(t *testing.T) {
		high := &UpdateInfo{PendingUpdates: 5_000_000}
		high.LimitReported()
		assert.Equal(t, MaxPendingUpdatesTotal, high.PendingUpdates)
		low := &UpdateInfo{PendingUpdates: -4}
		low.LimitReported()
		assert.Equal(t, 0, low.PendingUpdates)
	})

	t.Run("[AC-011] 5,000 rows of 10,000-character text end at 128 characters", func(t *testing.T) {
		big := strings.Repeat("x", 10000)
		in := make([]PendingUpdate, 5000)
		for i := range in {
			in[i] = PendingUpdate{Name: big, CurrentVer: big, NewVer: big, Source: big, Security: SecurityYes}
		}
		info := &UpdateInfo{PendingUpdates: 5000, Updates: in}
		info.LimitReported()
		require.Len(t, info.Updates, MaxUpdateRows)
		assert.Equal(t, 5000, info.PendingUpdates)
		for _, r := range info.Updates {
			assert.Len(t, r.Name, 128)
			assert.Len(t, r.CurrentVer, 128)
			assert.Len(t, r.NewVer, 128)
			assert.Len(t, r.Source, 128)
		}
	})

	t.Run("[AC-054] a row whose name is nothing but control characters is dropped", func(t *testing.T) {
		info := &UpdateInfo{PendingUpdates: 2, Updates: []PendingUpdate{{Name: "\u202e\x00"}, {Name: "ok", NewVer: "1"}}}
		info.LimitReported()
		require.Len(t, info.Updates, 1)
		assert.Equal(t, "ok", info.Updates[0].Name)
		assert.Equal(t, 2, info.PendingUpdates, "the dropped row is still in the reported total")
	})

	t.Run("[AC-011] a security value other than yes or no is not known", func(t *testing.T) {
		info := &UpdateInfo{Updates: []PendingUpdate{{Name: "a", Security: "YES"}, {Name: "b", Security: "no"}, {Name: "c", Security: "yes"}}}
		info.LimitReported()
		assert.Equal(t, []string{"", "no", "yes"}, []string{info.Updates[0].Security, info.Updates[1].Security, info.Updates[2].Security})
	})

	t.Run("[AC-011] a nil report is left alone", func(t *testing.T) {
		var info *UpdateInfo
		assert.NotPanics(t, func() { info.LimitReported() })
	})
}

func TestLimitReported_PD_AC011_HeldListsPlatformAndActions(t *testing.T) {
	t.Run("[AC-011] held lists keep 1,000 names of 128 characters", func(t *testing.T) {
		names := make([]string, 1500)
		for i := range names {
			names[i] = strings.Repeat("h", 300)
		}
		info := &UpdateInfo{HeldPackages: names, OtherHolds: &OtherHolds{Status: FactStatusOK, Packages: names, Total: 1500}}
		info.LimitReported()
		assert.Len(t, info.HeldPackages, MaxHeldNames)
		assert.Len(t, info.OtherHolds.Packages, MaxHeldNames)
		assert.Len(t, info.OtherHolds.Packages[0], 128)
		assert.Equal(t, 1500, info.OtherHolds.Total, "the uncapped count stays")
	})

	t.Run("[AC-054] held names are cleaned and empty ones dropped", func(t *testing.T) {
		info := &UpdateInfo{HeldPackages: []string{"a\u202eb", "\x00", "c"}}
		info.LimitReported()
		assert.Equal(t, []string{"ab", "c"}, info.HeldPackages)
	})

	t.Run("[AC-074] only the known platform is kept", func(t *testing.T) {
		known := &UpdateInfo{Platform: PlatformProxmoxVE}
		known.LimitReported()
		assert.Equal(t, PlatformProxmoxVE, known.Platform)
		other := &UpdateInfo{Platform: "truenas"}
		other.LimitReported()
		assert.Empty(t, other.Platform)
	})

	t.Run("[AC-052] patch actions are reduced to known values and stay present", func(t *testing.T) {
		list := PatchActionList{"check", "rm_rf", "check"}
		info := &UpdateInfo{PatchActions: &list}
		info.LimitReported()
		require.NotNil(t, info.PatchActions)
		assert.Equal(t, PatchActionList{"check"}, *info.PatchActions)
	})

	t.Run("[AC-052] absent patch actions stay absent", func(t *testing.T) {
		info := &UpdateInfo{}
		info.LimitReported()
		assert.Nil(t, info.PatchActions)
	})
}

// AC-011 and NFR-005 (telemetry bound): the added size per report. ADD section
// 11 states 650 bytes per row at the limits, so 650 KB for 1,000 rows, and 256 KB
// for the held lists.
func TestUpdateInfo_PD_AC011_EncodedSizeStaysWithinTheStatedBound(t *testing.T) {
	encoded := func(info *UpdateInfo) int {
		raw, err := json.Marshal(info)
		require.NoError(t, err)
		return len(raw)
	}

	t.Run("[AC-011] 1,000 rows of 128-character text are at most 700 KB", func(t *testing.T) {
		word := strings.Repeat("a", 128)
		in := make([]PendingUpdate, 5000)
		for i := range in {
			in[i] = PendingUpdate{Name: word, CurrentVer: word, NewVer: word, Source: word, Security: SecurityYes, IsSecurity: true, Class: "kernel"}
		}
		info := &UpdateInfo{PendingUpdates: 5000, Updates: in}
		info.LimitReported()
		size := encoded(info)
		t.Logf("1,000 rows at the limits: %d bytes (%d per row)", size, size/MaxUpdateRows)
		assert.LessOrEqual(t, size, 700*1000, "the stated bound is about 650 bytes a row")
	})

	t.Run("[AC-011] the worst escaping, text that JSON writes in six bytes, stays under 3.3 MB", func(t *testing.T) {
		word := strings.Repeat("<", 128) // encoding/json writes each as <
		in := make([]PendingUpdate, 5000)
		for i := range in {
			in[i] = PendingUpdate{Name: word, CurrentVer: word, NewVer: word, Source: word, Security: SecurityYes, IsSecurity: true, Class: "kernel"}
		}
		info := &UpdateInfo{PendingUpdates: 5000, Updates: in}
		info.LimitReported()
		size := encoded(info)
		t.Logf("1,000 rows of escaped text: %d bytes", size)
		assert.LessOrEqual(t, size, 3_300_000)
		assert.Less(t, size, 6<<20, "the agent's 6 MiB body guard is not reached by the updates section alone")
	})

	t.Run("[AC-011] both held lists at the limits are at most 263 KB, the 256 KiB of the ADD plus JSON quotes and commas", func(t *testing.T) {
		names := make([]string, 5000)
		for i := range names {
			names[i] = strings.Repeat("h", 128)
		}
		info := &UpdateInfo{HeldPackages: names, OtherHolds: &OtherHolds{Status: FactStatusOK, Packages: names, Total: 5000}}
		info.LimitReported()
		size := encoded(info)
		t.Logf("held lists at the limits: %d bytes", size)
		assert.LessOrEqual(t, size, 263*1000)
	})
}
