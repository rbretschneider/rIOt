package agent

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

func TestManagedAC001_AutomaticPathStagesHandsOffAndExitsAfterAccepted(t *testing.T) {
	h := newMgdHarness(t)
	var order []string
	h.answer = func(p launchproto.Pending) *maintenance.UpdateStatus {
		_, err := os.Stat(filepath.Join(filepath.Dir(h.a.inflight.file.path), "agent-update-handoff.json"))
		order = append(order, map[bool]string{true: "handoff-before-pending", false: "no-handoff"}[err == nil])
		return &maintenance.UpdateStatus{Version: 1, State: "accepted", SHA256: p.SHA256, UpdatedAt: p.RequestedAt}
	}
	require.True(t, h.runCheck(), "the agent exits after the launcher accepted")
	assert.Equal(t, []string{"handoff-before-pending"}, order, "staged files, hand-off, pending.json last")
	assert.Equal(t, []models.EventType{models.EventAgentUpdateAvail, models.EventAgentUpdateStarted}, h.eventTypes(),
		"available, then started after the download; completed only after the launcher's result")

	var p launchproto.Pending
	require.NoError(t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FilePending), &p))
	assert.Equal(t, launchproto.OriginAuto, p.Origin)
	assert.Equal(t, "2.0.0", p.TargetVersion)
	assert.Equal(t, "1.0.0", p.FromVersion)
	assert.Equal(t, sum(h.binary), p.SHA256)
	assert.Equal(t, 300, p.ConfirmSeconds, "the default confirmation time is five minutes")
	assert.True(t, launchproto.ValidID(p.ID))
	staged, err := os.ReadFile(filepath.Join(h.layout.StagedDir, filepath.Base(h.layout.AgentPath)))
	require.NoError(t, err)
	assert.Equal(t, h.binary, staged)

	var ho updateHandoff
	found, err := h.a.signedHandoffFile().Load(&ho)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, ho.Launcher, "the hand-off is marked for the launcher")
	assert.Equal(t, sum(h.binary), ho.SHA256)
	assert.Equal(t, "2.0.0", ho.ToVersion)
}

func TestManagedAC002_RefusalsAreReportedWithTheirReason(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *mgdHarness)
		words []string
	}{
		{"download differs from the signed list", func(h *mgdHarness) {
			h.listFor = []byte(sum([]byte("something else")) + "  " + h.asset + "\n")
		}, []string{"hash"}},
		{"list signed with another key", func(h *mgdHarness) { h.badKey = true }, []string{"signature"}},
		{"no signature", func(h *mgdHarness) { h.noSig = true }, []string{"not signed"}},
		{"no checksum list", func(h *mgdHarness) { h.noList = true }, []string{"checksum list"}},
		{"no entry for this system", func(h *mgdHarness) {
			h.listFor = []byte(sum(h.binary) + "  riot-agent-other-platform\n")
		}, []string{"entry"}},
		{"download over the limit", func(h *mgdHarness) { h.hugeBody = true }, []string{"too large"}},
	}
	for _, c := range cases {
		h := newMgdHarness(t)
		c.setup(h)
		assert.False(t, h.runCheck(), c.name+": the agent keeps running")
		fe := h.failedEvents()
		require.Len(t, fe, 1, c.name)
		assert.True(t, hasAll(fe[0].Message, c.words...), "%s: %q must name the reason", c.name, fe[0].Message)
		assert.NotContains(t, fe[0].Message, "hash_mismatch:", "the token is removed before the text is shown")
		assert.False(t, h.pendingExists(), c.name+": no request is left")
		assert.NoDirExists(t, h.layout.StagedDir, c.name+": no staged file remains")
	}
}

func TestManagedAC005_LauncherRefusalNamesTheFolder(t *testing.T) {
	h := newMgdHarness(t)
	h.answer = func(p launchproto.Pending) *maintenance.UpdateStatus {
		return &maintenance.UpdateStatus{Version: 1, State: "error", SHA256: p.SHA256, UpdatedAt: p.RequestedAt,
			Message: "unsafe_folder: unsafe folder /opt/riot/bin (group or other may write)"}
	}
	assert.False(t, h.runCheck())
	fe := h.failedEvents()
	require.Len(t, fe, 1)
	assert.Contains(t, fe[0].Message, "/opt/riot/bin", "the failed event names the folder")
	assert.NotContains(t, fe[0].Message, "unsafe_folder:")
}

func TestManagedAC024_SameRefusalIsToldOnceAcrossRestarts(t *testing.T) {
	h := newMgdHarness(t)
	h.badKey = true
	h.runCheck()
	h.runCheck()
	// the agent process restarts: a new Agent on the same files
	old := h.a
	h.a = &Agent{config: old.config, version: old.version, client: old.client, inflight: old.inflight,
		su: selfUpdateState{launcher: old.su.launcher, publicKey: old.su.publicKey}, pause: old.pause, restartHook: old.restartHook,
		updateStatusReader: old.updateStatusReader}
	h.runCheck()
	assert.Len(t, h.failedEvents(), 1, "one failed event for three refusals")
	assert.Equal(t, 1, countType(h.eventTypes(), models.EventAgentUpdateAvail), "no repeated available event either")
}

func countType(ts []models.EventType, want models.EventType) int {
	n := 0
	for _, t := range ts {
		if t == want {
			n++
		}
	}
	return n
}

func TestManagedAC024_ADifferentRefusalOfTheSameVersionIsReported(t *testing.T) {
	h := newMgdHarness(t)
	h.badKey = true
	h.runCheck()
	h.badKey = false
	h.noSig = true
	h.runCheck()
	assert.Len(t, h.failedEvents(), 2)
}

func TestManagedAC008_SecondUpdateWhileOneIsInProgressDoesNotStart(t *testing.T) {
	h := newMgdHarness(t)
	require.NoError(t, os.WriteFile(h.layout.StatePath(launchproto.FilePending), []byte("{}"), 0o600))
	status, msg := h.a.handleManagedUpdate(context.Background())
	assert.Equal(t, "error", status)
	assert.Contains(t, msg, "in progress")
	assert.FileExists(t, h.layout.StatePath(launchproto.FilePending), "the first request is not disturbed")

	require.NoError(t, os.Remove(h.layout.StatePath(launchproto.FilePending)))
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher),
		&launchproto.State{Version: 1, State: launchproto.StateTrial,
			Update: &launchproto.UpdateState{ID: launchproto.NewID(), ShaNew: sum([]byte("x"))}}))
	status, _ = h.a.handleManagedUpdate(context.Background())
	assert.Equal(t, "error", status, "a trial in progress blocks a second update")
}

func TestManagedAC020_RolledBackVersionIsNotTriedAgainButANewerOneIs(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher.failed = "2.0.0"
	assert.False(t, h.runCheck())
	assert.Empty(t, h.eventTypes(), "no event about a version that was rolled back")
	assert.False(t, h.pendingExists())

	h.latest = "2.0.1"
	assert.True(t, h.runCheck(), "a newer version is tried")
	assert.Contains(t, h.eventTypes(), models.EventAgentUpdateStarted)
}

func TestManagedAC021_CommandMayRetryAFailedVersion(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher.failed = "2.0.0"
	require.NoError(t, h.a.inflight.Put("cmd-1", inflightMarker{StartedAt: time.Now().UTC()}))
	ctx := context.WithValue(context.Background(), updateCommandIDKey{}, "cmd-1")
	status, msg := h.a.handleManagedUpdate(ctx)
	assert.Equal(t, "pending", status, msg)
	select {
	case <-h.restarts:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent must exit after the launcher accepted")
	}
	var ho updateHandoff
	_, err := h.a.signedHandoffFile().Load(&ho)
	require.NoError(t, err)
	assert.Equal(t, "cmd-1", ho.CommandID, "the command stays pending through the hand-off")
	assert.True(t, ho.Launcher)
}

func TestManagedAC023_CommandRefusalIsOneFinalError(t *testing.T) {
	h := newMgdHarness(t)
	h.badKey = true
	status, msg := h.a.handleManagedUpdate(context.Background())
	assert.Equal(t, "error", status)
	assert.Contains(t, msg, "signature")
	assert.Len(t, h.failedEvents(), 1)
}

func TestManagedAC025_UnmanagedAgentSendsNothingAndRefusesTheCommand(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher = &launcherMode{} // started without a launcher
	for i := 0; i < 4; i++ {
		h.runCheck()
	}
	assert.Equal(t, 0, h.checksCount(), "no check, no event")
	assert.Empty(t, h.eventTypes())
	assert.True(t, h.a.su.logged.Load(), "one log line was written")
	status, msg := h.a.handleTriggerUpdate(context.Background())
	assert.Equal(t, "error", status)
	assert.Equal(t, manualUpdateMessage, msg)
	assert.Contains(t, msg, "install script of the new release")
}

func TestManagedAC037_AutoUpdateOffInstallsNothing(t *testing.T) {
	h := newMgdHarness(t)
	off := false
	h.a.config.Agent.AutoUpdate = &off
	assert.False(t, h.runCheck())
	assert.Equal(t, 0, h.checksCount())
	assert.False(t, h.pendingExists())
}

func TestManagedAC037_DevBuildIsLeftAlone(t *testing.T) {
	h := newMgdHarness(t)
	h.a.version = "dev"
	assert.False(t, h.runCheck())
	assert.Equal(t, 0, h.checksCount())
}

func TestManagedAC026_LauncherSaysNoMeansNoUpdate(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher.selfUpdate = false
	h.a.su.launcher.reason = models.SelfUpdateReasonUnsafeFolder
	h.a.su.launcher.detail = "/opt/riot: writable"
	assert.False(t, h.runCheck())
	assert.Equal(t, 0, h.checksCount())
	status, msg := h.a.handleManagedUpdate(context.Background())
	assert.Equal(t, "error", status)
	assert.Contains(t, msg, "unsafe_folder")
}

func TestManagedAC023_WatcherSendsOneCompletedAfterTheLauncherInstalled(t *testing.T) {
	h := newMgdHarness(t)
	sha := sum(h.binary)
	at := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, h.a.persistSignedHandoff(updateHandoff{SHA256: sha, RequestedAt: at, Launcher: true,
		AttemptID: "abc123", FromVersion: "1.0.0", ToVersion: "2.0.0"}))
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileStatus),
		&maintenance.UpdateStatus{Version: 1, State: "installed", SHA256: sha, UpdatedAt: at.Add(time.Second)}))
	h.a.maintenanceClient = &maintenanceClient{wait: func(context.Context) error { return context.Canceled }}
	h.a.recoverAutomaticSignedHandoff()
	h.a.cmdWG.Wait()
	assert.Equal(t, []models.EventType{models.EventAgentUpdateCompleted}, h.eventTypes(), "exactly one completed event")
	h.a.recoverAutomaticSignedHandoff()
	h.a.cmdWG.Wait()
	assert.Len(t, h.eventTypes(), 1, "a reported hand-off is not reported again")
}

func TestManagedAC011_RollbackIsOneFailedEventWithBothVersions(t *testing.T) {
	h := newMgdHarness(t)
	sha := sum(h.binary)
	at := time.Now().UTC().Add(-time.Minute)
	require.NoError(t, h.a.persistSignedHandoff(updateHandoff{SHA256: sha, RequestedAt: at, Launcher: true,
		AttemptID: "abc123", FromVersion: "1.0.0", ToVersion: "2.0.0"}))
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileStatus),
		&maintenance.UpdateStatus{Version: 1, State: "error", SHA256: sha, UpdatedAt: at.Add(time.Second),
			Message: "crashed: the new version ended after each of its allowed starts"}))
	h.a.maintenanceClient = &maintenanceClient{wait: func(context.Context) error { return context.Canceled }}
	h.a.recoverAutomaticSignedHandoff()
	h.a.cmdWG.Wait()
	fe := h.failedEvents()
	require.Len(t, fe, 1)
	assert.Contains(t, fe[0].Message, "2.0.0", "the failed version")
	assert.Contains(t, fe[0].Message, "1.0.0", "the running version")
	assert.Contains(t, fe[0].Message, "ended after each of its allowed starts")
	assert.NotContains(t, fe[0].Message, "crashed:")
	assert.Equal(t, "1.0.0", fe[0].FromVersion)
	assert.Equal(t, "2.0.0", fe[0].ToVersion)
}

func TestManagedAD010_WatcherGivesUpWhenTheLauncherGivesNoResult(t *testing.T) {
	h := newMgdHarness(t)
	sha := sum(h.binary)
	at := time.Now().UTC()
	require.NoError(t, h.a.persistSignedHandoff(updateHandoff{SHA256: sha, RequestedAt: at, Launcher: true,
		AttemptID: "abc", FromVersion: "1.0.0", ToVersion: "2.0.0"}))
	h.a.su.watchDeadline = func() time.Time { return time.Now().Add(-time.Second) }
	h.a.maintenanceClient = &maintenanceClient{wait: func(context.Context) error { return nil }}
	h.a.recoverAutomaticSignedHandoff()
	h.a.cmdWG.Wait()
	fe := h.failedEvents()
	require.Len(t, fe, 1)
	assert.Contains(t, fe[0].Message, "the launcher gave no result; running version 1.0.0")
}

func TestManagedAD010_HandoffOfAnOldAgentIsRemovedWithoutAnEvent(t *testing.T) {
	h := newMgdHarness(t)
	require.NoError(t, h.a.persistSignedHandoff(updateHandoff{SHA256: sum(h.binary), RequestedAt: time.Now().UTC()}))
	h.a.recoverAutomaticSignedHandoff()
	h.a.cmdWG.Wait()
	assert.Empty(t, h.eventTypes())
	found, _ := h.a.signedHandoffFile().Load(&updateHandoff{})
	assert.False(t, found, "the old hand-off is removed")
}

func TestManagedAC007_NoSpaceIsRecognised(t *testing.T) {
	assert.True(t, isNoSpaceError(&os.PathError{Op: "write", Err: errNoSpace()}))
	assert.False(t, isNoSpaceError(os.ErrPermission))
}

func TestManagedAC038_ManagedUninstallAsksTheLauncherAndReportsItsAnswer(t *testing.T) {
	h := newMgdHarness(t)
	h.a.pause = func(ctx context.Context, d time.Duration) bool {
		var req launchproto.UninstallRequest
		if launchproto.ReadJSON(h.layout.StatePath(launchproto.FileUninstall), &req) == nil {
			require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstallRes),
				launchproto.UninstallResult{Version: 1, ID: req.ID, State: launchproto.UninstallDone}))
		}
		return true
	}
	status, msg := h.a.handleUninstall()
	assert.Equal(t, "success", status, msg)

	h2 := newMgdHarness(t)
	h2.a.pause = func(ctx context.Context, d time.Duration) bool {
		var req launchproto.UninstallRequest
		if launchproto.ReadJSON(h2.layout.StatePath(launchproto.FileUninstall), &req) == nil {
			require.NoError(t, launchproto.WriteJSON(h2.layout.StatePath(launchproto.FileUninstallRes),
				launchproto.UninstallResult{Version: 1, ID: req.ID, State: "error", Message: "the start entry could not be removed"}))
		}
		return true
	}
	status, msg = h2.a.handleUninstall()
	assert.Equal(t, "error", status)
	assert.Contains(t, msg, "the start entry could not be removed", "an uninstall that cannot finish says so")
}

func TestManagedAC038_UnmanagedUninstallRemovesTheEntryFirstAndBootoutLast(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher = &launcherMode{}
	var steps []string
	h.a.su.removeEntry = func() error { steps = append(steps, "entry"); return nil }
	h.a.su.removeAll = func(string) error {
		if len(steps) == 0 || steps[len(steps)-1] != "files" {
			steps = append(steps, "files")
		}
		return nil
	}
	h.a.su.bootout = func() error { steps = append(steps, "bootout"); return nil }
	h.a.su.exit = func(c int) { steps = append(steps, "exit") }
	h.a.performUnmanagedUninstall()
	assert.Equal(t, []string{"entry", "files", "bootout", "exit"}, steps, "entry first, launchd job last")

	steps = nil
	h.a.su.removeEntry = func() error { steps = append(steps, "entry"); return os.ErrPermission }
	h.a.performUnmanagedUninstall()
	assert.Equal(t, []string{"entry"}, steps, "nothing is deleted when the entry cannot be removed")
}

func TestManagedSEC_UnmanagedUninstallRefusesToRunForRealInATestBinary(t *testing.T) {
	h := newMgdHarness(t)
	h.a.su.launcher = &launcherMode{}
	h.a.performUnmanagedUninstall() // no seams: must return, not remove anything
}

// A refusal of the launcher is told by the running agent. The hand-off must not
// stay: it would block the next automatic check and be told again after a restart.
func TestManagedAC024_LauncherRefusalLeavesNoHandoff(t *testing.T) {
	h := newMgdHarness(t)
	good := h.answer
	h.answer = func(p launchproto.Pending) *maintenance.UpdateStatus {
		return &maintenance.UpdateStatus{Version: 1, State: "error", SHA256: p.SHA256, UpdatedAt: p.RequestedAt,
			Message: "no_space: not enough disk space for the new agent"}
	}
	assert.False(t, h.runCheck())
	require.Len(t, h.failedEvents(), 1)
	found, err := h.a.signedHandoffFile().Load(&updateHandoff{})
	require.NoError(t, err)
	assert.False(t, found, "no hand-off remains")
	h.a.recoverAutomaticSignedHandoff() // what a restart does
	h.a.cmdWG.Wait()
	assert.Len(t, h.failedEvents(), 1, "the refusal is not told again")

	h.answer = good
	assert.True(t, h.runCheck(), "the next check tries again once the cause is gone")
}

// uninstallUnderLock sends agent_uninstall through the real command path while
// another command holds the host lock.
func uninstallUnderLock(t *testing.T, managed bool, holderAction string) (*lifecycleHarness, models.CommandResult) {
	t.Helper()
	h := newLifecycleHarness(t)
	layout := launchproto.LayoutIn(runtime.GOOS, t.TempDir())
	require.NoError(t, os.MkdirAll(layout.LauncherDir, 0o700))
	if managed {
		h.a.su.launcher = &launcherMode{managed: true, selfUpdate: true, layout: layout, launchID: launchproto.NewID(), version: "1.0.0"}
	}
	h.a.pause = func(ctx context.Context, d time.Duration) bool {
		var req launchproto.UninstallRequest
		if launchproto.ReadJSON(layout.StatePath(launchproto.FileUninstall), &req) == nil {
			require.NoError(t, launchproto.WriteJSON(layout.StatePath(launchproto.FileUninstallRes),
				launchproto.UninstallResult{Version: 1, ID: req.ID, State: launchproto.UninstallDone}))
		}
		return true
	}
	_, _, ok := h.a.locks.TryLockAll([]string{models.TargetKeyHost}, "automatic-agent-update", holderAction)
	require.True(t, ok)
	h.submit(idA, models.ActionAgentUninstall, nil)
	h.wait()
	return h, h.resultFor(idA)
}

// FR-037: an uninstall works while an update is on trial. The end-to-end jobs
// found that the lock of the update refused it.
func TestManagedAC038_UninstallTakesTheLockFromARunningUpdate(t *testing.T) {
	h, r := uninstallUnderLock(t, true, models.ActionAgentUpdate)
	assert.Equal(t, "success", r.Status, r.Message)
	_, held := h.a.locks.Holder(models.TargetKeyHost)
	assert.False(t, held, "the lock is free after the command, whoever held it before")
	h.a.locks.Unlock([]string{models.TargetKeyHost}, "automatic-agent-update") // the update's late release does no harm
}

func TestManagedAC038_UninstallWaitsForEverythingElse(t *testing.T) {
	for name, c := range map[string]struct {
		managed bool
		holder  string
	}{
		"a reboot holds the lock":           {true, models.ActionReboot},
		"no launcher, as on Linux (AC-039)": {false, models.ActionAgentUpdate},
	} {
		t.Run(name, func(t *testing.T) {
			h, r := uninstallUnderLock(t, c.managed, c.holder)
			assert.Equal(t, "error", r.Status)
			assert.Equal(t, models.ReasonConflict, r.Reason)
			holder, held := h.a.locks.Holder(models.TargetKeyHost)
			assert.True(t, held)
			assert.Equal(t, "automatic-agent-update", holder.CmdID, "the holder keeps its lock")
		})
	}
}
