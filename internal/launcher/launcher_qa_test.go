package launcher

// Added by QA Engineer (AGENT-UPDATE-001). Probes of the engine that the
// developer tests do not pin.

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// Covers AC-021 (launcher half): the operator retries a version that was rolled
// back, and a confirmed update empties the memory of failed versions.
// Added by QA Engineer.
func TestQA_AC021_CommandRetryOfAFailedVersionIsClearedByTheCommit(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	runToCommit(h)
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second)
	require.Equal(t, launchproto.StateIdle, h.state().State)
	require.NotNil(t, h.state().Failed, "the bad version is remembered")
	require.Equal(t, newV, h.state().Failed.Version)

	// The same version comes again by command, and this time it works.
	h.autoConfirmStarts()
	old := h.lastProc()
	h.stage(release{version: newV, origin: launchproto.OriginCommand})
	h.tick()
	require.Equal(t, launchproto.StateReady, h.state().State, "a command may retry a failed version")
	old.exit(0)
	h.tick()
	h.clock.Advance(time.Second)
	h.tick()
	h.tickFor(75 * time.Second)

	st := h.state()
	assert.Equal(t, launchproto.StateIdle, st.State)
	require.NotNil(t, st.Last)
	assert.Equal(t, launchproto.ResultInstalled, st.Last.State)
	assert.Nil(t, st.Failed, "a confirmed update clears the memory of failed versions")
}

// Covers FR-012, NFR-005, D-04: a launcher that is restarted during a trial counts
// every start of the new version, so the starts are used up across restarts and
// the previous version returns. The agent of the old launcher died with it.
// Added by QA Engineer.
func TestQA_NFR005_LauncherRestartsDuringATrialUseUpTheStarts(t *testing.T) {
	h := newHarness(t)
	oldSha, _ := runToCommit(h) // the new agent runs, never confirms
	newSha := hashOrEmpty(h.layout.AgentPath)
	require.NotEqual(t, oldSha, newSha)
	require.Equal(t, 1, h.state().Update.Starts)

	for restart := 1; restart <= 2; restart++ {
		for _, p := range h.procs {
			p.done = true // children end with their launcher
		}
		h.newEngine()
		require.NoError(t, h.eng.Recover())
		h.clock.Advance(time.Second)
		h.tick()
		require.Equal(t, launchproto.StateTrial, h.state().State, "restart %d is still inside the trial", restart)
		assert.Equal(t, 1+restart, h.state().Update.Starts, "each start after a restart is counted")
	}
	// A fourth launcher process may not start the new version again.
	for _, p := range h.procs {
		p.done = true
	}
	startsBefore := len(h.procs)
	h.newEngine()
	require.NoError(t, h.eng.Recover())
	h.clock.Advance(time.Second)
	h.tick()
	st := h.state()
	assert.Equal(t, launchproto.StateIdle, st.State, "three starts are the limit")
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath), "the previous version is back")
	require.NotNil(t, st.Failed)
	assert.Equal(t, newV, st.Failed.Version)
	for _, sp := range h.specs[startsBefore:] {
		b, err := os.ReadFile(sp.Path)
		require.NoError(t, err)
		assert.Equal(t, oldSha, sha(b), "only the restored version starts after the limit")
	}
}

// Covers FR-014, NFR-006: a confirmation that comes so late that the settle time
// does not fit inside the confirmation time does not commit. The version is
// rolled back as "not stable", at most one tick after the confirmation time.
// Added by QA Engineer.
func TestQA_FR014_LateConfirmationDoesNotFitTheSettleTime(t *testing.T) {
	h := newHarness(t)
	oldSha, _ := runToCommit(h) // confirm_seconds is 300 in the harness
	h.tickFor(280 * time.Second)
	require.Equal(t, launchproto.StateTrial, h.state().State)
	h.confirm(newV)
	h.tickFor(30 * time.Second)
	st := h.state()
	assert.Equal(t, launchproto.StateIdle, st.State, "the confirmation time ended while the settle time ran")
	require.NotNil(t, st.Last)
	assert.Equal(t, launchproto.ResultError, st.Last.State)
	assert.Contains(t, st.Last.Message, launchproto.TokNotStable)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
}

// Covers FR-037, SEC-012: an uninstall that arrives while an accepted update waits
// for the agent to exit ends everything and never swaps.
// Added by QA Engineer.
func TestQA_FR037_UninstallWhileTheUpdateIsReadyNeverSwaps(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	require.Equal(t, launchproto.StateReady, h.state().State)
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstall),
		launchproto.UninstallRequest{Version: 1, ID: launchproto.NewID(), RequestedAt: h.clock.now}))
	assert.ErrorIs(t, h.eng.Tick(), errUninstalled)
	assert.True(t, old.done)
	for _, p := range []string{h.layout.AgentPath, h.layout.PreviousPath, h.layout.IncomingPath} {
		assert.NoFileExists(t, p)
	}
	assert.Len(t, h.procs, 1, "no agent is started after the uninstall")
}

// Covers FR-006, FR-016: a request whose target version is written with a leading
// "v" is not a valid request; it is deleted and the running agent is untouched.
// The agent normalises the version before it writes the request.
// Added by QA Engineer.
func TestQA_FR006_RequestWithAPrefixedVersionIsDroppedAndNothingChanges(t *testing.T) {
	h := newHarness(t)
	oldSha := h.writeCurrent(oldV)
	h.startOld()
	p := h.stage(release{version: newV})
	p.TargetVersion = "v" + newV
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
	h.tick()
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FilePending))
	assert.Equal(t, launchproto.StateIdle, h.state().State)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
	assert.NoFileExists(t, h.layout.IncomingPath)
}
