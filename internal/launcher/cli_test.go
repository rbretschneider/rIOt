package launcher

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

type relDir struct {
	dir, asset, launcher, script, scriptFile string
}

// makeRelease writes a signed release folder: the agent, a stand-in launcher,
// checksums.txt and its signature. The script file lies outside of it.
func makeRelease(t *testing.T, h *harness, version string) relDir {
	t.Helper()
	r := relDir{dir: filepath.Join(t.TempDir(), "rel"), asset: AssetName(h.cfg.GOOS, h.cfg.GOARCH),
		launcher: "riot-launcher-test", script: "install-test.sh"}
	require.NoError(t, os.MkdirAll(r.dir, 0o700))
	agent := agentBytes(t, version)
	require.NoError(t, os.WriteFile(filepath.Join(r.dir, r.asset), agent, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(r.dir, r.launcher), []byte("launcher bytes"), 0o600))
	r.scriptFile = filepath.Join(t.TempDir(), "install.sh")
	require.NoError(t, os.WriteFile(r.scriptFile, []byte("script bytes"), 0o600))
	list := sha(agent) + "  " + r.asset + "\n" + sha([]byte("launcher bytes")) + "  " + r.launcher + "\n" + sha([]byte("script bytes")) + "  " + r.script + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(r.dir, "checksums.txt"), []byte(list), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(r.dir, "checksums.txt.sig"), []byte(releasekey.SignChecksums(h.priv, []byte(list))), 0o600))
	return r
}

func (h *harness) cli(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := RunCLI(args, &out, &errb, h.cfg, h.deps())
	return code, out.String(), errb.String()
}

// ---------------- verify ----------------

func TestCLIAC033_VerifyChecksSignatureAndThreeHashes(t *testing.T) {
	h := newHarness(t)
	r := makeRelease(t, h, newV)
	args := []string{"verify", "--dir", r.dir, "--agent-asset", r.asset, "--launcher-asset", r.launcher, "--script-file", r.scriptFile, "--script-asset", r.script}
	code, out, _ := h.cli(args...)
	assert.Equal(t, ExitOK, code)
	assert.Contains(t, out, "verified")

	for _, c := range []struct{ name, file string }{
		{"the agent", filepath.Join(r.dir, r.asset)},
		{"the launcher", filepath.Join(r.dir, r.launcher)},
		{"the script", r.scriptFile},
		{"the checksum list", filepath.Join(r.dir, "checksums.txt")},
		{"the signature", filepath.Join(r.dir, "checksums.txt.sig")},
	} {
		orig, err := os.ReadFile(c.file)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(c.file, append(append([]byte(nil), orig...), 'x'), 0o600))
		code, _, errs := h.cli(args...)
		assert.Equal(t, ExitVerify, code, "changed %s must fail with exit 3 (%s)", c.name, errs)
		require.NoError(t, os.WriteFile(c.file, orig, 0o600))
	}
	assert.Equal(t, ExitUsage, func() int { c, _, _ := h.cli("verify", "--dir", r.dir); return c }())
}

// ---------------- version ----------------

func TestCLIAC006_VersionOfAnAgentFile(t *testing.T) {
	h := newHarness(t)
	p := filepath.Join(t.TempDir(), "agent")
	require.NoError(t, os.WriteFile(p, agentBytes(t, "4.5.6"), 0o755))
	code, out, _ := h.cli("version", "--agent", p)
	assert.Equal(t, ExitOK, code)
	assert.Equal(t, "4.5.6", strings.TrimSpace(out))
	require.NoError(t, os.WriteFile(p, []byte("not a program"), 0o755))
	code, _, _ = h.cli("version", "--agent", p)
	assert.Equal(t, ExitInternal, code)
	code, out, _ = h.cli("version")
	assert.Equal(t, ExitOK, code)
	assert.Equal(t, "9.0.0", strings.TrimSpace(out))
}

// ---------------- check ----------------

func TestCLISEC001_CheckExitCodesAndModes(t *testing.T) {
	h := newHarness(t)
	var seen []trustpath.Options
	d := h.deps()
	d.Trust = func(o trustpath.Options) error {
		seen = append(seen, o)
		return h.trustErr
	}
	var out, errb bytes.Buffer
	assert.Equal(t, ExitOK, RunCLI([]string{"check"}, &out, &errb, h.cfg, d))
	assert.Equal(t, ExitOK, RunCLI([]string{"check", "--before-install"}, &out, &errb, h.cfg, d))
	require.Len(t, seen, 2)
	assert.False(t, seen[0].BeforeInstall)
	assert.True(t, seen[1].BeforeInstall, "--before-install passes the pre-install mode")

	h.trustErr = &trustpath.Violation{Path: `C:\ProgramData\riot`, Reason: "owned by someone else"}
	out.Reset()
	code := RunCLI([]string{"check", "--before-install"}, &out, &errb, h.cfg, d)
	assert.Equal(t, ExitUnsafe, code)
	assert.Contains(t, out.String(), `C:\ProgramData\riot`, "the offending path is printed on stdout")
	assert.Contains(t, out.String(), "owned by someone else")
}

// ---------------- stage ----------------

func TestCLIAD014_StagePrintsStagedIdAndTheLauncherAcceptsIt(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(oldV)
	r := makeRelease(t, h, newV)
	code, out, errs := h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset)
	require.Equal(t, ExitOK, code, errs)
	fields := strings.Fields(out)
	require.Len(t, fields, 2)
	assert.Equal(t, "staged", fields[0])
	assert.True(t, launchproto.ValidID(fields[1]), "the id is 32 hex characters")
	var p launchproto.Pending
	require.NoError(t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FilePending), &p))
	assert.Equal(t, launchproto.OriginInstall, p.Origin)
	assert.Equal(t, newV, p.TargetVersion)
	assert.Equal(t, oldV, p.FromVersion)

	require.NoError(t, h.eng.Recover())
	h.tick()
	assert.Equal(t, launchproto.StateTrial, h.state().State, "the launcher accepts what stage staged and swaps at once: no agent runs yet")
}

func TestCLIAD014_StageSameFilePrintsSame(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(newV)
	r := makeRelease(t, h, newV)
	code, out, _ := h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset)
	assert.Equal(t, ExitOK, code)
	assert.Equal(t, "same", strings.TrimSpace(out))
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FilePending))
}

func TestCLIAD014_StageCopiesTheInstalledAgentOnlyWhenItIsSafe(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, os.WriteFile(h.layout.OldAgentPath, agentBytes(t, oldV), 0o755))
	r := makeRelease(t, h, newV)
	code, out, errs := h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset, "--installed", h.layout.OldAgentPath)
	require.Equal(t, ExitOK, code, errs)
	assert.True(t, strings.HasPrefix(out, "staged "))
	assert.Equal(t, sha(agentBytes(t, oldV)), hashOrEmpty(h.layout.AgentPath), "the former agent becomes the current one")
	assert.NotContains(t, errs, "warning")
}

func TestCLISEC004_UnsafeOrLinkedInstalledAgentIsNeverCopied(t *testing.T) {
	// a folder an ordinary user can write
	h := newHarness(t)
	require.NoError(t, os.WriteFile(h.layout.OldAgentPath, agentBytes(t, oldV), 0o755))
	h.trustErr = &trustpath.Violation{Path: filepath.Dir(h.layout.OldAgentPath), Reason: "group or other may write"}
	r := makeRelease(t, h, newV)
	d := h.deps()
	d.Trust = func(trustpath.Options) error { return nil } // the launcher folders are fine
	var out, errb bytes.Buffer
	code := RunCLI([]string{"stage", "--dir", r.dir, "--agent-asset", r.asset, "--installed", h.layout.OldAgentPath}, &out, &errb, h.cfg, d)
	assert.Equal(t, ExitOK, code, "the move goes on without a former agent")
	assert.Contains(t, errb.String(), "warning:", "one warning on stderr")
	assert.Equal(t, 1, strings.Count(errb.String(), "warning:"))
	assert.NoFileExists(t, h.layout.AgentPath, "the unchecked file is not copied")
	assert.True(t, strings.HasPrefix(out.String(), "staged "))

	// a link, even when every folder is fine
	h2 := newHarness(t)
	target := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(target, agentBytes(t, oldV), 0o600))
	if err := os.Symlink(target, h2.layout.OldAgentPath); err != nil {
		t.Skip("no symlinks here: ", err)
	}
	r2 := makeRelease(t, h2, newV)
	code, _, errs := h2.cli("stage", "--dir", r2.dir, "--agent-asset", r2.asset, "--installed", h2.layout.OldAgentPath)
	assert.Equal(t, ExitOK, code)
	assert.Contains(t, errs, "warning:")
	assert.NoFileExists(t, h2.layout.AgentPath, "a link is never followed and copied")
}

func TestCLIAD014_StageNeedsTheLauncherLockAndAVerifiedRelease(t *testing.T) {
	h := newHarness(t)
	r := makeRelease(t, h, newV)
	release, err := acquireLock(h.layout.StatePath(launchproto.FileLock))
	require.NoError(t, err)
	code, _, _ := h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset)
	assert.Equal(t, ExitLocked, code, "a running launcher holds the lock")
	release()

	require.NoError(t, os.WriteFile(filepath.Join(r.dir, r.asset), []byte("changed"), 0o600))
	code, _, _ = h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset)
	assert.Equal(t, ExitVerify, code, "a changed agent is not staged")
	assert.NoFileExists(t, h.layout.StatePath(launchproto.FilePending))
}

// ---------------- wait ----------------

func TestCLIWait_ExitCodes(t *testing.T) {
	write := func(h *harness, last *launchproto.LastResult) {
		require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher),
			&launchproto.State{Version: 1, State: launchproto.StateIdle, Last: last}))
	}
	id := launchproto.NewID()
	cases := []struct {
		name string
		last *launchproto.LastResult
		want int
	}{
		{"installed", &launchproto.LastResult{ID: id, State: launchproto.ResultInstalled}, ExitOK},
		{"rolled back", &launchproto.LastResult{ID: id, State: launchproto.ResultError, Message: "crashed: it ended"}, ExitRolledBack},
		{"refused", &launchproto.LastResult{ID: id, State: launchproto.ResultError, Message: "hash_mismatch: changed"}, ExitRefused},
		{"another update", &launchproto.LastResult{ID: launchproto.NewID(), State: launchproto.ResultInstalled}, ExitTimeout},
		{"nothing yet", nil, ExitTimeout},
	}
	for _, c := range cases {
		h := newHarness(t)
		write(h, c.last)
		code, _, _ := h.cli("wait", "--id", id, "--timeout", "5")
		assert.Equal(t, c.want, code, c.name)
	}
}

func TestCLIWait_HealthyNeedsAConfirmedAgentUnderThatLauncher(t *testing.T) {
	h := newHarness(t)
	st := &launchproto.State{Version: 1, State: launchproto.StateIdle,
		Running: &launchproto.Running{LauncherVersion: "1.0.0", Confirmed: true}}
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher), st))
	code, _, _ := h.cli("wait", "--healthy", "--launcher-version", "1.0.0", "--timeout", "3")
	assert.Equal(t, ExitOK, code)
	code, _, _ = h.cli("wait", "--healthy", "--launcher-version", "2.0.0", "--timeout", "3")
	assert.Equal(t, ExitTimeout, code, "another launcher version is not healthy")
	st.Running.Confirmed = false
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher), st))
	code, _, _ = h.cli("wait", "--healthy", "--launcher-version", "1.0.0", "--timeout", "3")
	assert.Equal(t, ExitTimeout, code, "an unconfirmed agent is not healthy")
}

func TestCLIWait_UsageErrors(t *testing.T) {
	h := newHarness(t)
	for _, a := range [][]string{{"wait"}, {"wait", "--timeout", "5"}, {"wait", "--id", "x"}, {"wait", "--id", "x", "--healthy", "--timeout", "1"}} {
		code, _, _ := h.cli(a...)
		assert.Equal(t, ExitUsage, code, "%v", a)
	}
	code, _, _ := h.cli("frobnicate")
	assert.Equal(t, ExitUsage, code)
}

// Running the script again at the same version must not read the confirmation of
// the former run as the health of the new launcher.
func TestCLIAD014_StageForgetsTheConfirmationOfTheFormerRun(t *testing.T) {
	h := newHarness(t)
	h.writeCurrent(newV)
	st := &launchproto.State{Version: 1, State: launchproto.StateIdle,
		Failed:  &launchproto.FailedVersion{Version: "1.5.0", Reason: "crashed", At: h.clock.now},
		Running: &launchproto.Running{LauncherVersion: "1.0.0", Confirmed: true}}
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileLauncher), st))
	r := makeRelease(t, h, newV)
	code, out, errs := h.cli("stage", "--dir", r.dir, "--agent-asset", r.asset)
	require.Equal(t, ExitOK, code, errs)
	assert.Equal(t, "same", strings.TrimSpace(out))
	code, _, _ = h.cli("wait", "--healthy", "--launcher-version", "1.0.0", "--timeout", "3")
	assert.Equal(t, ExitTimeout, code)
	assert.Equal(t, "1.5.0", h.state().Failed.Version, "the rest of the state stays")
}
