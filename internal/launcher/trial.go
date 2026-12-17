package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// BuildEnv is the environment of one agent start (ADD 6.1). Inherited
// RIOT_LAUNCHER_* values are removed first, and on Windows PROGRAMDATA comes
// from the known-folder API (SEC-002).
func BuildEnv(base []string, cfg Config, launchID string, capOK bool, reason, detail, failedVersion string) []string {
	out := make([]string, 0, len(base)+8)
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), launchproto.EnvPrefix) {
			continue
		}
		if cfg.GOOS == "windows" && cfg.Layout.ProgramData != "" && strings.HasPrefix(strings.ToUpper(kv), "PROGRAMDATA=") {
			continue
		}
		out = append(out, kv)
	}
	yes := "yes"
	if !capOK {
		yes = "no"
	}
	out = append(out,
		launchproto.EnvProtocol+"=1",
		launchproto.EnvVersion+"="+cfg.Version,
		launchproto.EnvLaunchID+"="+launchID,
		launchproto.EnvSelfUpdate+"="+yes,
	)
	if !capOK {
		out = append(out, launchproto.EnvReason+"="+reason, launchproto.EnvDetail+"="+detail)
	}
	if failedVersion != "" {
		out = append(out, launchproto.EnvFailedVersion+"="+failedVersion)
	}
	if cfg.GOOS == "windows" && cfg.Layout.ProgramData != "" {
		out = append(out, "PROGRAMDATA="+cfg.Layout.ProgramData)
	}
	return out
}

func (e *Engine) usedMS(now time.Time) int64 {
	return e.usedBase + now.Sub(e.usedAt).Milliseconds()
}

func (e *Engine) tickReady(now time.Time) error {
	if e.readySince.IsZero() {
		e.readySince = now
	}
	if e.proc != nil && now.Sub(e.readySince) < e.cfg.HandoverWait {
		return nil
	}
	e.stopProc()
	return e.swap(now)
}

// skipSleep takes a pause of the whole machine out of the trial. On Windows the
// clock goes on while the machine sleeps; without this a good version would be
// rolled back, and remembered as failed, because the machine slept.
func (e *Engine) skipSleep(now time.Time) {
	last := e.lastTrial
	e.lastTrial = now
	if last.IsZero() || now.Sub(last) <= e.cfg.MaxTickGap {
		return
	}
	gap := now.Sub(last)
	e.log.Info("the machine was paused during a trial; the time does not count", "seconds", int(gap.Seconds()))
	e.usedAt = e.usedAt.Add(gap)
	e.lastStore = e.lastStore.Add(gap)
	if !e.confirmSeen.IsZero() {
		e.confirmSeen = e.confirmSeen.Add(gap)
	}
}

func (e *Engine) tickTrial(now time.Time) error {
	e.skipSleep(now)
	u := e.st.Update
	used := e.usedMS(now)
	if now.Sub(e.lastStore) >= e.cfg.StoreEvery {
		u.UsedMS = used
		e.lastStore = now
		if err := e.saveBestEffort(); err != nil {
			return err
		}
	}
	if e.proc != nil {
		if e.readConfirm(now) == "wrong" {
			return e.beginRollback(now, launchproto.TokWrongVersion, "the new agent reports another version than the target "+u.TargetVersion)
		}
		if !e.confirmSeen.IsZero() && now.Sub(e.confirmSeen) >= e.cfg.Settle {
			return e.commit(now)
		}
	}
	if used >= int64(u.ConfirmSeconds)*1000 {
		if e.confirmSeen.IsZero() {
			return e.beginRollback(now, launchproto.TokNoContact, "the new version did not reach the server in time")
		}
		return e.beginRollback(now, launchproto.TokNotStable, "the new version reached the server but did not stay up long enough before the confirmation time ended")
	}
	if e.proc == nil && u.Starts >= e.cfg.MaxStarts {
		if e.startFailed {
			return e.beginRollback(now, launchproto.TokStartFailed, "the new version could not be started")
		}
		return e.beginRollback(now, launchproto.TokCrashed, "the new version ended after each of its allowed starts")
	}
	if e.proc == nil && !now.Before(e.nextStart) {
		return e.startTrial(now)
	}
	return nil
}

// startTrial is step 10: the start count is stored, then the process starts.
func (e *Engine) startTrial(now time.Time) error {
	u := e.st.Update
	if hashOrEmpty(e.cfg.Layout.AgentPath) != u.ShaNew {
		return e.beginRollback(now, launchproto.TokSwapFailed, "the installed file is not the verified new agent")
	}
	u.Starts++
	if err := e.saveState(); err != nil {
		u.Starts--
		if isCrash(err) {
			return err
		}
		return e.beginRollback(now, launchproto.TokStartFailed, "the start count could not be stored")
	}
	if err := e.hit("start-count"); err != nil {
		return err
	}
	return e.startAgent(now)
}

func (e *Engine) failedVersion() string {
	if e.st.Failed != nil {
		return e.st.Failed.Version
	}
	return ""
}

// startAgent starts the process of the current file.
func (e *Engine) startAgent(now time.Time) error {
	e.capabilityRefresh()
	e.launchID = launchproto.NewID()
	_ = os.Remove(e.sp(launchproto.FileConfirm))
	spec := ProcSpec{
		Path: e.cfg.Layout.AgentPath, ConfigPath: e.cfg.Layout.ConfigPath,
		Env: BuildEnv(os.Environ(), e.cfg, e.launchID, e.capOK, e.capReason, e.capDetail, e.failedVersion()),
	}
	e.confirmSeen = time.Time{}
	e.st.Running = &launchproto.Running{LauncherVersion: e.cfg.Version, LaunchID: e.launchID}
	p, err := e.d.Start(spec)
	if err != nil {
		e.log.Error("the agent could not be started", "error", err)
		e.startFailed = true
		e.afterExit(now, 0)
		return nil
	}
	e.startFailed = false
	e.proc, e.startedAt = p, now
	e.st.Running.PID = p.PID()
	if err := e.saveBestEffort(); err != nil {
		return err
	}
	return e.hit("agent-started")
}

// readConfirm looks at confirm.json for the current start. It returns "wrong"
// when the agent reports another version than the target during a trial.
func (e *Engine) readConfirm(now time.Time) string {
	var c launchproto.Confirm
	if err := launchproto.ReadJSON(filepath.Join(e.cfg.Layout.LauncherDir, launchproto.FileConfirm), &c); err != nil {
		return ""
	}
	if c.Version != launchproto.ProtocolVersion || c.LaunchID != e.launchID || c.PID != e.proc.PID() {
		return ""
	}
	if e.st.State == launchproto.StateTrial && normalizeVersion(c.AgentVersion) != e.st.Update.TargetVersion {
		return "wrong"
	}
	if e.confirmSeen.IsZero() {
		e.confirmSeen = now
		if e.st.Running != nil {
			e.st.Running.Confirmed = true
		}
		_ = e.saveBestEffort()
	}
	return "ok"
}
