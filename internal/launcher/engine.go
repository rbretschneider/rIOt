package launcher

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// Engine is the state machine of AD-005. One goroutine owns it: Run calls Tick
// once a second. Tests call Recover and Tick directly with a fake clock and a
// fake process starter.
type Engine struct {
	cfg Config
	d   Deps
	log *slog.Logger

	st launchproto.State

	proc      Process
	launchID  string
	startedAt time.Time
	nextStart time.Time
	pause     time.Duration

	confirmSeen time.Time
	usedBase    int64
	usedAt      time.Time
	lastStore   time.Time
	readySince  time.Time
	lastTrial   time.Time // the last tick of the trial, to notice a sleeping machine
	startFailed bool
	dirty       bool
	capOK       bool
	capReason   string
	capDetail   string

	// Test seams, set only from _test.go files (SEC-011).
	fault            func(point string) error
	skipVersionCheck bool
}

// NewEngine builds an engine; call Recover before the first Tick.
func NewEngine(cfg Config, d Deps) *Engine {
	log := d.Log
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	return &Engine{cfg: cfg, d: d, log: log, pause: cfg.PauseMin}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func (e *Engine) sp(name string) string { return e.cfg.Layout.StatePath(name) }

func (e *Engine) hit(point string) error {
	if e.fault == nil {
		return nil
	}
	return e.fault(point)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (e *Engine) saveState() error {
	if err := e.hit("state-write"); err != nil {
		return err
	}
	e.st.Version = launchproto.ProtocolVersion
	return launchproto.WriteJSON(e.sp(launchproto.FileLauncher), &e.st)
}

// saveBestEffort stores the state; a failure is repeated later and never stops
// the work (SEC-005). A crash is passed on.
func (e *Engine) saveBestEffort() error {
	if err := e.saveState(); err != nil {
		if isCrash(err) {
			return err
		}
		e.dirty = true
		e.log.Warn("state could not be stored; will retry", "error", err)
		return nil
	}
	e.dirty = false
	return nil
}

func validState(st *launchproto.State) bool {
	if st.Version != launchproto.ProtocolVersion {
		return false
	}
	switch st.State {
	case launchproto.StateIdle:
		return true
	case launchproto.StateReady, launchproto.StateTrial, launchproto.StateRollback:
		u := st.Update
		return u != nil && launchproto.ValidSHA(u.ShaNew) && (u.ShaOld == "" || launchproto.ValidSHA(u.ShaOld)) &&
			launchproto.ValidID(u.ID) && u.Starts >= 0 && u.UsedMS >= 0
	}
	return false
}

func (e *Engine) loadState() error {
	var st launchproto.State
	err := launchproto.ReadJSON(e.sp(launchproto.FileLauncher), &st)
	// A file that another program holds open is not a damaged file: giving it up
	// would forget a running trial.
	for i := 0; launchproto.IsBusy(err) && i < e.cfg.RenameRetries; i++ {
		e.d.Sleep(e.cfg.RenameWait)
		st = launchproto.State{}
		err = launchproto.ReadJSON(e.sp(launchproto.FileLauncher), &st)
	}
	switch {
	case err == nil && validState(&st):
		e.st = st
		return nil
	case err != nil && errors.Is(err, os.ErrNotExist):
		e.st = launchproto.State{Version: launchproto.ProtocolVersion, State: launchproto.StateIdle}
		return nil
	}
	e.log.Error("launcher.json is unreadable; keeping one copy and starting from idle", "error", err)
	bad := e.sp(launchproto.FileLauncherBad)
	_ = os.Remove(bad)
	if rerr := os.Rename(e.sp(launchproto.FileLauncher), bad); rerr != nil && isCrash(rerr) {
		return rerr
	}
	e.st = launchproto.State{Version: launchproto.ProtocolVersion, State: launchproto.StateIdle}
	if err := e.hit("bad-state-moved"); err != nil {
		return err
	}
	return nil
}

// Recover reads the state and continues from wherever a previous launcher
// stopped (AD-005 table).
func (e *Engine) Recover() error {
	now := e.d.Clock.Now()
	if err := e.loadState(); err != nil {
		return err
	}
	l := e.cfg.Layout
	if !exists(l.AgentPath) && exists(l.PreviousPath) && e.st.State == launchproto.StateIdle {
		// No current agent: restore the previous one by rename.
		if err := e.renameRetry(l.PreviousPath, l.AgentPath); err == nil {
			e.log.Warn("the current agent was missing; restored the previous one")
		}
	}
	e.capabilityRefresh()
	u := e.st.Update
	cur := hashOrEmpty(l.AgentPath)
	switch e.st.State {
	case launchproto.StateReady:
		e.readySince = now
		e.dropRequest()
	case launchproto.StateTrial:
		e.usedBase, e.usedAt, e.lastStore = u.UsedMS, now, now
		e.dropRequest()
		switch {
		case cur == u.ShaNew:
			if u.Starts >= e.cfg.MaxStarts {
				return e.beginRollback(now, launchproto.TokCrashed, "the new version ended after its last allowed start")
			}
		case cur == u.ShaOld:
			if hashOrEmpty(l.IncomingPath) == u.ShaNew {
				if err := e.swapIn(); err != nil {
					if isCrash(err) {
						return err
					}
					return e.beginRollback(now, launchproto.TokSwapFailed, "the new agent could not be moved into place")
				}
			} else {
				return e.beginRollback(now, launchproto.TokSwapFailed, "the new agent file was lost before the swap finished")
			}
		default:
			return e.beginRollback(now, launchproto.TokSwapFailed, "the installed agent is neither the old nor the new version")
		}
	case launchproto.StateRollback:
		e.dropRequest()
	default:
		e.cleanupIdleStart()
	}
	return e.repairStatus(now)
}

// dropRequest removes a request and staged files left by a stopped launcher.
func (e *Engine) dropRequest() {
	_ = os.Remove(e.sp(launchproto.FilePending))
	_ = os.RemoveAll(e.cfg.Layout.StagedDir)
}

// repairStatus writes status.json again when it does not show the last result
// (AD-005 last row).
func (e *Engine) repairStatus(now time.Time) error {
	var want *maintenance.UpdateStatus
	switch {
	case e.st.State == launchproto.StateIdle && e.st.Last != nil:
		l := e.st.Last
		want = &maintenance.UpdateStatus{Version: maintenance.ProtocolVersion, State: l.State, SHA256: l.SHA256, Message: l.Message, UpdatedAt: l.At}
	case e.st.Update != nil && e.st.State != launchproto.StateIdle:
		u := e.st.Update
		at := now
		if at.Before(u.RequestedAt) {
			at = u.RequestedAt
		}
		want = &maintenance.UpdateStatus{Version: maintenance.ProtocolVersion, State: "accepted", SHA256: u.ShaNew, UpdatedAt: at.UTC()}
		if e.st.State == launchproto.StateRollback {
			return nil
		}
	}
	if want == nil || !launchproto.ValidSHA(want.SHA256) {
		return nil
	}
	var cur maintenance.UpdateStatus
	if err := launchproto.ReadJSON(e.sp(launchproto.FileStatus), &cur); err == nil && cur.State == want.State && cur.SHA256 == want.SHA256 {
		return nil
	}
	if err := launchproto.WriteJSON(e.sp(launchproto.FileStatus), want); err != nil {
		if isCrash(err) {
			return err
		}
		e.log.Warn("status.json could not be written", "error", err)
	}
	return e.hit("status-repaired")
}

func (e *Engine) writeStatus(state, sha, msg string, requested time.Time) error {
	at := e.d.Clock.Now()
	if at.Before(requested) {
		at = requested
	}
	if len(msg) > 1000 {
		msg = msg[:1000]
	}
	s := maintenance.UpdateStatus{Version: maintenance.ProtocolVersion, State: state, SHA256: sha, Message: msg, UpdatedAt: at.UTC()}
	return launchproto.WriteJSON(e.sp(launchproto.FileStatus), s)
}

// cleanup removes everything an update may leave behind except the one
// previous agent (FR-015).
func (e *Engine) cleanup() {
	l := e.cfg.Layout
	e.dropRequest()
	for _, p := range []string{l.IncomingPath, l.IncomingPath + ".tmp", l.PreviousPath + ".tmp", l.AgentPath + ".tmp"} {
		_ = os.Remove(p)
	}
}

// Tick advances the engine once.
func (e *Engine) Tick() error {
	now := e.d.Clock.Now()
	if exists(e.sp(launchproto.FileUninstall)) {
		return e.uninstall(now)
	}
	if e.proc != nil {
		if code, done := e.proc.Exited(); done {
			e.onExit(now, code)
		}
	}
	if exists(e.sp(launchproto.FilePending)) {
		if err := e.handlePending(now); err != nil {
			return err
		}
	}
	switch e.st.State {
	case launchproto.StateRollback:
		return e.performRollback(now)
	case launchproto.StateReady:
		return e.tickReady(now)
	case launchproto.StateTrial:
		return e.tickTrial(now)
	}
	return e.tickIdle(now)
}

func (e *Engine) onExit(now time.Time, code int) {
	e.log.Info("the agent ended", "exit_code", code, "launch_id", e.launchID)
	e.proc = nil
	e.afterExit(now, now.Sub(e.startedAt))
}

// afterExit sets the pause before the next start: 1, 2, 4 ... 60 s, reset after
// a run of 60 s (AD-006).
func (e *Engine) afterExit(now time.Time, ran time.Duration) {
	if ran >= e.cfg.PauseReset {
		e.pause = e.cfg.PauseMin
	}
	e.nextStart = now.Add(e.pause)
	e.pause = min(e.pause*2, e.cfg.PauseMax)
}

func (e *Engine) stopProc() {
	if e.proc != nil {
		e.proc.Stop()
		e.proc = nil
	}
}

// Shutdown stops the agent for a launcher stop; it is not a failed start.
func (e *Engine) Shutdown() { e.stopProc() }

// Run is the service loop.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.Recover(); err != nil {
		return err
	}
	t := time.NewTicker(e.cfg.Tick)
	defer t.Stop()
	for {
		if err := e.Tick(); err != nil {
			if errors.Is(err, errUninstalled) {
				return nil
			}
			e.log.Error("tick failed", "error", err)
		}
		select {
		case <-ctx.Done():
			e.Shutdown()
			return nil
		case <-t.C:
		}
	}
}

func (e *Engine) tickIdle(now time.Time) error {
	if e.dirty {
		if err := e.saveBestEffort(); err != nil {
			return err
		}
	}
	if e.proc != nil {
		e.readConfirm(now)
		return nil
	}
	if !now.Before(e.nextStart) {
		return e.startAgent(now)
	}
	return nil
}

// handlePending takes a request. Outside idle it is deleted (AC-008).
func (e *Engine) handlePending(now time.Time) error {
	path := e.sp(launchproto.FilePending)
	if e.st.State != launchproto.StateIdle {
		e.log.Warn("a request arrived while an update is in progress; deleted")
		_ = os.Remove(path)
		_ = os.RemoveAll(e.cfg.Layout.StagedDir)
		return nil
	}
	var p launchproto.Pending
	if err := launchproto.ReadJSON(path, &p); err != nil || p.Validate() != "" {
		e.log.Warn("unreadable request deleted", "error", err, "problem", p.Validate())
		_ = os.Remove(path)
		_ = os.RemoveAll(e.cfg.Layout.StagedDir)
		return nil
	}
	p.ConfirmSeconds = launchproto.ClampConfirmSeconds(p.Origin, p.ConfirmSeconds)
	return e.accept(now, p)
}

func (e *Engine) accept(now time.Time, p launchproto.Pending) error {
	sum, err := e.preflight(p)
	if err != nil {
		var r *refusal
		if errors.As(err, &r) {
			return e.refuseRequest(now, p, r)
		}
		return err
	}
	l := e.cfg.Layout
	if hashOrEmpty(l.AgentPath) == sum {
		// The installed agent already is this file (the move at the same version):
		// there is nothing to swap and nothing to try.
		_ = os.Remove(l.IncomingPath)
		e.st.Last = &launchproto.LastResult{ID: p.ID, Origin: p.Origin, State: launchproto.ResultInstalled, SHA256: sum,
			TargetVersion: p.TargetVersion, RunningVersion: p.TargetVersion, At: laterOf(now, p.RequestedAt).UTC()}
		if err := e.saveBestEffort(); err != nil {
			return err
		}
		if err := e.writeStatus(launchproto.ResultInstalled, sum, "", p.RequestedAt); err != nil && isCrash(err) {
			return err
		}
		e.cleanup()
		return nil
	}
	e.st.State = launchproto.StateReady
	e.st.Update = &launchproto.UpdateState{
		ID: p.ID, Origin: p.Origin, TargetVersion: p.TargetVersion, FromVersion: p.FromVersion,
		ShaNew: sum, ShaOld: hashOrEmpty(l.AgentPath), ConfirmSeconds: p.ConfirmSeconds, RequestedAt: p.RequestedAt,
	}
	if err := e.saveState(); err != nil {
		_ = os.Remove(l.IncomingPath)
		e.st.State, e.st.Update = launchproto.StateIdle, nil
		if isCrash(err) {
			return err
		}
		return e.refuseRequest(now, p, refuse(launchproto.TokStateUnreadable, "the state could not be stored: %v", err))
	}
	if err := e.hit("accept-state"); err != nil {
		return err
	}
	if err := e.writeStatus("accepted", sum, "", p.RequestedAt); err != nil {
		if isCrash(err) {
			return err
		}
		e.log.Warn("accepted status could not be written", "error", err)
	}
	if err := e.hit("accept-status"); err != nil {
		return err
	}
	e.dropRequest()
	e.readySince = now
	return e.hit("accept-cleanup")
}

// refuseRequest ends a request before the swap: status error, last result,
// cleanup. The running agent is not touched.
func (e *Engine) refuseRequest(now time.Time, p launchproto.Pending, r *refusal) error {
	e.log.Warn("update refused", "token", r.token, "reason", r.words)
	msg := r.Error()
	e.st.State, e.st.Update = launchproto.StateIdle, nil
	e.st.Last = &launchproto.LastResult{ID: p.ID, Origin: p.Origin, State: launchproto.ResultError, SHA256: p.SHA256,
		TargetVersion: p.TargetVersion, Message: msg, At: laterOf(now, p.RequestedAt).UTC()}
	if err := e.saveBestEffort(); err != nil {
		return err
	}
	if err := e.hit("refuse-state"); err != nil {
		return err
	}
	if err := e.writeStatus(launchproto.ResultError, p.SHA256, msg, p.RequestedAt); err != nil {
		if isCrash(err) {
			return err
		}
		e.log.Warn("error status could not be written", "error", err)
	}
	e.cleanup()
	return e.hit("refuse-done")
}

func laterOf(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

// capabilityRefresh runs the folder check; the result is told to the agent.
func (e *Engine) capabilityRefresh() {
	e.capOK, e.capReason, e.capDetail = true, "", ""
	if err := e.d.Trust(trustpath.Options{}); err != nil {
		e.capOK, e.capReason = false, launchproto.TokUnsafeFolder
		var v *trustpath.Violation
		if errors.As(err, &v) {
			e.capDetail = v.Path + ": " + v.Reason
		} else {
			e.capDetail = err.Error()
		}
		e.log.Warn("self-update is off: unsafe folder", "detail", e.capDetail)
	}
}

func normalizeVersion(v string) string { return strings.TrimPrefix(strings.TrimSpace(v), "v") }

// cleanupIdleStart removes leftovers when the launcher starts idle. A request
// that is waiting is kept: it is taken at the first tick.
func (e *Engine) cleanupIdleStart() {
	l := e.cfg.Layout
	if !exists(e.sp(launchproto.FilePending)) {
		_ = os.RemoveAll(l.StagedDir)
	}
	for _, p := range []string{l.IncomingPath, l.IncomingPath + ".tmp", l.PreviousPath + ".tmp", l.AgentPath + ".tmp"} {
		_ = os.Remove(p)
	}
}
