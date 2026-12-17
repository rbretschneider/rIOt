package launcher

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// uninstall handles uninstall.json before any trial logic (AD-011, SEC-012).
// Order: remove the start entry; write the result; stop the agent; remove the
// files; remove uninstall.json last.
func (e *Engine) uninstall(now time.Time) error {
	var req launchproto.UninstallRequest
	path := e.sp(launchproto.FileUninstall)
	if err := launchproto.ReadJSON(path, &req); err != nil || req.Version != launchproto.ProtocolVersion || !launchproto.ValidID(req.ID) {
		e.log.Warn("unreadable uninstall request deleted", "error", err)
		_ = os.Remove(path)
		return nil
	}
	result := launchproto.UninstallResult{Version: launchproto.ProtocolVersion, ID: req.ID, State: launchproto.UninstallDone}
	if err := e.d.RemoveEntry(); err != nil {
		// Nothing is stopped or deleted when the entry cannot be removed.
		result.State, result.Message = launchproto.UninstallErrorText, "the start entry could not be removed: "+err.Error()
		if werr := launchproto.WriteJSON(e.sp(launchproto.FileUninstallRes), result); werr != nil && isCrash(werr) {
			return werr
		}
		_ = os.Remove(path)
		return nil
	}
	if err := e.hit("uninstall-entry"); err != nil {
		return err
	}
	if err := launchproto.WriteJSON(e.sp(launchproto.FileUninstallRes), result); err != nil && isCrash(err) {
		return err
	}
	if err := e.hit("uninstall-result"); err != nil {
		return err
	}
	// The agent gets a moment to report the result, then it is stopped.
	for waited := time.Duration(0); e.proc != nil && waited < e.cfg.UninstallLinger; waited += time.Second {
		if _, done := e.proc.Exited(); done {
			e.proc = nil
			break
		}
		e.d.Sleep(time.Second)
	}
	e.stopProc()
	l := e.cfg.Layout
	for _, p := range []string{l.AgentPath, l.PreviousPath, l.IncomingPath, l.IncomingPath + ".tmp", l.PreviousPath + ".tmp",
		l.AgentPath + ".tmp", l.OldAgentPath, l.BackupDir, l.StagedDir, l.LogDir} {
		if p != "" {
			_ = os.RemoveAll(p)
		}
	}
	// Configuration, identity and data, except the launcher folder.
	for _, dir := range uniq(l.DataRoot, l.StateDir) {
		removeAllExcept(dir, l.LauncherDir)
	}
	if err := e.hit("uninstall-files"); err != nil {
		return err
	}
	// State files go first; the request and the result stay until the end.
	for _, n := range []string{launchproto.FileLauncher, launchproto.FileLauncherBad, launchproto.FilePending, launchproto.FileStatus, launchproto.FileConfirm} {
		_ = os.Remove(e.sp(n))
	}
	if err := e.hit("uninstall-state-removed"); err != nil {
		return err
	}
	_ = os.Remove(path)
	_ = os.Remove(e.sp(launchproto.FileUninstallRes))
	// Best effort: a running program or an open lock cannot be deleted on Windows.
	_ = os.Remove(e.sp(launchproto.FileLock))
	_ = os.Remove(l.LauncherDir)
	_ = os.Remove(l.LauncherPath)
	_ = os.Remove(l.ProgramDir)
	_ = os.Remove(l.RootDir)
	e.log.Info("uninstalled")
	_ = e.d.Bootout()
	if e.d.Exit != nil {
		e.d.Exit(0)
	}
	return errUninstalled
}

func uniq(a ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range a {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// removeAllExcept removes the content of dir except the entry keep (a path).
func removeAllExcept(dir, keep string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, en := range es {
		p := filepath.Join(dir, en.Name())
		if p == keep {
			continue
		}
		_ = os.RemoveAll(p)
	}
}

// errUninstalled ends the service loop after an uninstall.
var errUninstalled = errors.New("uninstalled")
