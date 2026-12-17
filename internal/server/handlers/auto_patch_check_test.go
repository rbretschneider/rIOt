package handlers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PATCH-DASH-001 slice 6, point 7: an automatic run never uses the new action.
func TestCheckAutoPatch_PD_AC038_AutomaticRunsNeverSendCheckNow(t *testing.T) {
	for name, updates := range map[string]*models.UpdateInfo{
		"host that reports check":        {PendingUpdates: 3, PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck)},
		"host that reports every action": {PendingUpdates: 3, PackageManager: "apt", PatchActions: models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly, models.PatchActionSelected)},
		"host with no list":              {PendingUpdates: 3, PackageManager: "apt"},
	} {
		t.Run(name, func(t *testing.T) {
			h, cmdRepo := autoPatchTestHandler(t, models.MaintenanceWindow{Mode: "anytime", StartTime: "00:00", EndTime: "23:59", CooldownMinutes: 60})
			h.checkAutoPatch(context.Background(), "dev-1", &models.FullTelemetryData{Updates: updates})
			if assert.Len(t, cmdRepo.Commands, 1, "[AC-038] exactly one command") {
				for _, c := range cmdRepo.Commands {
					assert.Equal(t, models.ActionOSUpdate, c.Action, "[AC-038] the automatic run sends os_update, never os_check_updates")
					assert.Equal(t, map[string]interface{}{"mode": "full"}, c.Params, "[AC-038] and only the full mode")
				}
			}
		})
	}
}
