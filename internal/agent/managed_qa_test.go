package agent

// Added by QA Engineer (AGENT-UPDATE-001).

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Covers BR-003, FR-021. QA finding Q-03: a check that finds a newer release while
// the launcher is in a trial gets a plain "another update is in progress" error
// without a token, so it is not remembered and is told again at every check.
// The test records what happens today and pins the part that must hold either
// way: the running agent is not disturbed and nothing is staged. Set
// RIOT_QA_DEFECTS=1 to also run the assertion of the requirement (it fails today).
// Added by QA Engineer.
func TestQA_BR003_CheckDuringATrialStagesNothing(t *testing.T) {
	h := newMgdHarness(t)
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher),
		&launchproto.State{Version: 1, State: launchproto.StateTrial,
			Update: &launchproto.UpdateState{ID: launchproto.NewID(), ShaNew: sum([]byte("x")), ShaOld: sum([]byte("y"))}}))
	for i := 0; i < 3; i++ {
		assert.False(t, h.runCheck(), "no restart while a trial runs")
	}
	assert.False(t, h.pendingExists(), "no request is written during a trial")
	assert.NoDirExists(t, h.layout.StagedDir, "nothing is staged during a trial")
	assert.Equal(t, 0, countType(h.eventTypes(), models.EventAgentUpdateStarted))

	assert.Empty(t, h.eventTypes(), "BR-003: nothing is told about a check during a trial")
}

// Covers FR-022: an unmanaged agent with auto_update switched off names
// the manual update as well.
// Added by QA Engineer.
func TestQA_FR022_UnmanagedCommandMessageIgnoresAutoUpdateSwitch(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher = &launcherMode{} // no launcher
	status, msg := h.a.handleTriggerUpdate(t.Context())
	assert.Equal(t, "error", status)
	assert.Equal(t, manualUpdateMessage, msg)

	off := false
	h.a.config.Agent.AutoUpdate = &off
	status, msg = h.a.handleTriggerUpdate(t.Context())
	assert.Equal(t, "error", status)
	assert.Equal(t, manualUpdateMessage, msg, "the manual update is named whatever the switch says")
}
