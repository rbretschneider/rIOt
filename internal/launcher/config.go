// Package launcher is riot-launcher: the root/SYSTEM process that starts the
// agent, restarts it, verifies and swaps staged releases and rolls back
// (AGENT-UPDATE-001 AD-001 to AD-014).
package launcher

import (
	"crypto/ed25519"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/startentry"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// Config holds paths, limits and times only (AD-015, SEC-011). cmd/riot-launcher
// builds it with ProductionConfig; no flag or variable changes a value.
type Config struct {
	Layout  launchproto.Layout
	Version string
	// GOOS and GOARCH name the release asset of this machine.
	GOOS, GOARCH string

	Tick            time.Duration
	Settle          time.Duration
	HandoverWait    time.Duration
	PauseMin        time.Duration
	PauseMax        time.Duration
	PauseReset      time.Duration
	StoreEvery      time.Duration
	UninstallLinger time.Duration
	// MaxTickGap is the longest pause between two looks at a trial that still
	// counts as trial time. A longer one means that the machine slept.
	MaxTickGap    time.Duration
	MaxStarts     int
	RenameRetries int
	RenameWait    time.Duration
	LogMaxBytes   int64
}

// ProductionConfig is the one Config of the released launcher.
func ProductionConfig(l launchproto.Layout, version string) Config {
	return Config{
		Layout: l, Version: version, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Tick: time.Second, Settle: 60 * time.Second, HandoverWait: 120 * time.Second,
		PauseMin: time.Second, PauseMax: 60 * time.Second, PauseReset: 60 * time.Second,
		StoreEvery: 10 * time.Second, UninstallLinger: 5 * time.Second, MaxTickGap: 45 * time.Second,
		MaxStarts: launchproto.MaxStarts, RenameRetries: 10, RenameWait: 500 * time.Millisecond,
		LogMaxBytes: 5 << 20,
	}
}

// Clock gives the time. The real one has a monotonic reading.
type Clock interface{ Now() time.Time }

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// Process is a started agent.
type Process interface {
	PID() int
	// Exited reports the exit code once the process has ended.
	Exited() (code int, done bool)
	// Stop asks the process to end (stdin closed, SIGTERM) and kills it after
	// the grace time. It returns when the process is gone.
	Stop()
}

// ProcSpec is what a start needs.
type ProcSpec struct {
	Path, ConfigPath string
	Env              []string
}

// Starter starts the agent.
type Starter func(ProcSpec) (Process, error)

// Deps are the collaborators. NewDeps fills the real ones; tests replace them.
type Deps struct {
	Clock     Clock
	Start     Starter
	PublicKey func() (ed25519.PublicKey, error)
	// Trust applies AD-009 to the installed folders.
	Trust func(opt trustpath.Options) error
	// TrustFile applies the strict rule to one file and its parents (SEC-004).
	TrustFile   func(path string) error
	Sleep       func(time.Duration)
	RemoveEntry func() error
	Bootout     func() error
	Exit        func(code int)
	Log         *slog.Logger
}

// NewDeps returns the production collaborators for a configuration.
func NewDeps(cfg Config, log *slog.Logger) Deps {
	return Deps{
		Clock:       realClock{},
		Start:       startProcess(cfg),
		PublicKey:   releasekey.PublicKey,
		Trust:       func(opt trustpath.Options) error { return TrustCheck(cfg.Layout, opt) },
		TrustFile:   func(p string) error { return trustpath.Check([]string{p}, trustpath.Options{}) },
		Sleep:       time.Sleep,
		RemoveEntry: startentry.Remove,
		Bootout:     startentry.Bootout,
		Exit:        os.Exit,
		Log:         log,
	}
}
