package agent

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 AD-008: the agent refuses the same parameter set as the server,
// before it reads any package manager and whatever the platform.

func TestAgentOSUpdate_PD_AC068_SameSetRefused(t *testing.T) {
	refused := map[string]map[string]interface{}{
		"capital Mode":                {"Mode": "security"},
		"upper case MODE":             {"MODE": "repair"},
		"capital Packages":            {"mode": "full", "Packages": []interface{}{"curl"}},
		"numeric mode":                {"mode": float64(5)},
		"null mode":                   {"mode": nil},
		"unknown mode":                {"mode": "nonsense"},
		"empty mode":                  {"mode": ""},
		"mode of a later slice":       {"mode": "security_only"},
		"unknown key without a mode":  {"moed": "repair"},
		"unknown key beside a mode":   {"mode": "full", "force": true},
		"packages with mode full":     {"mode": "full", "packages": []interface{}{"curl"}},
		"case variant of server key":  {"mode": "full", "Include_Reboot_Class": true},
		"case variant of reboot key":  {"mode": "full", "Reboot_If_Required": true},
		"case variant of exclusion":   {"mode": "full", "EXCLUDE_EXTRA_UPDATERS": true},
		"case variant of budget key":  {"mode": "full", "Extra_Updater_Budget": true},
		"known key in a longer shape": {"mode": "full", "mode ": "repair"},
	}
	for name, params := range refused {
		t.Run("[AC-068] "+name, func(t *testing.T) {
			var ran atomic.Int32
			a := &Agent{config: &Config{}}
			a.config.Commands.AllowPatching = true
			a.runner = func(context.Context, string, ...string) ([]byte, error) {
				ran.Add(1)
				return nil, nil
			}

			res := a.handleOSUpdateWithRun(context.Background(), models.CommandPayload{
				CommandID: "cmd-1", Action: models.ActionOSUpdate, Params: params,
			}, nil)

			assert.Equal(t, models.ResultStatusError, res.Status, "[AC-068] %s must be refused", name)
			assert.Equal(t, models.StepPrecheck, res.Step, "[AC-068] the refusal is a precheck, before any work")
			assert.Contains(t, res.Message, "invalid os_update parameters", "[AC-068] the message names the rule")
			assert.Zero(t, ran.Load(), "[AC-068] nothing is run for a refused request")
		})
	}
}
