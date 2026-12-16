package launcher

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

const (
	oldV = "1.0.0"
	newV = "2.0.0"
)

// runToCommit stages newV and drives a good start to the commit.
func runToCommit(h *harness) (oldSha string, p launchproto.Pending) {
	oldSha = h.writeCurrent(oldV)
	old := h.startOld()
	p = h.stage(release{version: newV})
	h.tick()
	require.Equal(h.t, launchproto.StateReady, h.state().State, "an accepted update waits for the agent to exit")
	old.exit(0)
	h.tick() // swap
	h.clock.Advance(time.Second)
	h.tick() // starts the new version
	return oldSha, p
}

func TestUpdateAC001_AutomaticUpdateCommitsAfterSettleTime(t *testing.T) {
	h := newHarness(t)
	oldSha, p := runToCommit(h)
	require.Len(t, h.procs, 2, "the new version is started once")
	assert.Equal(t, launchproto.StateTrial, h.state().State)
	assert.Equal(t, 1, h.state().Update.Starts)
	st, _ := h.status()
	assert.Equal(t, "accepted", st, "the agent sees accepted before the swap")

	h.confirm(newV)
	h.tickFor(30 * time.Second)
	assert.Equal(t, launchproto.StateTrial, h.state().State, "not committed before the settle time")
	st, _ = h.status()
	assert.Equal(t, "accepted", st, "installed is never reported before the commit")
	h.tickFor(31 * time.Second)

	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	require.NotNil(t, got.Last)
	assert.Equal(t, p.ID, got.Last.ID)
	assert.Equal(t, launchproto.ResultInstalled, got.Last.State)
	assert.Nil(t, got.Failed)
	st, _ = h.status()
	assert.Equal(t, "installed", st)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.PreviousPath), "the previous version is kept")
	assert.Equal(t, p.SHA256, hashOrEmpty(h.layout.AgentPath))
}

func TestUpdateAC002_ChangedStagedFileIsRefusedAndAgentKeepsRunning(t *testing.T) {
	h := newHarness(t)
	oldSha := h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV, changeBy: true})
	h.tick()
	st, msg := h.status()
	assert.Equal(t, "error", st)
	tok, words := launchproto.SplitMessage(msg)
	assert.Equal(t, launchproto.TokHashMismatch, tok)
	assert.Contains(t, words, "hash", "the message names the hash")
	assert.False(t, old.done, "the running agent is not stopped")
	assert.Len(t, h.procs, 1)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
	assert.Equal(t, launchproto.StateIdle, h.state().State)
	assert.NoFileExists(t, h.layout.IncomingPath)
	assert.NoDirExists(t, h.layout.StagedDir, "the staged files are removed")
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FilePending))
}

func TestUpdateAC002_FileChangedBetweenAcceptAndSwapIsRefused(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	require.NoError(t, os.WriteFile(h.layout.IncomingPath, []byte("evil"), 0o755))
	old.exit(0)
	h.tick()
	st, msg := h.status()
	assert.Equal(t, "error", st)
	assert.Contains(t, msg, launchproto.TokHashMismatch)
	assert.Equal(t, launchproto.StateIdle, h.state().State)
	assert.Equal(t, sha(agentBytes(t, oldV)), hashOrEmpty(h.layout.AgentPath), "the current agent is untouched")
}

func TestUpdateAC003_ListSignedWithAnotherKeyIsRefused(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	h.startOld()
	other := newHarness(t)
	h.stage(release{version: newV, signKey: other.priv})
	h.tick()
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokSignatureInvalid)
	assert.Len(t, h.procs, 1, "the agent keeps running")
}

func TestUpdateAC004_FourCasesFourTokens(t *testing.T) {
	cases := []struct {
		name  string
		r     release
		token string
	}{
		{"no signature", release{version: newV, noSig: true}, launchproto.TokSignatureMissing},
		{"no list", release{version: newV, noList: true}, launchproto.TokListMissing},
		{"no entry for this system", release{version: newV, asset: "riot-agent-plan9-mips"}, launchproto.TokEntryMissing},
		{"entry for another architecture only", release{version: newV, asset: "riot-agent-" + "darwin" + "-s390x"}, launchproto.TokEntryMissing},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		h := newHarness(t)
		h.writeCurrent(oldV)
		h.startOld()
		h.stage(c.r)
		h.tick()
		_, msg := h.status()
		tok, _ := launchproto.SplitMessage(msg)
		assert.Equal(t, c.token, tok, c.name)
		seen[tok] = true
		assert.Equal(t, launchproto.StateIdle, h.state().State, c.name)
	}
	assert.GreaterOrEqual(t, len(seen), 3, "the reasons are told apart")
}

func TestUpdateAC005_UnsafeFolderIsRefusedAndNamed(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.trustErr = &trustpath.Violation{Path: h.layout.ProgramDir, Reason: "group or other may write"}
	h.stage(release{version: newV})
	h.tick()
	_, msg := h.status()
	tok, words := launchproto.SplitMessage(msg)
	assert.Equal(t, launchproto.TokUnsafeFolder, tok)
	assert.Contains(t, words, h.layout.ProgramDir, "the reason names the folder")
	assert.False(t, old.done)
}

func TestUpdateAC005_FolderBecomesUnsafeBeforeSwap(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	h.trustErr = &trustpath.Violation{Path: "/parent", Reason: "writable"}
	old.exit(0)
	h.tick()
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokUnsafeFolder, "the check runs again before every swap")
	assert.Equal(t, sha(agentBytes(t, oldV)), hashOrEmpty(h.layout.AgentPath))
}

func TestUpdateAC006_OlderSameAndUnreadableVersionsAreRefused(t *testing.T) {
	cases := []struct {
		name         string
		current, new string
		origin       string
		token        string
	}{
		{"older", "3.0.0", "2.0.0", "", launchproto.TokVersionNotNewer},
		{"same", "2.0.0", "2.0.0", "", launchproto.TokVersionNotNewer},
		{"unreadable", "1.0.0", "", "", launchproto.TokVersionUnread},
		{"older at install", "3.0.0", "2.0.0", launchproto.OriginInstall, launchproto.TokVersionNotNewer},
	}
	for _, c := range cases {
		h := newHarness(t)
		h.writeCurrent(c.current)
		h.startOld()
		p := h.stage(release{version: c.new, origin: c.origin})
		if c.new == "" {
			p.TargetVersion = "2.0.0"
			require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
		}
		h.tick()
		_, msg := h.status()
		tok, _ := launchproto.SplitMessage(msg)
		assert.Equal(t, c.token, tok, c.name)
		assert.Len(t, h.procs, 1, c.name+": no swap")
	}
}

func TestUpdateAC006_SameVersionIsAllowedForTheMove(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	h.startOld()
	h.stage(release{version: oldV, origin: launchproto.OriginInstall})
	h.tick()
	assert.Equal(t, launchproto.StateIdle, h.state().State, "the same file is a no-op in the move")
	assert.Equal(t, launchproto.ResultInstalled, h.state().Last.State)
}

func TestUpdateAC006_VersionMismatchIsRefused(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	h.startOld()
	p := h.stage(release{version: "3.0.0"})
	p.TargetVersion = newV // the request says 2.0.0, the file is 3.0.0
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
	h.tick()
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokVersionMismatch)
}

func TestUpdateAC007_OversizeAndDiskFullLeaveNoPartialFile(t *testing.T) {
	// A file over the limit.
	h := newHarness(t)
	h.writeCurrent(oldV)
	h.startOld()
	p := h.stage(release{version: newV})
	big := h.layout.StagedDir + "/" + "riot-agent"
	if h.cfg.GOOS == "windows" {
		big += ".exe"
	}
	f, err := os.OpenFile(big, os.O_WRONLY, 0)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(launchproto.MaxAgentBytes+1))
	f.Close()
	h.tick()
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokTooLarge)
	_ = p

	// A full disk when the incoming file is written.
	h2 := newHarness(t)
	h2.writeCurrent(oldV)
	h2.startOld()
	h2.eng.fault = func(pt string) error {
		if pt == "write-incoming" {
			return syscall.ENOSPC
		}
		return nil
	}
	h2.stage(release{version: newV})
	h2.tick()
	_, msg = h2.status()
	assert.Contains(t, msg, launchproto.TokNoSpace)
	assert.NoFileExists(t, h2.layout.IncomingPath)
	assert.Equal(t, []string{"riot-agent" + exeSuffix(h2)}, h2.listDir(h2.layout.ProgramDir), "no partial file remains")

	// The current agent cannot be copied.
	h3 := newHarness(t)
	h3.writeCurrent(oldV)
	old := h3.startOld()
	h3.eng.fault = func(pt string) error {
		if pt == "copy-previous" {
			return errors.New("input/output error")
		}
		return nil
	}
	h3.stage(release{version: newV})
	h3.tick()
	old.exit(0)
	h3.tick()
	_, msg = h3.status()
	assert.Contains(t, msg, launchproto.TokCopyFailed)
	assert.Equal(t, []string{"riot-agent" + exeSuffix(h3)}, h3.listDir(h3.layout.ProgramDir), "no partial file remains")
	assert.Equal(t, launchproto.StateIdle, h3.state().State)
}

func exeSuffix(h *harness) string {
	if h.cfg.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func TestUpdateAC008_SecondRequestDuringReadyAndTrialIsDropped(t *testing.T) {
	h := newHarness(t)
	oldSha, _ := runToCommit(h) // now in trial
	_ = oldSha
	before := h.state()
	h.stage(release{version: "3.0.0"})
	h.tick()
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FilePending), "a request outside idle is deleted")
	assert.Equal(t, before.Update.ID, h.state().Update.ID, "the first update is not disturbed")
	st, _ := h.status()
	assert.Equal(t, "accepted", st)

	// And during ready.
	h2 := newHarness(t)
	h2.writeCurrent(oldV)
	h2.startOld()
	p := h2.stage(release{version: newV})
	h2.tick()
	require.Equal(t, launchproto.StateReady, h2.state().State)
	h2.stage(release{version: "3.0.0"})
	h2.tick()
	assert.Equal(t, p.ID, h2.state().Update.ID)
	assert.Equal(t, launchproto.StateReady, h2.state().State)
}

func TestUpdateAC011_CrashingVersionRollsBackAfterThreeStarts(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	oldSha, p := runToCommit(h)
	h.lastProc().exit(1)
	h.tickFor(40 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	require.NotNil(t, got.Last)
	assert.Equal(t, launchproto.ResultError, got.Last.State)
	tok, _ := launchproto.SplitMessage(got.Last.Message)
	assert.Equal(t, launchproto.TokCrashed, tok)
	assert.Equal(t, newV, got.Failed.Version, "the failed version is remembered")
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath), "the previous version runs again")
	assert.Equal(t, oldV, got.Last.RunningVersion)
	assert.Equal(t, p.ID, got.Last.ID)
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokCrashed)
}

func TestUpdateAC011_ThreeStartsAtMost(t *testing.T) {
	h := newHarness(t)
	h.onStart = nil
	runToCommit(h)
	starts := 1
	for i := 0; i < 200 && h.state().State == launchproto.StateTrial; i++ {
		h.lastProc().exit(1)
		h.clock.Advance(time.Second)
		h.tick()
		starts = len(h.procs) - 1
	}
	assert.LessOrEqual(t, starts, 3, "at most three starts of the new version")
	assert.Equal(t, launchproto.StateIdle, h.state().State)
}

func TestUpdateAC012_SilentVersionRollsBackWithinTheConfirmationTime(t *testing.T) {
	h := newHarness(t)
	oldSha, _ := runToCommit(h)
	h.tickFor(280 * time.Second)
	assert.Equal(t, launchproto.StateTrial, h.state().State)
	h.tickFor(80 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	tok, _ := launchproto.SplitMessage(got.Last.Message)
	assert.Equal(t, launchproto.TokNoContact, tok)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
	assert.True(t, h.procs[1].done, "the silent version was stopped")
}

func TestUpdateAC013_NewVersionThatCannotStartIsRolledBack(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	old.exit(0)
	h.startErr = errors.New("not a valid application")
	h.tick() // swap
	h.tickFor(20 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	tok, _ := launchproto.SplitMessage(got.Last.Message)
	assert.Equal(t, launchproto.TokStartFailed, tok)
	assert.Equal(t, sha(agentBytes(t, oldV)), hashOrEmpty(h.layout.AgentPath))
}

func TestUpdateAC014_WrongVersionRollsBackAtOnce(t *testing.T) {
	h := newHarness(t)
	h.eng.skipVersionCheck = true // the only way to get an older genuine file past the preflight
	h.writeCurrent("3.0.0")
	old := h.startOld()
	p := h.stage(release{version: oldV}) // the file is 1.0.0 ...
	p.TargetVersion = newV               // ... offered as 2.0.0
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
	h.tick()
	old.exit(0)
	h.tick()
	h.clock.Advance(time.Second)
	h.tick()
	h.confirm(oldV) // the old file reports its own version
	h.clock.Advance(time.Second)
	h.tick()
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	tok, _ := launchproto.SplitMessage(got.Last.Message)
	assert.Equal(t, launchproto.TokWrongVersion, tok)
	assert.Equal(t, sha(agentBytes(t, "3.0.0")), hashOrEmpty(h.layout.AgentPath))
}

func TestUpdateAC014_OlderGenuineFileIsRefusedBeforeItStarts(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent("3.0.0")
	h.startOld()
	p := h.stage(release{version: oldV})
	p.TargetVersion = newV
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
	h.tick()
	_, msg := h.status()
	assert.Contains(t, msg, launchproto.TokVersionMismatch)
	assert.Len(t, h.procs, 1)
}

func TestUpdateAC015_ExitAfterContactIsNotConfirmed(t *testing.T) {
	h := newHarness(t)
	runToCommit(h)
	h.confirm(newV)
	h.tickFor(30 * time.Second)
	h.lastProc().exit(1)
	h.tickFor(5 * time.Second)
	st, _ := h.status()
	assert.Equal(t, "accepted", st, "no installed status after an exit within the settle time")
	assert.Equal(t, launchproto.StateTrial, h.state().State)
	assert.Nil(t, h.state().Last)
}

func TestUpdateAC018_RestoredVersionThatFailsIsRetriedWithPauseAtMost60s(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	runToCommit(h)
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second)
	require.Equal(t, launchproto.StateIdle, h.state().State)
	cur := hashOrEmpty(h.layout.AgentPath)
	var starts []time.Time
	h.lastProc().exit(1) // the restored agent fails as well
	for i := 0; i < 400 && len(starts) < 12; i++ {
		before := len(h.procs)
		h.clock.Advance(time.Second)
		h.tick()
		if len(h.procs) > before {
			starts = append(starts, h.clock.now)
			h.lastProc().exit(1)
		}
	}
	require.GreaterOrEqual(t, len(starts), 10)
	for i := 1; i < len(starts); i++ {
		assert.LessOrEqual(t, starts[i].Sub(starts[i-1]), 61*time.Second, "the pause is at most 60 seconds")
	}
	assert.Equal(t, cur, hashOrEmpty(h.layout.AgentPath), "no other swap happens")
	assert.Equal(t, newV, h.state().Failed.Version)
	assert.Equal(t, newV, envValue(h.specs[len(h.specs)-1].Env, launchproto.EnvFailedVersion), "the failed version is told to the agent")
}

func TestUpdateAC019_ThreeUpdatesLeaveOnePreviousAndNothingElse(t *testing.T) {
	h := newHarness(t)
	h.autoConfirmStarts()
	h.writeCurrent("1.0.0")
	h.startOld()
	for _, v := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		h.stage(release{version: v})
		h.tick()
		h.lastProc().exit(0)
		h.tick()
		for i := 0; i < 200 && h.state().State != launchproto.StateIdle; i++ {
			h.clock.Advance(time.Second)
			h.tick()
		}
		require.Equal(t, launchproto.ResultInstalled, h.state().Last.State, v)
		h.clock.Advance(5 * time.Second)
		h.tick()
	}
	assert.ElementsMatch(t, []string{"riot-agent" + exeSuffix(h), "riot-agent.previous" + exeSuffix(h)}, h.listDir(h.layout.ProgramDir))
	for _, n := range h.listDir(h.layout.LauncherDir) {
		assert.NotContains(t, []string{launchproto.DirStaged, launchproto.FilePending}, n, "no staged or request file remains")
	}
}

func TestUpdateAC022_ConfigAndIdentityStayByteForByte(t *testing.T) {
	h := newHarness(t)
	cfgBytes := []byte("server:\n  url: https://example.invalid\n")
	require.NoError(t, os.WriteFile(h.layout.ConfigPath, cfgBytes, 0o600))
	idPath := h.layout.DataRoot + "/id"
	require.NoError(t, os.WriteFile(idPath, []byte("device-1"), 0o600))
	h.crashNew()
	runToCommit(h)
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second) // rollback
	got, _ := os.ReadFile(h.layout.ConfigPath)
	assert.Equal(t, cfgBytes, got)
	id, _ := os.ReadFile(idPath)
	assert.Equal(t, "device-1", string(id))
}

func TestUpdateAC009_AgentIsRestartedAfterExitZeroAndOne(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	p := h.startOld()
	p.exit(0)
	h.tick()
	assert.Len(t, h.procs, 1, "the pause comes first")
	h.tickFor(2 * time.Second)
	require.Len(t, h.procs, 2, "an exit with code 0 is a stop; the agent runs again")
	h.lastProc().exit(1)
	h.tickFor(1 * time.Second)
	assert.Len(t, h.procs, 2, "the second pause is longer")
	h.tickFor(3 * time.Second)
	assert.Len(t, h.procs, 3, "an exit with code 1 starts it again")
}

func TestUpdateSEC005_NoSpaceAtEveryStateWriteDoesNotBlockTheRollback(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	oldSha, _ := runToCommit(h)
	h.eng.fault = func(pt string) error {
		if pt == "state-write" {
			return syscall.ENOSPC
		}
		return nil
	}
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath), "the previous version is back although no state could be written")
	h.eng.fault = nil
	h.tickFor(3 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State, "the result is stored later")
	assert.Equal(t, launchproto.ResultError, got.Last.State)
}

func TestUpdateSEC005_StartCountThatCannotBeStoredMeansRollbackWithoutStart(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	old.exit(0)
	h.tick() // swap, stored
	startsBefore := len(h.procs)
	h.eng.fault = func(pt string) error {
		if pt == "state-write" {
			return syscall.ENOSPC
		}
		return nil
	}
	h.clock.Advance(time.Second)
	h.tick()
	assert.Len(t, h.procs, startsBefore, "the new version is not started when its start cannot be counted")
	assert.Equal(t, sha(agentBytes(t, oldV)), hashOrEmpty(h.layout.AgentPath))
}

func TestUpdateSEC005_PreviousWithWrongHashIsNeverRestored(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	runToCommit(h)
	require.NoError(t, os.WriteFile(h.layout.PreviousPath, []byte("not the old agent"), 0o755))
	newSha := hashOrEmpty(h.layout.AgentPath)
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second)
	assert.Equal(t, newSha, hashOrEmpty(h.layout.AgentPath), "a file with the wrong hash is not moved over current")
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	assert.Contains(t, got.Last.Message, "no previous version could be restored")
}

func TestUpdateSEC005_FreshInstallWithoutPreviousEndsAsError(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.eng.Recover())
	p := h.stage(release{version: newV, origin: launchproto.OriginInstall})
	h.tick()
	h.tick() // swap: there is no current agent, so nothing is copied
	require.Equal(t, launchproto.StateTrial, h.state().State)
	assert.NoFileExists(t, h.layout.PreviousPath)
	for i := 0; i < 200 && h.state().State == launchproto.StateTrial; i++ {
		h.clock.Advance(time.Second)
		h.tick()
		if len(h.procs) > 0 && !h.lastProc().done {
			h.lastProc().exit(1)
		}
	}
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	assert.Equal(t, p.ID, got.Last.ID)
	assert.Contains(t, got.Last.Message, "no previous version could be restored")
	assert.NoFileExists(t, h.layout.PreviousPath, "no other file is ever restored")
}

// The rolled-back agent must run also while the result cannot be stored.
func TestUpdateSEC005_FullDiskStillStartsThePreviousAgent(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	oldSha, _ := runToCommit(h)
	h.eng.fault = func(pt string) error {
		if pt == "state-write" {
			return syscall.ENOSPC
		}
		return nil
	}
	h.onStart = nil
	h.lastProc().exit(1)
	h.tickFor(60 * time.Second)
	require.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
	assert.False(t, h.lastProc().done, "the previous agent runs although the disk is full")

	// The launcher starts again before the result could be stored.
	h.lastProc().done = true
	h.newEngine()
	require.NoError(t, h.eng.Recover())
	h.tickFor(3 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	assert.Equal(t, launchproto.ResultError, got.Last.State)
	assert.Equal(t, newV, got.Failed.Version, "the failed version is remembered")
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
}

// A machine that sleeps during a trial must not lose a good version, and the
// sleep must not count as the 60 seconds the new version has to stay up.
func TestUpdateAD006_MachineSleepDoesNotCountAsTrialTime(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	old := h.startOld()
	h.stage(release{version: newV})
	h.tick()
	old.exit(0)
	h.tickFor(3 * time.Second)
	require.Equal(t, launchproto.StateTrial, h.state().State)
	h.tickFor(20 * time.Second)

	h.clock.Advance(2 * time.Hour) // asleep before the first contact
	h.tick()
	require.Equal(t, launchproto.StateTrial, h.state().State, "the sleep is no reason to roll back")
	h.confirm(newV)
	h.tickFor(5 * time.Second)
	h.clock.Advance(2 * time.Hour) // asleep inside the settle time
	h.tick()
	require.Equal(t, launchproto.StateTrial, h.state().State, "the sleep is no proof that the version stays up")
	h.tickFor(60 * time.Second)
	got := h.state()
	assert.Equal(t, launchproto.StateIdle, got.State)
	assert.Equal(t, launchproto.ResultInstalled, got.Last.State)
}
