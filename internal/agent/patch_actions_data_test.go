package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 3: updates.patch_actions (AD-010). The agent reports a
// new action only when the installed helper accepts its request version AND this
// agent version can send it. No slice 3 code sends any of them.

func capsText(versions string) []byte {
	return []byte("request-versions=" + versions + "\nextra-updaters=dietpi\n")
}

// allSent is a table in which this agent would send every new action.
func allSent() []patchActionEntry {
	table := append([]patchActionEntry(nil), patchActionTable...)
	for i := range table {
		table[i].agentSends = true
	}
	return table
}

func TestDerivePatchActions_PD_AC052_NeedsBothTheHelperVersionAndTheAgent(t *testing.T) {
	cases := []struct {
		name     string
		versions string
		want     []string
	}{
		{"helper with 1,2 lacks the new actions", "1,2", []string{}},
		{"helper with 1,2,3 has check and the marker that names the helper", "1,2,3", []string{"check", "agent_security_only"}},
		{"helper with 1,2,3,4 has check and security_only", "1,2,3,4", []string{"check", "security_only"}},
		{"helper with 1,2,3,4,5 has all three", "1,2,3,4,5", []string{"check", "security_only", "selected"}},
		{"each action is judged on its own version", "1,2,3,5", []string{"check", "selected", "agent_security_only"}},
	}
	for _, tc := range cases {
		t.Run("[AC-052] agent that sends everything, "+tc.name, func(t *testing.T) {
			caps, ok := parseCapabilities(string(capsText(tc.versions)))
			require.True(t, ok)
			got := derivePatchActions(allSent(), caps, ok)
			assert.Equal(t, tc.want, got)
			assert.NotNil(t, got, "an empty result is [], never nil")
		})
	}

	t.Run("[AC-052] an unreadable helper answer supports nothing", func(t *testing.T) {
		got := derivePatchActions(allSent(), helperCaps{versions: []int{1, 2, 3, 4, 5}}, false)
		assert.Equal(t, []string{}, got)
	})
}

func TestPatchActionTable_PD_AC052_ThisAgentSendsCheckNowAndSecurityOnly(t *testing.T) {
	require.Len(t, patchActionTable, 3)
	assert.Equal(t, []int{3, 4, 5}, []int{patchActionTable[0].helperVersion, patchActionTable[1].helperVersion, patchActionTable[2].helperVersion})
	assert.Equal(t, []string{"check", "security_only", "selected"}, []string{patchActionTable[0].action, patchActionTable[1].action, patchActionTable[2].action})
	assert.True(t, patchActionTable[0].agentSends, "check: slice 6 gave this agent the code that writes a version 3 request")
	assert.True(t, patchActionTable[1].agentSends, "security_only: slice 9 gave this agent the code that writes a version 4 request")
	assert.False(t, patchActionTable[2].agentSends, "selected: no code in this agent writes that request yet, so it must not be announced")

	for versions, want := range map[string][]string{"1,2": {}, "1,2,3": {"check", "agent_security_only"}, "1,2,3,4": {"check", "security_only"}, "1,2,3,4,5": {"check", "security_only"}} {
		caps, ok := parseCapabilities(string(capsText(versions)))
		require.True(t, ok)
		assert.Equal(t, want, derivePatchActions(patchActionTable, caps, ok),
			"[AC-052] helper %s: the real table announces Check now with version 3 and Security only with version 4, never Patch selected", versions)
	}
}

func TestStampPatchActions_PD_AC052_ReportsAnEmptyListNotAnAbsentOne(t *testing.T) {
	stamp := func(t *testing.T, pm string, caps []byte, capsErr error) (*models.UpdateInfo, *extraRig) {
		t.Helper()
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.client.capabilities = func(context.Context) ([]byte, error) { rig.capCalls.Add(1); return caps, capsErr }
		info := &models.UpdateInfo{PackageManager: pm}
		rig.a.stampPatchActions(context.Background(), info)
		return info, rig
	}
	encode := func(t *testing.T, info *models.UpdateInfo) string {
		t.Helper()
		raw, err := json.Marshal(info)
		require.NoError(t, err)
		return string(raw)
	}

	t.Run("[AC-052] apt with an old helper sends patch_actions as []", func(t *testing.T) {
		info, _ := stamp(t, "apt", capsText("1,2"), nil)
		assert.Contains(t, encode(t, info), `"patch_actions":[]`)
	})

	t.Run("[AC-052] apt with a helper that accepts versions 3 to 5 sends check and security_only, the requests this agent writes", func(t *testing.T) {
		info, _ := stamp(t, "apt", capsText("1,2,3,4,5"), nil)
		assert.Contains(t, encode(t, info), `"patch_actions":["check","security_only"]`, "the agent can send Check now and Security only")
	})

	t.Run("[AC-052] apt with a helper that is provably absent sends []", func(t *testing.T) {
		info, _ := stamp(t, "apt", nil, helperAnswerError{errors.New("helper missing")})
		assert.Contains(t, encode(t, info), `"patch_actions":[]`)
	})

	t.Run("[AC-026] apt with a question that got no answer sends what this agent can send, because root decides again", func(t *testing.T) {
		info, _ := stamp(t, "apt", nil, errors.New("did not answer"))
		assert.Contains(t, encode(t, info), `"patch_actions":["check","security_only"]`)
	})

	t.Run("[AC-052] apt with a malformed helper answer sends []", func(t *testing.T) {
		info, _ := stamp(t, "apt", []byte("request-versions=1,2,3\n"), nil)
		assert.Contains(t, encode(t, info), `"patch_actions":[]`)
	})

	t.Run("[AC-052] dnf sends [] and never asks the helper", func(t *testing.T) {
		info, rig := stamp(t, "dnf", capsText("1,2,3,4,5"), nil)
		assert.Contains(t, encode(t, info), `"patch_actions":[]`)
		assert.EqualValues(t, 0, rig.capCalls.Load(), "dnf hosts do not use the helper")
	})

	t.Run("[AC-052] a host with another or no package manager reports nothing", func(t *testing.T) {
		for _, pm := range []string{"", "pacman", "apk"} {
			info, rig := stamp(t, pm, capsText("1,2,3,4,5"), nil)
			assert.Nil(t, info.PatchActions, "package manager %q", pm)
			assert.NotContains(t, encode(t, info), "patch_actions")
			assert.EqualValues(t, 0, rig.capCalls.Load())
		}
	})
}

func TestHelperCapabilities_PD_AC052_ProbeIsCachedAndRunsNoPackageManager(t *testing.T) {
	rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
	clk := newFakeClock()
	rig.a.clk = clk
	ctx := context.Background()
	info := func() *models.UpdateInfo { return &models.UpdateInfo{PackageManager: "apt"} }

	rig.a.stampPatchActions(ctx, info())
	rig.a.stampPatchActions(ctx, info())
	assert.EqualValues(t, 1, rig.capCalls.Load(), "two reports inside ten minutes ask the helper once")

	rig.sig = "sig-2"
	rig.a.stampPatchActions(ctx, info())
	assert.EqualValues(t, 2, rig.capCalls.Load(), "a replaced helper is probed again at once")

	clk.Advance(extraFactsTTL - time.Second)
	rig.a.stampPatchActions(ctx, info())
	assert.EqualValues(t, 2, rig.capCalls.Load(), "still cached one second before the limit")

	clk.Advance(time.Second)
	rig.a.stampPatchActions(ctx, info())
	assert.EqualValues(t, 3, rig.capCalls.Load(), "probed again at ten minutes")

	assert.Empty(t, rig.runnerCommands, "no package manager and no other command ran")
}

func TestReportPatchActions_PD_AC052_DoctorSaysWhatTheHelperAndAgentSupport(t *testing.T) {
	run := func(t *testing.T, caps []byte, capsErr error) string {
		t.Helper()
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		rig.client.capabilities = func(context.Context) ([]byte, error) { return caps, capsErr }
		return captureStdout(func() { reportPatchActions(rig.a, "linux", 5*time.Second) })
	}

	t.Run("[AC-052] an old helper is named as such", func(t *testing.T) {
		out := run(t, capsText("1,2"), nil)
		assert.Contains(t, out, "Patch Actions")
		assert.Contains(t, out, "check: this agent sends it, but the installed helper does not accept request version 3")
		assert.Contains(t, out, "security_only: this agent sends it, but the installed helper does not accept request version 4")
		assert.Contains(t, out, "reported to the server: patch_actions=[]")
	})

	t.Run("[AC-052] a newer helper is shown, and the agent side is stated", func(t *testing.T) {
		out := run(t, capsText("1,2,3,4,5"), nil)
		assert.Contains(t, out, "check: helper accepts request version 3 and this agent sends it")
		assert.Contains(t, out, "selected: helper accepts request version 5, but this agent version does not send it")
		assert.Contains(t, out, "security_only: helper accepts request version 4 and this agent sends it")
		assert.Contains(t, out, "reported to the server: patch_actions=[check,security_only]")
	})

	t.Run("[AC-052] an unreadable helper answer warns with the remedy", func(t *testing.T) {
		out := run(t, nil, errors.New("missing"))
		assert.Contains(t, out, "cannot read the maintenance helper's capabilities")
		assert.Contains(t, out, "Re-run the install script as root")
	})

	t.Run("[AC-052] it prints nothing off Linux", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		out := captureStdout(func() { reportPatchActions(rig.a, "windows", time.Second) })
		assert.Empty(t, out)
	})

	t.Run("[AC-052] it reads only --capabilities", func(t *testing.T) {
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		captureStdout(func() { reportPatchActions(rig.a, "linux", time.Second) })
		assert.Empty(t, rig.runnerCommands, "doctor ran no command for this section")
	})
}

func TestCollectAll_PD_AC052_TelemetryCarriesPatchActionsOnlyForPackageHosts(t *testing.T) {
	collect := func(t *testing.T, pm string) *models.UpdateInfo {
		t.Helper()
		rig := newExtraRig(t, t.TempDir(), CommandsConfig{})
		reg := collectors.NewRegistry()
		reg.Register(&fakeUpdatesCollector{result: &models.UpdateInfo{PackageManager: pm}})
		rig.a.registry = reg
		return rig.a.collectAll(context.Background()).Updates
	}

	apt := collect(t, "apt")
	require.NotNil(t, apt.PatchActions, "an apt host reports patch_actions, so a missing key means an old agent")
	assert.Empty(t, *apt.PatchActions)

	assert.Nil(t, collect(t, "").PatchActions, "a host without a package manager reports none")
}
