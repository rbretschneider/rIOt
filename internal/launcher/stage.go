package launcher

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// stageCmd is `stage` (AD-014, SEC-004): it needs the launcher lock, copies the
// installed agent only when that file passes the strict rule, stages the
// release with origin install and prints `staged <id>` or `same`.
func stageCmd(args []string, stdout, stderr io.Writer, cfg Config, d Deps) int {
	fs := newFlags("stage", stderr)
	dir := fs.String("dir", "", "folder with the release files")
	asset := fs.String("agent-asset", "", "agent asset name")
	installed := fs.String("installed", "", "the agent of the former layout")
	if fs.Parse(args) != nil || *dir == "" || *asset == "" {
		return ExitUsage
	}
	l := cfg.Layout
	release, err := acquireLock(l.StatePath(launchproto.FileLock))
	if err != nil {
		if errors.Is(err, errLocked) {
			fmt.Fprintln(stderr, "another launcher is running")
			return ExitLocked
		}
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	defer release()

	list, sig, err := readSigned(*dir)
	if err != nil {
		fmt.Fprintln(stderr, "error: checksum list or signature unreadable:", err)
		return ExitVerify
	}
	agent, err := launchproto.ReadBounded(filepath.Join(*dir, *asset), launchproto.MaxAgentBytes)
	if err != nil {
		fmt.Fprintln(stderr, "error: agent file unreadable:", err)
		return ExitVerify
	}
	sum, r := VerifyRelease(d, agent, list, sig, *asset)
	if r != nil {
		fmt.Fprintln(stderr, "error:", r.Error())
		return ExitVerify
	}
	target, err := EmbeddedVersion(agent)
	if err != nil {
		fmt.Fprintln(stderr, "error: the version of the agent cannot be read:", err)
		return ExitVerify
	}
	var st launchproto.State
	if err := launchproto.ReadJSON(l.StatePath(launchproto.FileLauncher), &st); err == nil && st.State != launchproto.StateIdle {
		fmt.Fprintln(stderr, "error: an update is in progress")
		return ExitRefused
	} else if err == nil && st.Running != nil {
		// The lock is held, so no agent runs under a launcher now. `wait --healthy`
		// must not take the confirmation of the former run for the new one.
		st.Running = nil
		if err := launchproto.WriteJSON(l.StatePath(launchproto.FileLauncher), &st); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitInternal
		}
	}
	if !exists(l.AgentPath) && *installed != "" {
		if err := copyInstalled(d, *installed, l); err != nil {
			fmt.Fprintf(stderr, "warning: the installed agent was not copied (%v); the move goes on without a former agent\n", err)
		}
	}
	cur := hashOrEmpty(l.AgentPath)
	if cur == sum {
		fmt.Fprintln(stdout, "same")
		return ExitOK
	}
	from := ""
	if cur != "" {
		if data, err := launchproto.ReadBounded(l.AgentPath, launchproto.MaxAgentBytes); err == nil {
			from, _ = EmbeddedVersion(data)
		}
	}
	_ = os.RemoveAll(l.StagedDir)
	if err := os.MkdirAll(l.StagedDir, 0o700); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	for name, data := range map[string][]byte{
		filepath.Base(l.AgentPath): agent, launchproto.FileChecksums: list, launchproto.FileSignature: sig,
	} {
		if err := launchproto.WriteFileAtomic(filepath.Join(l.StagedDir, name), data, 0o600); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return ExitInternal
		}
	}
	p := launchproto.Pending{Version: launchproto.ProtocolVersion, ID: launchproto.NewID(), Origin: launchproto.OriginInstall,
		TargetVersion: target, FromVersion: from, SHA256: sum, ConfirmSeconds: launchproto.ConfirmInstall,
		RequestedAt: d.Clock.Now().UTC()}
	if err := launchproto.WriteJSON(l.StatePath(launchproto.FilePending), p); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return ExitInternal
	}
	fmt.Fprintf(stdout, "staged %s\n", p.ID)
	return ExitOK
}

// copyInstalled copies the agent of the former layout to the new current only
// when it is a regular file within 64 MiB and it, and every parent, pass the
// folder rules (SEC-004). The copy is never made on a doubt.
func copyInstalled(d Deps, installed string, l launchproto.Layout) error {
	if err := d.TrustFile(installed); err != nil {
		return fmt.Errorf("unsafe: %s", trustpath.Describe(err))
	}
	if err := copyAtomic(installed, l.AgentPath, 0o755, os.Rename); err != nil {
		return err
	}
	return nil
}

// waitCmd is `wait` (SEC-012: exit 13 when the device was uninstalled).
func waitCmd(args []string, stdout, stderr io.Writer, cfg Config, d Deps) int {
	fs := newFlags("wait", stderr)
	id := fs.String("id", "", "wait for this update")
	healthy := fs.Bool("healthy", false, "wait for a confirmed agent under --launcher-version")
	lv := fs.String("launcher-version", "", "launcher version")
	timeout := fs.Int("timeout", 0, "seconds")
	if fs.Parse(args) != nil || *timeout <= 0 || (*id == "") == !*healthy || (*healthy && *lv == "") {
		return ExitUsage
	}
	l := cfg.Layout
	deadline := d.Clock.Now().Add(time.Duration(*timeout) * time.Second)
	seenDir := false
	for {
		if exists(l.LauncherDir) {
			seenDir = true
		} else if seenDir {
			fmt.Fprintln(stdout, "uninstalled")
			return ExitUninstalled
		}
		if exists(l.StatePath(launchproto.FileUninstall)) || exists(l.StatePath(launchproto.FileUninstallRes)) {
			fmt.Fprintln(stdout, "uninstalled")
			return ExitUninstalled
		}
		var st launchproto.State
		if err := launchproto.ReadJSON(l.StatePath(launchproto.FileLauncher), &st); err == nil {
			if *healthy {
				if st.Running != nil && st.Running.Confirmed && st.Running.LauncherVersion == *lv {
					fmt.Fprintln(stdout, "healthy")
					return ExitOK
				}
			} else if st.Last != nil && st.Last.ID == *id {
				if st.Last.State == launchproto.ResultInstalled {
					fmt.Fprintln(stdout, "installed")
					return ExitOK
				}
				fmt.Fprintln(stdout, st.Last.Message)
				if tok, _ := launchproto.SplitMessage(st.Last.Message); launchproto.IsTrialToken(tok) {
					return ExitRolledBack
				}
				return ExitRefused
			}
		}
		if !d.Clock.Now().Before(deadline) {
			fmt.Fprintln(stdout, "timeout")
			return ExitTimeout
		}
		d.Sleep(time.Second)
	}
}
