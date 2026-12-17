package db

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6). Covers AC-039 / FR-046 as AMENDED on 2026-12-16:
// "The server counts from the end of the last Check now command, whatever its result, also when the
// agent or the root side refused it." (ADD AD-007: a finished command counts from finished_at.)
// RecentUpdateCommands counts from created_at. A check that waited in the queue for 12 minutes and
// then ran for one minute is offered again by the page although it ended 2 minutes ago; root then
// refuses with R7 and the attempt counts towards the run limit.
// Was DEFECT QA6-D1 (fixed): before the fix this test failed.
func TestRecentUpdateCommands_PD_AC039_AFinishedCheckCountsFromItsEnd(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "q1", DeviceID: "dev-1", Action: "os_check_updates", Status: "succeeded", CreatedAt: pgNow.Add(-12 * time.Minute)})
	env.Exec(`UPDATE commands SET finished_at = $2 WHERE id = $1`, "q1", pgNow.Add(-2*time.Minute))

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	require.Contains(t, got, "dev-1", "[AC-039] a check that ended 2 minutes ago limits the next one, however old its row is")
	require.NotNil(t, got["dev-1"].CheckAt, "[AC-039] the end of the check is known")
	assert.True(t, got["dev-1"].CheckAt.Equal(pgNow.Add(-2*time.Minute)), "[AC-039] the check counts from finished_at, not from created_at: got %v", got["dev-1"].CheckAt)
}

// Covers AC-039 as amended: the attempt that the AGENT refused counts too (the server must not trust a step
// that the agent reports). This passes: the implementation matches the amended text on this point.
func TestRecentUpdateCommands_PD_AC039_AnAgentRefusedCheckCountsAndACancelledOneDoesNot(t *testing.T) {
	env := newPGEnv(t, 0)
	env.seedDevice("dev-1")
	env.seedDevice("dev-2")
	repo := env.repo()
	env.insertRaw(rawCommand{ID: "r1", DeviceID: "dev-1", Action: "os_check_updates", Status: "failed", CreatedAt: pgNow.Add(-time.Minute)})
	env.Exec(`UPDATE commands SET step = 'refused_patching_off' WHERE id = 'r1'`)
	env.insertRaw(rawCommand{ID: "c1", DeviceID: "dev-2", Action: "os_check_updates", Status: "cancelled", CreatedAt: pgNow.Add(-time.Minute)})

	got, err := repo.RecentUpdateCommands(withDeadline(t, 30*time.Second), pgNow)
	require.NoError(t, err)
	assert.Contains(t, got, "dev-1", "[AC-039] a Check the agent refused counts")
	assert.NotContains(t, got, "dev-2", "[AC-039] a cancelled Check does not count")
}
