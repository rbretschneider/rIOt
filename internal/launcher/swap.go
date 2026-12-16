package launcher

import (
	"os"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// renameRetry renames with the retries Windows needs when a virus scanner
// holds a file (AD-005).
func (e *Engine) renameRetry(from, to string) error {
	var err error
	for i := 0; i < max(e.cfg.RenameRetries, 1); i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		if e.cfg.GOOS != "windows" {
			return err
		}
		e.d.Sleep(e.cfg.RenameWait)
	}
	return err
}

// swapIn is step 9: the incoming file replaces the current one by rename.
func (e *Engine) swapIn() error {
	l := e.cfg.Layout
	if err := e.renameRetry(l.IncomingPath, l.AgentPath); err != nil {
		return err
	}
	return e.hit("swap-renamed")
}

// refuseSwap ends an update that stops before the swap (state ready).
func (e *Engine) refuseSwap(now time.Time, r *refusal) error {
	u := e.st.Update
	p := launchproto.Pending{ID: u.ID, Origin: u.Origin, TargetVersion: u.TargetVersion, SHA256: u.ShaNew, RequestedAt: u.RequestedAt}
	return e.refuseRequest(now, p, r)
}

// swap is steps 6 to 9.
func (e *Engine) swap(now time.Time) error {
	l := e.cfg.Layout
	u := e.st.Update
	// 6: the bytes that were verified are the bytes that are installed.
	if got := hashOrEmpty(l.IncomingPath); got != u.ShaNew {
		return e.refuseSwap(now, refuse(launchproto.TokHashMismatch, "the incoming file changed before the swap"))
	}
	if terr := e.d.Trust(trustpath.Options{}); terr != nil {
		return e.refuseSwap(now, refuse(launchproto.TokUnsafeFolder, "%s", trustpath.Describe(terr)))
	}
	if got := hashOrEmpty(l.AgentPath); got != u.ShaOld {
		return e.refuseSwap(now, refuse(launchproto.TokHashMismatch, "the current agent changed before the swap"))
	}
	// 7: keep the current agent as the one previous version.
	if u.ShaOld != "" {
		err := e.hit("copy-previous") // a test fault stands for the copy error
		if err == nil {
			err = copyAtomic(l.AgentPath, l.PreviousPath, 0o755, e.renameRetry)
		}
		if err == nil {
			err = e.hit("swap-previous-copied")
		}
		if err != nil {
			if isCrash(err) {
				return err
			}
			if isNoSpace(err) {
				return e.refuseSwap(now, refuse(launchproto.TokNoSpace, "no disk space to keep the current agent"))
			}
			return e.refuseSwap(now, refuse(launchproto.TokCopyFailed, "the current agent could not be copied: %v", err))
		}
		if hashOrEmpty(l.PreviousPath) != u.ShaOld {
			_ = os.Remove(l.PreviousPath)
			return e.refuseSwap(now, refuse(launchproto.TokCopyFailed, "the copy of the current agent does not match"))
		}
	}
	// 8: the trial state is stored before the file moves.
	e.st.State = launchproto.StateTrial
	u.Starts, u.UsedMS = 0, 0
	if err := e.saveState(); err != nil {
		e.st.State = launchproto.StateReady
		if isCrash(err) {
			return err
		}
		return e.refuseSwap(now, refuse(launchproto.TokStateUnreadable, "the state could not be stored: %v", err))
	}
	if err := e.hit("swap-state"); err != nil {
		return err
	}
	// 9
	if err := e.swapIn(); err != nil {
		if isCrash(err) {
			return err
		}
		return e.beginRollback(now, launchproto.TokSwapFailed, "the new agent could not be moved into place: "+err.Error())
	}
	e.usedBase, e.usedAt, e.lastStore = 0, now, now
	e.lastTrial = time.Time{}
	e.pause, e.nextStart, e.confirmSeen = e.cfg.PauseMin, now, time.Time{}
	return nil
}

// beginRollback is step 14: the reason is stored first, then the work starts.
func (e *Engine) beginRollback(now time.Time, token, words string) error {
	u := e.st.Update
	e.st.State = launchproto.StateRollback
	u.Reason = launchproto.Message(token, words)
	if err := e.saveBestEffort(); err != nil {
		return err
	}
	if err := e.hit("rollback-state"); err != nil {
		return err
	}
	e.stopProc()
	return e.performRollback(now)
}

// performRollback is steps 15 to 19. The previous file is checked against
// sha_old and renamed over the current one: no copy, no free space needed, and
// current is never missing (SEC-005).
func (e *Engine) performRollback(now time.Time) error {
	l := e.cfg.Layout
	u := e.st.Update
	e.stopProc()
	restored := true
	cur := hashOrEmpty(l.AgentPath)
	if cur != u.ShaOld {
		switch {
		case u.ShaOld == "":
			restored = false // fresh install: nothing was ever there to restore
		case hashOrEmpty(l.PreviousPath) == u.ShaOld:
			if err := e.renameRetry(l.PreviousPath, l.AgentPath); err != nil {
				if isCrash(err) {
					return err
				}
				e.log.Error("the previous agent could not be restored", "error", err)
				return nil // stay in rollback and try again at the next tick
			}
			if err := e.hit("rollback-renamed"); err != nil {
				return err
			}
		default:
			restored = false
			e.log.Error("the previous agent is missing or does not match; nothing is restored")
		}
	}
	return e.finishRollback(now, restored)
}

func (e *Engine) finishRollback(now time.Time, restored bool) error {
	u := e.st.Update
	l := e.cfg.Layout
	msg := u.Reason
	if msg == "" {
		msg = launchproto.Message(launchproto.TokCrashed, "the new version did not work")
	}
	if !restored {
		msg += " (no previous version could be restored)"
	}
	running := u.FromVersion
	if data, err := launchproto.ReadBounded(l.AgentPath, launchproto.MaxAgentBytes); err == nil {
		if v, err := EmbeddedVersion(data); err == nil {
			running = v
		}
	}
	token, _ := launchproto.SplitMessage(u.Reason)
	at := laterOf(now, u.RequestedAt).UTC()
	e.st.Failed = &launchproto.FailedVersion{Version: u.TargetVersion, Reason: token, At: at}
	e.st.Last = &launchproto.LastResult{ID: u.ID, Origin: u.Origin, State: launchproto.ResultError, SHA256: u.ShaNew,
		TargetVersion: u.TargetVersion, RunningVersion: running, Message: msg, At: at}
	req, sha := u.RequestedAt, u.ShaNew
	e.st.State, e.st.Update = launchproto.StateIdle, nil
	if err := e.saveState(); err != nil {
		if isCrash(err) {
			return err
		}
		// The rollback is done and the previous agent must run, also while the disk
		// is full. Storing the result is repeated at every tick. A launcher that
		// starts before that finds the old file in place and ends the rollback again.
		e.dirty = true
		e.log.Warn("the rollback result could not be stored; will retry", "error", err)
	} else {
		e.dirty = false
	}
	if err := e.hit("rollback-idle"); err != nil {
		return err
	}
	if err := e.writeStatus(launchproto.ResultError, sha, msg, req); err != nil {
		if isCrash(err) {
			return err
		}
		e.log.Warn("error status could not be written", "error", err)
	}
	if err := e.hit("rollback-status"); err != nil {
		return err
	}
	e.cleanup()
	e.pause, e.nextStart = e.cfg.PauseMin, now
	return e.hit("rollback-cleanup")
}

// commit is steps 11 to 13.
func (e *Engine) commit(now time.Time) error {
	u := e.st.Update
	at := laterOf(now, u.RequestedAt).UTC()
	e.st.Last = &launchproto.LastResult{ID: u.ID, Origin: u.Origin, State: launchproto.ResultInstalled, SHA256: u.ShaNew,
		TargetVersion: u.TargetVersion, RunningVersion: u.TargetVersion, At: at}
	e.st.Failed = nil
	req, sha := u.RequestedAt, u.ShaNew
	e.st.State, e.st.Update = launchproto.StateIdle, nil
	if err := e.saveState(); err != nil {
		e.st.State, e.st.Update = launchproto.StateTrial, u
		if isCrash(err) {
			return err
		}
		e.log.Warn("the commit could not be stored; will retry", "error", err)
		return nil
	}
	if err := e.hit("commit-state"); err != nil {
		return err
	}
	if err := e.writeStatus(launchproto.ResultInstalled, sha, "", req); err != nil {
		if isCrash(err) {
			return err
		}
		e.log.Warn("installed status could not be written", "error", err)
	}
	if err := e.hit("commit-status"); err != nil {
		return err
	}
	e.cleanup()
	return e.hit("commit-cleanup")
}
