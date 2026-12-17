package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
)

// AGENT-UPDATE-001 managed update (AD-010): the agent downloads and stages, the
// launcher verifies again and swaps. Every function here is reached only when
// a.su.launcher is not nil, which is never so on Linux.

const (
	// managedPrepareBudget bounds download and staging of one attempt (ADD 11).
	managedPrepareBudget = 5 * time.Minute
	// managedAnswerPolls x managedAnswerStep is how long the agent waits for the
	// launcher's answer to pending.json (30 s).
	managedAnswerPolls = 60
	managedAnswerStep  = 500 * time.Millisecond
	// managedWatchLimit is how long the watcher waits for a result after a restart.
	managedWatchLimit = 10 * time.Minute
	// managedUninstallWait is how long an uninstall waits for the launcher.
	managedUninstallWait = 30 * time.Second
	managedExitDelay     = 2 * time.Second
)

// managedRefusal is a failure before the swap: token and plain words.
type managedRefusal struct{ token, words string }

func (r *managedRefusal) Error() string { return launchproto.Message(r.token, r.words) }

func refusal(token, format string, args ...any) *managedRefusal {
	return &managedRefusal{token: token, words: fmt.Sprintf(format, args...)}
}

// refusalFromMessage turns a launcher status message back into a refusal.
func refusalFromMessage(msg string) *managedRefusal {
	tok, words := launchproto.SplitMessage(msg)
	if tok == "" {
		tok = launchproto.TokStateUnreadable
	}
	return &managedRefusal{token: tok, words: words}
}

// refusalMemory is update-refusal.json: the last refused {version, token}, so
// the same refusal is told once (FR-021, BR-003).
type refusalMemory struct {
	Version string `json:"version"`
	Token   string `json:"token"`
}

func (a *Agent) refusalFile() *atomicJSONFile {
	f := a.signedHandoffFile()
	return newAtomicJSONFile(filepath.Join(filepath.Dir(f.path), "update-refusal.json"), f.fs)
}

func (a *Agent) loadRefusal() refusalMemory {
	var m refusalMemory
	_, _ = a.refusalFile().Load(&m)
	return m
}

func (a *Agent) saveRefusal(m refusalMemory) {
	if err := a.refusalFile().Save(m); err != nil {
		slog.Warn("could not store the update refusal", "error", err)
	}
}

func (a *Agent) hasUnreportedHandoff() bool {
	var h updateHandoff
	found, err := a.signedHandoffFile().Load(&h)
	return err == nil && found && !h.Reported
}

// busy reports an update that is not finished: a request, or a state other than idle.
func busy(l launchproto.Layout) bool {
	if _, err := os.Lstat(l.StatePath(launchproto.FilePending)); err == nil {
		return true
	}
	var st launchproto.State
	if err := launchproto.ReadJSON(l.StatePath(launchproto.FileLauncher), &st); err == nil && st.State != launchproto.StateIdle {
		return true
	}
	return false
}

// prepareManaged is the whole agent side of one update: stage, hand-off file,
// pending.json last, then the launcher's answer. It returns errUpdateScheduled
// when the launcher accepted, a *managedRefusal when it did not, or a plain
// error when another update is running.
func (a *Agent) prepareManaged(ctx context.Context, origin string, downloadURL, checksumURL, signatureURL, suffix, target string, handoff func(digest string, at time.Time) error) error {
	m := a.su.launcher
	l := m.layout
	if busy(l) {
		return errors.New("another update is in progress")
	}
	ctx, cancel := context.WithTimeout(ctx, managedPrepareBudget)
	defer cancel()

	ok, handedOff := false, false
	defer func() {
		if !ok {
			if handedOff {
				// The caller reports this refusal. A hand-off that stayed would be
				// reported a second time after a restart and would hold back every
				// automatic check until then.
				_ = os.Remove(a.signedHandoffFile().path)
			}
			_ = os.Remove(l.StatePath(launchproto.FilePending))
			_ = os.RemoveAll(l.StagedDir)
		}
	}()
	_ = os.RemoveAll(l.StagedDir)
	if err := os.MkdirAll(l.StagedDir, 0o700); err != nil {
		return refusal(launchproto.TokCopyFailed, "the staging folder could not be created: %v", err)
	}
	p := &updatePipeline{paths: stagingPaths{
		binary:    filepath.Join(l.StagedDir, filepath.Base(l.AgentPath)),
		checksums: filepath.Join(l.StagedDir, launchproto.FileChecksums),
		signature: filepath.Join(l.StagedDir, launchproto.FileSignature),
	}}
	sum, err := p.downloadBinary(ctx, downloadURL)
	if err != nil {
		return downloadRefusal(err)
	}
	list, sig, err := fetchSignedChecksums(ctx, checksumURL, signatureURL)
	if err != nil {
		switch {
		case checksumURL == "":
			return refusal(launchproto.TokListMissing, "the release has no checksum list")
		case signatureURL == "":
			return refusal(launchproto.TokSignatureMissing, "the release is not signed")
		}
		return refusal(launchproto.TokDownloadFailed, "%v", err)
	}
	if r := a.verifyManaged(list, sig, suffix, sum); r != nil {
		return r
	}
	if err := p.stageSignedMaterial(list, sig); err != nil {
		if isNoSpaceError(err) {
			return refusal(launchproto.TokNoSpace, "not enough disk space to stage the update")
		}
		return refusal(launchproto.TokCopyFailed, "%v", err)
	}
	at := time.Now().UTC()
	if err := handoff(sum, at); err != nil {
		return refusal(launchproto.TokStateUnreadable, "the hand-off could not be stored: %v", err)
	}
	handedOff = true
	req := launchproto.Pending{
		Version: launchproto.ProtocolVersion, ID: launchproto.NewID(), Origin: origin,
		TargetVersion: target, FromVersion: a.version, SHA256: sum,
		ConfirmSeconds: a.config.Limits().UpdateConfirmMinutes * 60, RequestedAt: at,
	}
	if err := launchproto.WriteJSON(l.StatePath(launchproto.FilePending), req); err != nil {
		return refusal(launchproto.TokStateUnreadable, "the request could not be written: %v", err)
	}
	polls := managedAnswerPolls
	if a.su.statusPolls > 0 {
		polls = a.su.statusPolls
	}
	for i := 0; i < polls; i++ {
		if s, err := a.signedUpdateStatus(); err == nil && s.SHA256 == sum && !s.UpdatedAt.Before(at) {
			switch s.State {
			case "accepted", "installed":
				ok = true
				return errUpdateScheduled
			case "error", "deferred":
				return refusalFromMessage(s.Message)
			}
		}
		if !a.pauseFor(ctx, managedAnswerStep) {
			return refusal(launchproto.TokStateUnreadable, "the update was interrupted")
		}
	}
	return refusal(launchproto.TokStateUnreadable, "the launcher did not answer")
}

func downloadRefusal(err error) *managedRefusal {
	switch {
	case strings.Contains(err.Error(), "too large"):
		return refusal(launchproto.TokTooLarge, "%v", err)
	case isNoSpaceError(err):
		return refusal(launchproto.TokNoSpace, "not enough disk space for the download")
	}
	return refusal(launchproto.TokDownloadFailed, "%v", err)
}

// verifyManaged is the agent's own check before it hands the files over. The
// launcher repeats it on the bytes it installs.
func (a *Agent) verifyManaged(list, sig []byte, suffix, sum string) *managedRefusal {
	key := a.su.publicKey
	if key == nil {
		key = releasekey.PublicKey
	}
	pub, err := key()
	if err != nil {
		return refusal(launchproto.TokSignatureInvalid, "no usable release key: %v", err)
	}
	if err := releasekey.VerifySignature(pub, list, sig); err != nil {
		return refusal(launchproto.TokSignatureInvalid, "%v", err)
	}
	want, err := parseExpectedChecksum(list, suffix)
	if err != nil {
		return refusal(launchproto.TokEntryMissing, "%v", err)
	}
	if !strings.EqualFold(want, sum) {
		return refusal(launchproto.TokHashMismatch, "the download has hash %s, the signed list says %s", sum, want)
	}
	return nil
}

// handoffBuilder makes the hand-off written before pending.json (ADD 6.2).
func (a *Agent) handoffBuilder(commandID string, att updateAttempt) func(digest string, at time.Time) error {
	return func(digest string, at time.Time) error {
		h := updateHandoff{SHA256: digest, RequestedAt: at, CommandID: commandID, Launcher: true}
		if commandID == "" {
			h.AttemptID, h.FromVersion, h.ToVersion = att.ID, att.From, att.To
		}
		return a.persistSignedHandoff(h)
	}
}

func refusalWords(err error) (token, words string) {
	var r *managedRefusal
	if errors.As(err, &r) {
		return r.token, r.words
	}
	return "", err.Error()
}

// managedAutoUpdate is the automatic path of a managed agent. restart ends the
// process after the launcher accepted.
func (a *Agent) managedAutoUpdate(ctx context.Context, resp *UpdateCheckResponse, downloadURL, suffix string, restart func()) {
	m := a.su.launcher
	target := normalizeAgentVersion(resp.LatestVersion)
	if m.failed != "" && !isNewerVersion(target, m.failed) {
		slog.Debug("not trying a version that was rolled back", "failed", m.failed, "offered", target)
		return
	}
	if busy(m.layout) {
		slog.Debug("another update is in progress; checking again later")
		return // a trial runs: no event, the next check looks again
	}
	if a.hasUnreportedHandoff() {
		return
	}
	mem := a.loadRefusal()
	known := mem.Version == target
	if !known {
		slog.Info("update available", "current", a.version, "latest", target)
		a.reportUpdateEvent(ctx, models.EventAgentUpdateAvail, models.SeverityInfo,
			fmt.Sprintf("Agent update available: %s → %s", a.version, target))
	}
	if a.locks != nil {
		if _, _, ok := a.locks.TryLockAll([]string{models.TargetKeyHost}, "automatic-agent-update", models.ActionAgentUpdate); !ok {
			slog.Info("agent update deferred while host or Docker work is active")
			return
		}
	}
	keepLock := false
	defer func() {
		if !keepLock && a.locks != nil {
			a.locks.Unlock([]string{models.TargetKeyHost}, "automatic-agent-update")
		}
	}()
	att := newUpdateAttempt(a.version, target)
	ctx = withUpdateAttempt(ctx, att)
	err := a.prepareManaged(ctx, launchproto.OriginAuto, downloadURL, resp.ChecksumURL, resp.SignatureURL, suffix, target, a.handoffBuilder("", att))
	switch {
	case errors.Is(err, errUpdateScheduled):
		keepLock = true
		a.saveRefusal(refusalMemory{})
		a.sendUpdateEvent(ctx, buildUpdateEvent(models.EventAgentUpdateStarted, models.SeverityInfo,
			fmt.Sprintf("Agent update started: %s → %s", a.version, target), "", att), deliverAwait)
		slog.Info("the launcher accepted the update; exiting so it can swap")
		restart()
	case err != nil:
		tok, words := refusalWords(err)
		slog.Warn("update refused", "token", tok, "reason", words)
		if known && tok != "" && mem.Token == tok {
			return // told once
		}
		if tok != "" {
			a.saveRefusal(refusalMemory{Version: target, Token: tok})
		}
		a.sendUpdateEvent(ctx, buildUpdateEvent(models.EventAgentUpdateFailed, models.SeverityWarning,
			fmt.Sprintf("Agent update failed: %s", words), "", att), deliverFirstSync)
	}
}

// handleManagedUpdate is agent_update on a device under a launcher or without
// one (FR-022, FR-001).
func (a *Agent) handleManagedUpdate(ctx context.Context) (string, string) {
	m := a.su.launcher
	if !a.launcherManaged() {
		return "error", manualUpdateMessage
	}
	if !m.selfUpdate {
		return "error", fmt.Sprintf("update refused: %s (%s)", m.reason, m.detail)
	}
	goarm := ""
	if runtime.GOARCH == "arm" {
		goarm = goarmVersion()
	}
	resp, err := a.client.CheckForUpdate(ctx, a.version, runtime.GOOS, runtime.GOARCH, goarm)
	if err != nil {
		return "error", fmt.Sprintf("update check failed: %v", err)
	}
	if resp.LatestVersion == "" {
		return "error", "server has not reached release feed yet; cannot verify update"
	}
	if !resp.UpdateAvail {
		return "success", fmt.Sprintf("agent is already up to date (%s)", a.version)
	}
	target := normalizeAgentVersion(resp.LatestVersion)
	if !isNewerVersion(target, a.version) {
		return "error", fmt.Sprintf("refusing update: advertised version %s is not newer than %s", target, a.version)
	}
	suffix := platformSuffix(goarm)
	downloadURL, found := resp.Assets[suffix]
	if !found {
		return "error", fmt.Sprintf("no binary available for platform %s", suffix)
	}
	commandID, _ := ctx.Value(updateCommandIDKey{}).(string)
	att := updateAttempt{From: a.version, To: target}
	err = a.prepareManaged(ctx, launchproto.OriginCommand, downloadURL, resp.ChecksumURL, resp.SignatureURL, suffix, target, a.handoffBuilder(commandID, att))
	switch {
	case errors.Is(err, errUpdateScheduled):
		a.sendUpdateEvent(ctx, buildUpdateEvent(models.EventAgentUpdateStarted, models.SeverityInfo,
			fmt.Sprintf("Agent update started: %s → %s", a.version, target), commandID, att), deliverAsync)
		restart := a.restartHook
		if restart == nil {
			restart = a.restartSelf
		}
		go func() {
			a.sleep(context.Background(), managedExitDelay)
			restart()
		}()
		return "pending", "the launcher accepted the update; the result follows after the new version is confirmed"
	case err != nil:
		_, words := refusalWords(err)
		a.sendUpdateEvent(ctx, buildUpdateEvent(models.EventAgentUpdateFailed, models.SeverityWarning,
			fmt.Sprintf("Agent update failed: %s", words), commandID, att), deliverAsync)
		return "error", fmt.Sprintf("update failed: %s", words)
	}
	return "error", "update did not start"
}

// watchManagedHandoff waits for the launcher's result after a restart (AD-010):
// it never calls systemctl, and it gives up after ten minutes.
func (a *Agent) watchManagedHandoff(h updateHandoff) {
	a.cmdWG.Add(1)
	go func() {
		defer a.cmdWG.Done()
		ctx := a.commandContext()
		deadline := time.Now().Add(managedWatchLimit)
		if a.su.watchDeadline != nil {
			deadline = a.su.watchDeadline()
		}
		for {
			s, err := a.signedUpdateStatus()
			if err == nil && matchingSignedStatus(h, s) {
				switch s.State {
				case "error", "deferred":
					_, words := launchproto.SplitMessage(s.Message)
					a.finishSignedHandoff(h, false, fmt.Sprintf("version %s was rolled back: %s; running version %s", h.ToVersion, words, a.version))
					return
				case "installed":
					digest, e := a.signedRunningDigest()
					verified := e == nil && digest == h.SHA256
					msg := "installed digest does not match the running executable; completion remains unconfirmed"
					if verified {
						msg = "signed installation completion verified against running executable"
					}
					a.finishSignedHandoff(h, verified, msg)
					return
				}
			}
			if !time.Now().Before(deadline) {
				a.finishSignedHandoff(h, false, fmt.Sprintf("the launcher gave no result; running version %s", a.version))
				return
			}
			if a.maintenance().wait(ctx) != nil {
				return
			}
		}
	}()
}

// handleManagedUninstall asks the launcher to remove everything (AD-011).
func (a *Agent) handleManagedUninstall() (string, string) {
	m := a.su.launcher
	l := m.layout
	id := launchproto.NewID()
	req := launchproto.UninstallRequest{Version: launchproto.ProtocolVersion, ID: id, RequestedAt: time.Now().UTC()}
	if err := launchproto.WriteJSON(l.StatePath(launchproto.FileUninstall), req); err != nil {
		return "error", fmt.Sprintf("uninstall could not be requested: %v", err)
	}
	ctx := a.commandContext()
	polls := int(managedUninstallWait / managedAnswerStep)
	for i := 0; i < polls; i++ {
		var res launchproto.UninstallResult
		if err := launchproto.ReadJSON(l.StatePath(launchproto.FileUninstallRes), &res); err == nil && res.ID == id {
			if res.State == launchproto.UninstallDone {
				return "success", "uninstall completed; the start entry is removed and nothing starts again"
			}
			return "error", "uninstall failed: " + res.Message
		}
		if !a.pauseFor(ctx, managedAnswerStep) {
			break
		}
	}
	return "error", "uninstall could not be confirmed: the launcher gave no answer"
}

// performUnmanagedUninstall removes an agent that runs without a launcher on
// macOS or Windows: the start entry first, then the files, and on macOS the
// launchd job as the last act (AD-011).
func (a *Agent) performUnmanagedUninstall() {
	removeEntry := a.su.removeEntry
	bootout := a.su.bootout
	rm := a.su.removeAll
	exit := a.su.exit
	if (removeEntry == nil || bootout == nil || rm == nil || exit == nil) && inTestBinary() {
		slog.Error("refusing to uninstall inside a test binary")
		return
	}
	if removeEntry == nil {
		removeEntry = startEntryRemove
	}
	if bootout == nil {
		bootout = startEntryBootout
	}
	if rm == nil {
		rm = os.RemoveAll
	}
	if exit == nil {
		exit = os.Exit
	}
	if err := removeEntry(); err != nil {
		slog.Error("uninstall: the start entry could not be removed; nothing is deleted", "error", err)
		return
	}
	for _, p := range unmanagedUninstallPaths() {
		if err := rm(p); err != nil {
			slog.Warn("uninstall: could not remove", "path", p, "error", err)
		}
	}
	_ = bootout()
	exit(0)
}

func unmanagedUninstallPaths() []string {
	exe, _ := os.Executable()
	var paths []string
	if runtime.GOOS == "windows" {
		paths = append(paths, filepath.Dir(ConfigPath()))
	} else {
		paths = append(paths, "/etc/riot", "/var/lib/riot", "/var/log/riot")
	}
	if exe != "" {
		paths = append(paths, exe)
	}
	return paths
}

// managedAutoCheck continues runUpdateCheck for an agent under a launcher.
func (a *Agent) managedAutoCheck(ctx context.Context, resp *UpdateCheckResponse, goarm string, restart func()) {
	suffix := platformSuffix(goarm)
	downloadURL, ok := resp.Assets[suffix]
	if !ok {
		slog.Warn("no binary available for this platform", "platform", suffix)
		return
	}
	a.managedAutoUpdate(ctx, resp, downloadURL, suffix, restart)
}

// dropLegacyHandoff removes a hand-off an older agent wrote on macOS or
// Windows: nothing will ever answer it, and no event is sent (AD-010).
func (a *Agent) dropLegacyHandoff(h updateHandoff) bool {
	if a.su.launcher == nil || h.Launcher {
		return false
	}
	_ = os.Remove(a.signedHandoffFile().path)
	return true
}
