package launcher

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// ---------------- AC-006, SEC-010: the embedded version ----------------

func TestEmbeddedAC006_ReadsTheVersionOfARealBuild(t *testing.T) {
	v, err := EmbeddedVersion(agentBytes(t, "7.8.9"))
	require.NoError(t, err)
	assert.Equal(t, "7.8.9", v)
	_, err = EmbeddedVersion(agentBytes(t, ""))
	assert.Error(t, err, "a build without -ldflags has no readable version")
}

func TestEmbeddedSEC010_ExactlyOneAssignmentInTheFormXYZ(t *testing.T) {
	cases := []struct {
		flags, want string
		bad         bool
	}{
		{"-s -w -X main.version=2.91.0", "2.91.0", false},
		{"-X main.version=2.91.0 -s", "2.91.0", false},
		{"-X=main.version=1.2.3", "1.2.3", false},
		{`-X 'main.version=1.2.3'`, "1.2.3", false},
		{"-X main.version=1.2.3 -X main.version=1.2.4", "", true},
		{"-s -w", "", true},
		{"-X main.version=v1.2.3", "", true},
		{"-X main.version=1.2", "", true},
		{"-X main.version=1.2.3-rc1", "", true},
		{"-X main.other=1.2.3", "", true},
	}
	for _, c := range cases {
		got, err := versionFromLdflags(c.flags)
		if c.bad {
			assert.Error(t, err, c.flags)
		} else {
			require.NoError(t, err, c.flags)
			assert.Equal(t, c.want, got, c.flags)
		}
	}
}

func TestEmbeddedSEC010_GarbageIsARefusalNotAPanic(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("hello"), bytes.Repeat([]byte{0x7f, 'E', 'L', 'F'}, 100), []byte("MZ\x90\x00")} {
		assert.NotPanics(t, func() {
			_, err := EmbeddedVersion(b)
			assert.Error(t, err)
		})
	}
}

// ---------------- SEC-011: production values ----------------

func TestConfigSEC011_ProductionValuesAreFixed(t *testing.T) {
	c := ProductionConfig(launchproto.LayoutIn(runtime.GOOS, t.TempDir()), "1.2.3")
	assert.Equal(t, time.Second, c.Tick)
	assert.Equal(t, 60*time.Second, c.Settle)
	assert.Equal(t, 120*time.Second, c.HandoverWait)
	assert.Equal(t, time.Second, c.PauseMin)
	assert.Equal(t, 60*time.Second, c.PauseMax)
	assert.Equal(t, 3, c.MaxStarts)
	assert.Equal(t, int64(5<<20), c.LogMaxBytes)
	assert.Equal(t, 10*time.Second, c.StoreEvery)
	assert.Equal(t, 10, c.RenameRetries)
	assert.Equal(t, "1.2.3", c.Version)
	assert.Equal(t, runtime.GOOS, c.GOOS)
	assert.Equal(t, runtime.GOARCH, c.GOARCH)
	// The release key of the production dependencies is the compiled-in one.
	d := NewDeps(c, nil)
	pub, err := d.PublicKey()
	want, werr := releasekey.PublicKey()
	assert.Equal(t, werr, err)
	assert.Equal(t, want, pub)
	// Seams that skip a check exist only as unexported fields.
	e := NewEngine(c, d)
	assert.False(t, e.skipVersionCheck)
	assert.Nil(t, e.fault)
}

// ---------------- AD-008 / SEC-002: the environment of a start ----------------

func TestEnvAD008_InheritedLauncherVariablesAreReplaced(t *testing.T) {
	c := ProductionConfig(launchproto.LayoutIn("windows", t.TempDir()), "1.2.3")
	c.GOOS = "windows" // the rule for PROGRAMDATA, tested on every system
	base := []string{"PATH=x", "RIOT_LAUNCHER_SELF_UPDATE=yes", "riot_launcher_reason=forged", "PROGRAMDATA=C:\\Evil"}
	env := BuildEnv(base, c, strings.Repeat("a", 32), false, "unsafe_folder", "/x: writable", "2.0.0")
	assert.Equal(t, "no", envValue(env, launchproto.EnvSelfUpdate))
	assert.Equal(t, "unsafe_folder", envValue(env, launchproto.EnvReason))
	assert.Equal(t, "2.0.0", envValue(env, launchproto.EnvFailedVersion))
	assert.Equal(t, "1", envValue(env, launchproto.EnvProtocol))
	assert.Equal(t, c.Layout.ProgramData, envValue(env, "PROGRAMDATA"), "PROGRAMDATA comes from the known folder, not the inherited value")
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), launchproto.EnvSelfUpdate+"=") {
			n++
		}
	}
	assert.Equal(t, 1, n, "an inherited value never survives")
	ok := BuildEnv(nil, c, strings.Repeat("b", 32), true, "", "", "")
	assert.Equal(t, "yes", envValue(ok, launchproto.EnvSelfUpdate))
	assert.Empty(t, envValue(ok, launchproto.EnvFailedVersion))
}

func TestEnvAC026_UnsafeFolderIsToldToTheAgent(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	h.trustErr = &trustpath.Violation{Path: "/opt/riot", Reason: "writable"}
	h.startOld()
	assert.Equal(t, "no", envValue(h.specs[0].Env, launchproto.EnvSelfUpdate))
	assert.Equal(t, launchproto.TokUnsafeFolder, envValue(h.specs[0].Env, launchproto.EnvReason))
	assert.Contains(t, envValue(h.specs[0].Env, launchproto.EnvDetail), "/opt/riot", "the path is in the detail, which is logged and not sent")
}

// ---------------- AD-006: confirmation needs the right start ----------------

func TestTrialAC015_ConfirmationOfAnotherStartDoesNotCount(t *testing.T) {
	h := newHarness(t)
	runToCommit(h)
	writeConfirm(t, h.layout, strings.Repeat("c", 32), h.lastProc().pid, newV)
	h.tickFor(70 * time.Second)
	assert.Equal(t, launchproto.StateTrial, h.state().State, "a wrong launch ID is ignored")
	writeConfirm(t, h.layout, envValue(h.specs[len(h.specs)-1].Env, launchproto.EnvLaunchID), h.lastProc().pid+1, newV)
	h.tickFor(70 * time.Second)
	assert.Equal(t, launchproto.StateTrial, h.state().State, "a wrong PID is ignored")
}

func TestTrialAC016_LauncherKilledDuringTrialGoodVersionCommits(t *testing.T) {
	h := newHarness(t)
	runToCommit(h)
	h.confirm(newV)
	h.tickFor(10 * time.Second)
	h.lastProc().done = true // the agent died with the launcher
	h.newEngine()
	h.autoConfirmStarts()
	require.NoError(t, h.eng.Recover())
	assert.Equal(t, 1, h.state().Update.Starts, "the start count survives the restart")
	h.tickFor(130 * time.Second)
	assert.Equal(t, launchproto.ResultInstalled, h.state().Last.State)
}

func TestTrialAC016_LauncherKilledDuringTrialBadVersionRollsBack(t *testing.T) {
	h := newHarness(t)
	h.crashNew()
	oldSha, _ := runToCommit(h)
	h.newEngine()
	h.crashNew()
	require.NoError(t, h.eng.Recover())
	h.tickFor(60 * time.Second)
	assert.Equal(t, launchproto.ResultError, h.state().Last.State)
	assert.Equal(t, oldSha, hashOrEmpty(h.layout.AgentPath))
}

// ---------------- AC-038: uninstall ----------------

func TestUninstallAC038_IdleRemovesEntryFirstThenEverything(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	p := h.startOld()
	require.NoError(t, os.MkdirAll(h.layout.BackupDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(h.layout.BackupDir, "old.plist"), []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(h.layout.OldAgentPath, []byte("old"), 0o755))
	require.NoError(t, os.WriteFile(h.layout.ConfigPath, []byte("c"), 0o600))
	order := []string{}
	h.eng.d.RemoveEntry = func() error {
		_, err := os.Stat(h.layout.AgentPath)
		order = append(order, map[bool]string{true: "entry-before-files", false: "entry-after-files"}[err == nil])
		return nil
	}
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstall),
		launchproto.UninstallRequest{Version: 1, ID: launchproto.NewID(), RequestedAt: h.clock.now}))
	err := h.eng.Tick()
	assert.ErrorIs(t, err, errUninstalled)
	assert.Equal(t, []string{"entry-before-files"}, order, "the start entry goes before anything is stopped or deleted")
	assert.True(t, p.done, "the agent is stopped")
	assert.True(t, h.exited)
	assert.Equal(t, 0, h.exitCode)
	for _, gone := range []string{h.layout.AgentPath, h.layout.PreviousPath, h.layout.BackupDir, h.layout.OldAgentPath, h.layout.ConfigPath, h.layout.LogDir} {
		assert.NoFileExists(t, gone)
	}
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FileUninstall), "the request is removed")
}

func TestUninstallAC038_DuringTrialDoesNotRollBack(t *testing.T) {
	h := newHarness(t)
	runToCommit(h)
	newProc := h.lastProc()
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstall),
		launchproto.UninstallRequest{Version: 1, ID: launchproto.NewID(), RequestedAt: h.clock.now}))
	assert.ErrorIs(t, h.eng.Tick(), errUninstalled)
	assert.True(t, newProc.done)
	assert.NoFileExists(t, h.layout.AgentPath, "no agent file stays, and the old one is not restored")
	assert.NoFileExists(t, h.layout.PreviousPath)
}

func TestUninstallAC038_EntryThatCannotBeRemovedStopsNothing(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	p := h.startOld()
	h.entryErr = errors.New("access denied")
	id := launchproto.NewID()
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstall),
		launchproto.UninstallRequest{Version: 1, ID: id, RequestedAt: h.clock.now}))
	require.NoError(t, h.eng.Tick())
	var res launchproto.UninstallResult
	require.NoError(t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FileUninstallRes), &res))
	assert.Equal(t, id, res.ID)
	assert.Equal(t, launchproto.UninstallErrorText, res.State)
	assert.Contains(t, res.Message, "access denied")
	assert.False(t, p.done, "nothing is stopped")
	assert.FileExists(t, h.layout.AgentPath, "nothing is deleted")
	assert.False(t, h.exited)
}

func TestUninstallSEC012_WaitReportsUninstalledWithItsOwnExitCode(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileUninstall),
		launchproto.UninstallRequest{Version: 1, ID: launchproto.NewID(), RequestedAt: h.clock.now}))
	var out, errb bytes.Buffer
	code := RunCLI([]string{"wait", "--id", launchproto.NewID(), "--timeout", "30"}, &out, &errb, h.cfg, h.deps())
	assert.Equal(t, ExitUninstalled, code)
	assert.Equal(t, 13, ExitUninstalled)
}

// ---------------- AC-040, SEC-006: logs ----------------

func TestLogsAC040_FiftyMiBWithRestartsStaysWithinBounds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	const max = 5 << 20
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	for restart := 0; restart < 5; restart++ {
		l := NewRotatingLog(path, max, nil)
		for written := 0; written < 10<<20; written += len(chunk) {
			n, err := l.Write(chunk)
			require.NoError(t, err)
			require.Equal(t, len(chunk), n)
		}
		l.Close()
		for _, p := range []string{path, path + ".1"} {
			if fi, err := os.Stat(p); err == nil {
				assert.LessOrEqual(t, fi.Size(), int64(max), "%s stays within 5 MiB", p)
			}
		}
	}
	es, _ := os.ReadDir(dir)
	assert.Len(t, es, 2, "one log and one old file")
}

func TestLogsSEC006_NothingIsWrittenOutsideTheLogFolder(t *testing.T) {
	dir := t.TempDir()
	// An unsafe folder: lines are dropped, nothing is created.
	l := NewRotatingLog(filepath.Join(dir, "a.log"), 1024, func() error { return errors.New("unsafe") })
	n, err := l.Write([]byte("line\n"))
	assert.NoError(t, err, "a log problem never fails the writer")
	assert.Equal(t, 5, n)
	assert.NoFileExists(t, filepath.Join(dir, "a.log"))

	// A log file that is a link: the target is not written.
	target := filepath.Join(dir, "target")
	require.NoError(t, os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "b.log")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	l2 := NewRotatingLog(link, 1024, nil)
	defer l2.Close()
	_, _ = l2.Write([]byte("evil\n"))
	got, _ := os.ReadFile(target)
	assert.Equal(t, "keep", string(got), "the link target is untouched")

	// The old file as a link is replaced, not followed.
	old := filepath.Join(dir, "c.log.1")
	require.NoError(t, os.Symlink(target, old))
	l3 := NewRotatingLog(filepath.Join(dir, "c.log"), 10, nil)
	defer l3.Close()
	_, _ = l3.Write([]byte("123456789"))
	_, _ = l3.Write([]byte("abcdefghi"))
	got, _ = os.ReadFile(target)
	assert.Equal(t, "keep", string(got), "rotation does not write through a link")
}

func TestLogsAC040_AFlooredLineIsCutToTheBound(t *testing.T) {
	l := NewRotatingLog(filepath.Join(t.TempDir(), "x.log"), 100, nil)
	n, _ := l.Write(bytes.Repeat([]byte("y"), 1000))
	assert.Equal(t, 1000, n)
	l.Close()
}

// ---------------- AD-008: one instance ----------------

func TestLockAD008_SecondLauncherCannotTakeTheLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "launcher.lock")
	release, err := acquireLock(p)
	require.NoError(t, err)
	_, err = acquireLock(p)
	assert.ErrorIs(t, err, errLocked, "the second launcher is refused")
	release()
	release2, err := acquireLock(p)
	require.NoError(t, err, "the lock is free again after release")
	release2()
}

// A rotation that cannot rename the file (here: the old file is a folder that is
// not empty) must neither end the launcher nor let the log grow.
func TestLogsAC040_AFailedRotationStaysBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")
	require.NoError(t, os.MkdirAll(filepath.Join(path+".1", "x"), 0o700))
	l := NewRotatingLog(path, 1000, nil)
	defer l.Close()
	for i := 0; i < 200; i++ {
		n, err := l.Write(bytes.Repeat([]byte("z"), 100))
		require.NoError(t, err)
		require.Equal(t, 100, n)
		fi, err := os.Stat(path)
		require.NoError(t, err)
		require.LessOrEqual(t, fi.Size(), int64(1100), "the limit plus one line at most")
	}
}
