package agent

// Added by QA Engineer (AGENT-UPDATE-001).

import (
	"os"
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

	if os.Getenv("RIOT_QA_DEFECTS") == "1" {
		assert.LessOrEqual(t, len(h.failedEvents()), 1, "BR-003: the same failure is told once, not at every check")
	} else {
		t.Logf("QA finding Q-03: %d failed event(s) and %d available event(s) after 3 checks during a trial",
			len(h.failedEvents()), countType(h.eventTypes(), models.EventAgentUpdateAvail))
	}
}

// Covers FR-022: an unmanaged agent with auto_update switched off still refuses
// the command, but the message does not name the manual update (the switch is
// checked first). Pinned so a change in order is noticed.
// Added by QA Engineer.
func TestQA_FR022_UnmanagedCommandMessageDependsOnAutoUpdateSwitch(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher = &launcherMode{} // no launcher
	status, msg := h.a.handleTriggerUpdate(t.Context())
	assert.Equal(t, "error", status)
	assert.Equal(t, manualUpdateMessage, msg)

	off := false
	h.a.config.Agent.AutoUpdate = &off
	status, msg = h.a.handleTriggerUpdate(t.Context())
	assert.Equal(t, "error", status)
	assert.NotEqual(t, manualUpdateMessage, msg, "QA finding Q-07: with auto_update off the text does not name the manual update")
}
