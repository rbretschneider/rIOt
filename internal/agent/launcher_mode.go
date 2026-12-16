package agent

import (
	"crypto/ed25519"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/startentry"
)

// AGENT-UPDATE-001: the agent on macOS and Windows runs under riot-launcher.
// Everything here is inert on Linux and in any process where initLauncherMode
// did not run: a.su.launcher is nil and the old paths are taken.

// manualUpdateMessage is the command error of a device that cannot update itself.
const manualUpdateMessage = "This agent cannot update itself on this device. Update it by hand with the install script of the new release."

// launcherMode is what the environment told the agent at start (ADD 6.1).
type launcherMode struct {
	managed    bool
	tooOld     bool
	selfUpdate bool
	version    string
	launchID   string
	reason     string
	detail     string
	failed     string
	layout     launchproto.Layout
	stdinEnd   chan struct{}
}

// selfUpdateState is the agent's part of AGENT-UPDATE-001. Its function fields
// are nil in production; tests set them.
type selfUpdateState struct {
	launcher *launcherMode

	publicKey   func() (ed25519.PublicKey, error)
	removeEntry func() error
	bootout     func() error
	removeAll   func(path string) error
	exit        func(code int)
	statusPolls int
	// watchDeadline replaces the ten-minute limit of the managed watcher in tests.
	watchDeadline func() time.Time

	confirmed atomic.Bool
	logged    atomic.Bool
}

// knownCapabilityReasons is the fixed list the server accepts.
var knownCapabilityReasons = map[string]bool{
	models.SelfUpdateReasonNoLauncher:     true,
	models.SelfUpdateReasonLauncherTooOld: true,
	models.SelfUpdateReasonUnsafeFolder:   true,
}

// initLauncherMode reads the launcher's environment once and removes it, so no
// child of the agent inherits it (AD-007).
func (a *Agent) initLauncherMode(goos string, getenv func(string) string, layout func() (launchproto.Layout, error)) {
	if goos == "linux" {
		return
	}
	m := &launcherMode{}
	a.su.launcher = m
	defer unsetLauncherEnv()
	protoText := getenv(launchproto.EnvProtocol)
	if protoText == "" {
		return // started without a launcher
	}
	l, err := layout()
	if err != nil {
		slog.Warn("the launcher layout is unknown; treating this agent as unmanaged", "error", err)
		return
	}
	proto, perr := strconv.Atoi(protoText)
	m.layout = l
	m.version = getenv(launchproto.EnvVersion)
	m.launchID = getenv(launchproto.EnvLaunchID)
	if !launchproto.ValidID(m.launchID) {
		return
	}
	m.managed = true
	m.tooOld = perr != nil || proto < launchproto.ProtocolVersion
	m.selfUpdate = getenv(launchproto.EnvSelfUpdate) == "yes"
	m.reason = getenv(launchproto.EnvReason)
	m.detail = getenv(launchproto.EnvDetail)
	m.failed = normalizeAgentVersion(getenv(launchproto.EnvFailedVersion))
	if a.updateStatusReader == nil {
		a.updateStatusReader = func() (maintenance.UpdateStatus, error) { return readLauncherStatus(m.layout) }
	}
	if m.detail != "" {
		slog.Info("the launcher reports a problem with self-update", "reason", m.reason, "detail", m.detail)
	}
}

func unsetLauncherEnv() {
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, launchproto.EnvPrefix) {
			if i := strings.IndexByte(kv, '='); i > 0 {
				_ = os.Unsetenv(kv[:i])
			}
		}
	}
}

func readLauncherStatus(l launchproto.Layout) (maintenance.UpdateStatus, error) {
	var s maintenance.UpdateStatus
	if err := launchproto.ReadJSON(l.StatePath(launchproto.FileStatus), &s); err != nil {
		return s, err
	}
	return s, s.Validate()
}

func normalizeAgentVersion(v string) string { return strings.TrimPrefix(strings.TrimSpace(v), "v") }

// launcherManaged is true for a managed agent of a usable launcher.
func (a *Agent) launcherManaged() bool {
	m := a.su.launcher
	return m != nil && m.managed && !m.tooOld
}

// canSelfUpdate says whether this agent may install an update by itself.
func (a *Agent) canSelfUpdate() bool {
	return a.launcherManaged() && a.su.launcher.selfUpdate
}

// selfUpdateReport is the capability sent in every registration (FR-023). Linux
// agents send none.
func (a *Agent) selfUpdateReport() *models.SelfUpdateReport {
	m := a.su.launcher
	switch {
	case m == nil:
		return nil
	case !m.managed:
		return &models.SelfUpdateReport{Reason: models.SelfUpdateReasonNoLauncher}
	case m.tooOld:
		return &models.SelfUpdateReport{Reason: models.SelfUpdateReasonLauncherTooOld}
	case m.selfUpdate:
		return &models.SelfUpdateReport{Supported: true}
	}
	reason := m.reason
	if !knownCapabilityReasons[reason] {
		reason = models.SelfUpdateReasonUnknown
	}
	return &models.SelfUpdateReport{Reason: reason}
}

// logUnmanagedOnce is the one log line of FR-022 per process start.
func (a *Agent) logUnmanagedOnce() {
	if a.su.logged.CompareAndSwap(false, true) {
		rep := a.selfUpdateReport()
		reason := ""
		if rep != nil {
			reason = rep.Reason
		}
		slog.Info("this agent cannot update itself on this device; update it by hand with the install script of the new release", "reason", reason)
	}
}

// confirmLauncher writes confirm.json after the first accepted registration or
// heartbeat of this process (AD-006). A failure is retried at the next success.
func (a *Agent) confirmLauncher() {
	if !a.launcherManaged() || a.su.confirmed.Load() {
		return
	}
	m := a.su.launcher
	err := launchproto.WriteJSON(m.layout.StatePath(launchproto.FileConfirm), launchproto.Confirm{
		Version: launchproto.ProtocolVersion, LaunchID: m.launchID, PID: os.Getpid(),
		AgentVersion: a.version, ConfirmedAt: time.Now().UTC(),
	})
	if err != nil {
		slog.Warn("could not write the launcher confirmation", "error", err)
		return
	}
	a.su.confirmed.Store(true)
}

// startStdinWatch ends the agent when the launcher's pipe closes: the launcher
// holds the write end, so end of file means "stop" (AD-008).
func (a *Agent) startStdinWatch() {
	m := a.su.launcher
	if !a.launcherManaged() || m.stdinEnd != nil {
		return
	}
	m.stdinEnd = make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(m.stdinEnd)
	}()
}

// stdinEnded is nil (blocks forever) when there is no launcher pipe.
func (a *Agent) stdinEnded() <-chan struct{} {
	if m := a.su.launcher; m != nil {
		return m.stdinEnd
	}
	return nil
}

// isNoSpaceError recognises a full disk on every system.
func isNoSpaceError(err error) bool {
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	var en syscall.Errno
	return errors.As(err, &en) && (en == 112 || en == 39)
}

// selfUpdateDataDir is the folder of the refusal memory.
func selfUpdateDataDir() string { return filepath.Dir(OutboxPath()) }

func startEntryRemove() error  { return startentry.Remove() }
func startEntryBootout() error { return startentry.Bootout() }
