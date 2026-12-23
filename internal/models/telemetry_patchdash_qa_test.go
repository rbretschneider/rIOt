package models

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Added by QA Engineer. PATCH-DASH-001 slice 3. The limits are a contract with
// the server (AD-011): these tests state them as literal numbers, so changing a
// constant cannot also change the test that guards it.

// Covers AC-011
func TestLimitReported_PD_AC011_QA_LimitsAreTheNumbersInTheDesign(t *testing.T) {
	t.Run("[AC-011] the constants are the AD-011 numbers", func(t *testing.T) {
		assert.Equal(t, 1000, MaxUpdateRows)
		assert.Equal(t, 128, MaxUpdateTextRunes)
		assert.Equal(t, 1000, MaxHeldNames)
		assert.Equal(t, 8, MaxPatchActions)
		assert.Equal(t, 1000000, MaxPendingUpdatesTotal)
	})

	named := func(n int) []PendingUpdate {
		rows := make([]PendingUpdate, n)
		for i := range rows {
			rows[i] = PendingUpdate{Name: fmt.Sprintf("p%d", i), NewVer: "1"}
		}
		return rows
	}

	t.Run("[AC-011] 1,001 rows leave 1,000 and 1,000 leave 1,000 and 999 leave 999", func(t *testing.T) {
		for in, want := range map[int]int{999: 999, 1000: 1000, 1001: 1000, 5000: 1000} {
			info := &UpdateInfo{PendingUpdates: in, Updates: named(in)}
			info.LimitReported()
			assert.Len(t, info.Updates, want, "%d rows in", in)
			assert.Equal(t, in, info.PendingUpdates, "the total is the number reported")
		}
	})

	t.Run("[AC-011] the total is cut at exactly 1,000,000", func(t *testing.T) {
		for in, want := range map[int]int{999999: 999999, 1000000: 1000000, 1000001: 1000000, 2000000000: 1000000, -5: 0} {
			info := &UpdateInfo{PendingUpdates: in}
			info.LimitReported()
			assert.Equal(t, want, info.PendingUpdates, "%d in", in)
		}
	})

	t.Run("[AC-011] a held list of 1,001 names keeps 1,000, and the first ones", func(t *testing.T) {
		names := make([]string, 1001)
		for i := range names {
			names[i] = fmt.Sprintf("h%d", i)
		}
		info := &UpdateInfo{HeldPackages: append([]string(nil), names...), OtherHolds: &OtherHolds{Status: "ok", Packages: append([]string(nil), names...), Total: 1001}}
		info.LimitReported()
		require.Len(t, info.HeldPackages, 1000)
		require.Len(t, info.OtherHolds.Packages, 1000)
		assert.Equal(t, "h999", info.HeldPackages[999])
		assert.Equal(t, 1001, info.OtherHolds.Total, "the uncapped count is not touched")
	})
}

// Covers AC-052
func TestPatchActionList_PD_AC052_QA_DuplicatesAndOrder(t *testing.T) {
	t.Run("[AC-052] a repeated action is listed once, in first-seen order", func(t *testing.T) {
		var list PatchActionList
		require.NoError(t, json.Unmarshal([]byte(`["selected","check","selected","check","check"]`), &list))
		assert.Equal(t, PatchActionList{"selected", "check"}, list)
	})

	t.Run("[AC-052] LimitReported also removes duplicates a hand-built list carries", func(t *testing.T) {
		info := &UpdateInfo{PatchActions: &PatchActionList{"check", "check", "bogus", "security_only"}}
		info.LimitReported()
		assert.Equal(t, PatchActionList{"check", "security_only"}, *info.PatchActions)
	})

	t.Run("[AC-052] the list cannot reach the cap of 8, because only three actions and one marker exist", func(t *testing.T) {
		assert.Len(t, knownPatchActions, 4, "three actions and the agent_security_only marker; a fifth entry needs a test of its own for MaxPatchActions")
	})
}

// Covers AC-001
func TestLimitReported_PD_AC001_QA_SecurityValueSurvivesOnlyAsYesOrNo(t *testing.T) {
	info := &UpdateInfo{Updates: []PendingUpdate{
		{Name: "a", Security: "yes"}, {Name: "b", Security: "no"}, {Name: "c", Security: "YES"},
		{Name: "d", Security: " yes"}, {Name: "e", Security: "true"},
	}}
	info.LimitReported()
	got := []string{}
	for _, row := range info.Updates {
		got = append(got, row.Security)
	}
	assert.Equal(t, []string{"yes", "no", "", "", ""}, got)
}

func TestPatchActionList_PD_AC052_TheAgentSecurityOnlyMarkerSurvivesTheDecoder(t *testing.T) {
	var list PatchActionList
	require.NoError(t, json.Unmarshal([]byte(`["check","agent_security_only","agent_security_only","agent_selected"]`), &list))
	assert.Equal(t, PatchActionList{"check", "agent_security_only"}, list, "[AC-052] the marker is kept once, an unknown marker is dropped")
	assert.NotEqual(t, PatchActionSecurityOnly, PatchActionAgentSecurityOnly, "[AC-052] the marker is not the action")
}
