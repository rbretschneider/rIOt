package agent

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Covers AC-053 and ADD S6-06: doctor claims only what the read-only check found,
// names the fault and the file, and says that the existing modes are not affected.
func TestReportPlanRecords_PD_AC053_SaysOnlyWhatTheCheckFound(t *testing.T) {
	old := inspectPlanDir
	defer func() { inspectPlanDir = old }()
	for _, tc := range []struct {
		name   string
		report maintenance.PlanDirReport
		want   []string
		never  []string
	}{
		{"usable", maintenance.PlanDirReport{State: maintenance.PlanDirUsable, Records: 3}, []string{"is usable: owner, rights and 3 records checked"}, []string{"not affected"}},
		{"missing", maintenance.PlanDirReport{State: maintenance.PlanDirMissing}, []string{"does not exist", "Patch everything and Repair are not affected"}, []string{"is usable:"}},
		{"unsafe", maintenance.PlanDirReport{State: maintenance.PlanDirUnsafe, Detail: "root state must be root:riot 0750"}, []string{"needs review by root", "root state must be root:riot 0750", "Patch everything and Repair are not affected"}, []string{"is usable:", "root-owned; only root writes it"}},
		{"damaged entry", maintenance.PlanDirReport{State: maintenance.PlanDirUnsafe, Detail: "plan history entry x.json is not usable: bad"}, []string{"x.json", "Patch everything and Repair are not affected"}, []string{"is usable:"}},
		{"unreadable", maintenance.PlanDirReport{State: maintenance.PlanDirUnreadable, Detail: "permission denied"}, []string{"run doctor as root", "Patch everything and Repair are not affected"}, []string{"is usable:"}},
		{"in use", maintenance.PlanDirReport{State: maintenance.PlanDirInUse}, []string{"run doctor again", "Patch everything and Repair are not affected"}, []string{"is usable:"}},
	} {
		t.Run("[AC-053] "+tc.name, func(t *testing.T) {
			inspectPlanDir = func(string) maintenance.PlanDirReport { return tc.report }
			out := captureStdout(func() { reportPlanRecords("/var/lib/riot-maintenance-plan") })
			for _, w := range tc.want {
				assert.Contains(t, out, w)
			}
			for _, n := range tc.never {
				assert.NotContains(t, out, n)
			}
		})
	}
}
