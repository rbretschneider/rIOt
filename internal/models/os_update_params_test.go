package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// closedSetViolations are refused for a client and for the agent alike.
func closedSetViolations() map[string]map[string]interface{} {
	return map[string]map[string]interface{}{
		"capital Mode":                {"Mode": "security"},
		"upper case MODE":             {"MODE": "repair"},
		"capital Packages":            {"mode": "full", "Packages": []interface{}{"curl"}},
		"capital reboot key":          {"mode": "full", "Reboot_If_Required": true},
		"capital exclusion key":       {"mode": "full", "Exclude_Extra_Updaters": true},
		"numeric mode":                {"mode": 5},
		"null mode":                   {"mode": nil},
		"boolean mode":                {"mode": true},
		"unknown mode":                {"mode": "nonsense"},
		"empty mode":                  {"mode": ""},
		"mode of a later slice":       {"mode": "selected_later"},
		"security_only with a reboot key":   {"mode": "security_only", "reboot_if_required": false},
		"security_only with extras key":     {"mode": "security_only", "exclude_extra_updaters": false},
		"security_only with packages":       {"mode": "security_only", "packages": []interface{}{"curl"}},
		"selected without a package":  {"mode": "selected"},
		"unknown key without a mode":  {"moed": "repair"},
		"unknown key with a mode":     {"mode": "full", "force": true},
		"packages with mode full":     {"mode": "full", "packages": []interface{}{"curl"}},
		"packages without a mode":     {"packages": []interface{}{"curl"}},
		"case variant of server key":  {"mode": "full", "Include_Reboot_Class": true},
		"case variant of budget key":  {"mode": "full", "Extra_Updater_Budget": true},
		"known key in a longer shape": {"mode": "full", "mode ": "repair"},
	}
}

func TestCheckOSUpdateParams_PD_AC068_ClosedSet(t *testing.T) {
	for name, params := range closedSetViolations() {
		t.Run("[AC-068] refused for a client: "+name, func(t *testing.T) {
			err := CheckOSUpdateParams(params, false)

			require.Error(t, err, "[AC-068] %s must be refused", name)
			assert.ErrorIs(t, err, ErrOSUpdateParams, "[AC-068] the error is the shared sentinel")
		})
	}
	for name, params := range map[string]map[string]interface{}{
		"server key from a client": {"mode": "full", "include_reboot_class": true},
		"budget key from a client": {"mode": "full", "extra_updater_budget": true},
	} {
		t.Run("[AC-068] refused for a client: "+name, func(t *testing.T) {
			assert.ErrorIs(t, CheckOSUpdateParams(params, false), ErrOSUpdateParams, "[AC-068] %s must be refused", name)
		})
	}
}

func TestCheckOSUpdateParams_PD_AC068_SameSetRefusedForTheAgent(t *testing.T) {
	for name, params := range closedSetViolations() {
		t.Run("[AC-068] refused by the agent: "+name, func(t *testing.T) {
			err := CheckOSUpdateParams(params, true)

			require.Error(t, err, "[AC-068] the agent refuses the same set: %s", name)
			assert.ErrorIs(t, err, ErrOSUpdateParams)
		})
	}
}

// Every param shape that a server or an older server has sent for an os_update
// must pass, for a client request (what the dashboard sends) and for the agent
// (what it receives, with the two server-owned keys added).
func TestCheckOSUpdateParams_PD_AC068_TodaysShapesPass(t *testing.T) {
	clientShapes := map[string]map[string]interface{}{
		"no params":                     {},
		"nil params":                    nil,
		"full":                          {"mode": "full"},
		"security":                      {"mode": "security"},
		"repair":                        {"mode": "repair"},
		"reboot_if_required":            {"mode": "full", "reboot_if_required": true},
		"reboot_if_required false":      {"mode": "full", "reboot_if_required": false},
		"exclude_extra_updaters":        {"mode": "full", "exclude_extra_updaters": true},
		"both opt-ins":                  {"mode": "full", "reboot_if_required": true, "exclude_extra_updaters": true},
		"repair with exclusion":         {"mode": "repair", "exclude_extra_updaters": true},
		"older client, reboot, no mode": {"reboot_if_required": true},
	}
	for name, params := range clientShapes {
		t.Run("[AC-068] client: "+name, func(t *testing.T) {
			assert.NoError(t, CheckOSUpdateParams(params, false), "[AC-068] today's client request must pass")
			assert.NoError(t, CheckOSUpdateParams(params, true), "[AC-068] and so must it for the agent")
		})
	}
	serverShapes := map[string]map[string]interface{}{
		"auto patch, gated":          {"mode": "full", "include_reboot_class": true},
		"extended budget":            {"mode": "full", "extra_updater_budget": true},
		"manual authorized":          {"mode": "full", "reboot_if_required": true, "include_reboot_class": true},
		"everything the server adds": {"mode": "security", "reboot_if_required": true, "include_reboot_class": true, "exclude_extra_updaters": false, "extra_updater_budget": true},
	}
	for name, params := range serverShapes {
		t.Run("[AC-068] agent receives: "+name, func(t *testing.T) {
			assert.NoError(t, CheckOSUpdateParams(params, true), "[AC-068] the agent must accept what today's server stores")
		})
	}
}

func TestCheckOSUpdateParams_PD_AC068_PackagesNeedSelectedMode(t *testing.T) {
	// Slice 9 lists security_only; selected (slice 10) is still not in the list, so
	// the packages key stays refused.
	assert.False(t, IsOSUpdateMode(OSUpdateModeSelected), "[AC-068] selected is not in the closed list until slice 10")
	assert.True(t, IsOSUpdateMode(OSUpdateModeSecurityOnly), "[AC-068] security_only is in the closed list since slice 9")
	assert.Equal(t, []string{"full", "security", "repair", "security_only"}, OSUpdateModes, "[AC-068] the closed list is the three old modes and security_only")
}

func TestIsOSUpdateMode_PD_AC068_ExactMatchOnly(t *testing.T) {
	for _, mode := range []string{"full", "security", "repair", "security_only"} {
		assert.True(t, IsOSUpdateMode(mode), "[AC-068] %s is a known mode", mode)
	}
	for _, mode := range []string{"", "FULL", "Full", " full", "full ", "fullx", "selected", "Security_Only"} {
		assert.False(t, IsOSUpdateMode(mode), "[AC-068] %q is not a known mode", mode)
	}
}

func TestCheckOSUpdateParams_PD_AC068_SecurityOnlyIsClosedAndTakesNoKeyButMode(t *testing.T) {
	assert.NoError(t, CheckOSUpdateParams(map[string]interface{}{"mode": "security_only"}, false), "[AC-068] the client request is mode alone")
	assert.NoError(t, CheckOSUpdateParams(map[string]interface{}{"mode": "security_only"}, true), "[AC-068] and so is the agent's")
	for _, key := range []string{"reboot_if_required", "exclude_extra_updaters", "include_reboot_class", "extra_updater_budget"} {
		for _, value := range []interface{}{true, false} {
			assert.Error(t, CheckOSUpdateParams(map[string]interface{}{"mode": "security_only", key: value}, true),
				"[AC-068] security_only with %s=%v must be refused, whatever the value", key, value)
		}
	}
	assert.True(t, IsNewOSUpdateMode("security_only") && IsNewOSUpdateMode("selected") && !IsNewOSUpdateMode("full"), "[AC-068] the new modes are exactly these two")
}

func TestPatchSteps_PD_AC060_FailureStepsAreClosed(t *testing.T) {
	for _, s := range []string{PatchStepDownloadFailed, PatchStepInstallFailed, PatchStepVerifyFailed} {
		assert.True(t, IsPatchFailureStep(s), "[AC-060] %s is a failure step", s)
	}
	for _, s := range []string{"", "installed", "refused_busy", "nothing_to_do", "verify", "Install_Failed"} {
		assert.False(t, IsPatchFailureStep(s), "[AC-060] %q is not a failure step", s)
	}
}
