package maintenance

import (
	"errors"
	"io"
	"os"
	"reflect"
	"time"
)

// Fixed argument lists of the plan library and their check (PATCH-DASH-001 AD-004,
// SEC-001, SEC-002, C2).
//
// Two rules hold for every list built here:
//
//   - No version is ever passed to apt. The only variable part of any list is a
//     package token or a lists file, and a token comes from apt's own simulation
//     (a name, optionally with :ARCH), never from a request.
//   - A list is built, not parsed: PlanCommandAllowed rebuilds each list from the
//     saved plan and requires equality, so a command that is not exactly one of
//     them is refused.

// Programs of the plan library.
const (
	AptGetPath    = "/usr/bin/apt-get"
	AptMarkPath   = "/usr/bin/apt-mark"
	DpkgPath      = "/usr/bin/dpkg"
	DpkgQueryPath = "/usr/bin/dpkg-query"
	AptHelperPath = "/usr/lib/apt/apt-helper"
)

// PlanCommand is a program path and its complete argument list.
type PlanCommand struct {
	Path string
	Args []string
}

// Grace between SIGTERM and SIGKILL (AD-004). A command that changes no package
// is killed 10 seconds after the stop signal; only the real install keeps the 90
// seconds of TerminationGrace, because stopping dpkg half way is the worst case.
const (
	PlanGraceQuick   = 10 * time.Second
	PlanGraceInstall = TerminationGrace
)

// CommandLimits bound one command. Nothing runs without a timeout and a grace.
type CommandLimits struct {
	// Timeout ends the command with SIGTERM. It must be positive.
	Timeout time.Duration
	// Grace is the wait between SIGTERM and SIGKILL. It must be positive.
	Grace time.Duration
	// StdoutBytes and StderrBytes cap what is kept of each stream; 0 means
	// MaxSimulationBytes and MaxSimulationErrBytes. A stream that exceeds its cap
	// is marked cut, and the parsers refuse a cut stream.
	StdoutBytes, StderrBytes int
}

// PlanCommandSpec is one command of the locked section.
type PlanCommandSpec struct {
	Command PlanCommand
	Limits  CommandLimits
	// Files are duplicates of the lock descriptors (AptLockSet.ChildFiles). They
	// become descriptors 3 and up of the child and are closed here, whatever
	// happens, so a duplicate never outlives the call in the parent.
	Files []*os.File
	// Sink, if set, receives stdout as it is written instead of the buffer, for
	// package lists too large to hold. A write error ends the command; the sink
	// must keep its own limit.
	Sink io.Writer
}

// ErrPlanToken is returned for a token that may not reach an argument list.
var ErrPlanToken = errors.New("a package token fails the plan grammar")

// hardenedOptions are set explicitly on every apt command of the locked section.
// Explicit "=false" wins over a host's apt.conf, also under Binary::apt-get::
// (T2, T8). Debug::NoLocking lets apt run while the helper holds the locks; it
// also switches off apt's own test for an interrupted dpkg, which is why root
// reads the journal itself (SEC-016).
func hardenedOptions() []string {
	return []string{
		"-o", "Debug::NoLocking=true",
		"-o", "APT::Get::Fix-Broken=false",
		"-o", "APT::Get::allow-downgrades=false",
		"-o", "APT::Get::allow-remove-essential=false",
		"-o", "APT::Get::allow-change-held-packages=false",
		"-o", "APT::Get::AllowUnauthenticated=false",
		"-o", "APT::Get::AutomaticRemove=false",
	}
}

// installOptions are the options of the three commands that name packages.
func installOptions() []string {
	return append([]string{
		"--only-upgrade", "--no-install-recommends",
		"-o", "APT::Cmd::Pattern-Only=true", "-o", "Acquire::Retries=0",
		"-o", "Dpkg::Options::=--force-confold", "-o", "Dpkg::Options::=--force-confdef",
		"-o", "APT::Get::Assume-Yes=false", "-o", "APT::Get::Force-Yes=false",
	}, hardenedOptions()...)
}

func checkTokens(tokens []string) error {
	if len(tokens) == 0 || len(tokens) > MaxPlanTokens {
		return ErrPlanToken
	}
	seen := map[string]bool{}
	for _, t := range tokens {
		if !ValidToken(t) || seen[t] {
			return ErrPlanToken
		}
		seen[t] = true
	}
	return nil
}

func namedCommand(front []string, tokens []string) (PlanCommand, error) {
	if err := checkTokens(tokens); err != nil {
		return PlanCommand{}, err
	}
	args := append(append([]string{}, front...), "install", "--")
	return PlanCommand{Path: AptGetPath, Args: append(args, tokens...)}, nil
}

// StrictRefreshCommand is the refresh of the new modes: no retries, and a
// partial failure ends with exit 100 (AD-007, X5).
func StrictRefreshCommand() PlanCommand {
	return PlanCommand{Path: AptGetPath, Args: []string{"-o", "Acquire::Retries=0", "-o", "APT::Update::Error-Mode=any", "update"}}
}

// FullPlanCommand simulates Patch everything. It leaves out --no-remove on
// purpose: a removal then shows in F and is refused with its name (R12).
func FullPlanCommand() PlanCommand {
	return PlanCommand{Path: AptGetPath, Args: append(append([]string{"-s"}, hardenedOptions()...), "dist-upgrade")}
}

// IndexTargetsCommand lists the package index files apt knows.
func IndexTargetsCommand() PlanCommand {
	return PlanCommand{Path: AptGetPath, Args: []string{"-o", "Debug::NoLocking=true", "indextargets", "Created-By: Packages"}}
}

// CatFileCommand streams one lists file, decompressed.
func CatFileCommand(file string) (PlanCommand, error) {
	if !ValidListFile(file) {
		return PlanCommand{}, ErrPlanToken
	}
	return PlanCommand{Path: AptHelperPath, Args: []string{"cat-file", file}}, nil
}

// ProofCommand simulates the install of the names of T: the second simulation P.
// It drops --trivial-only and --no-remove, so that extras and removals show.
func ProofCommand(tokens []string) (PlanCommand, error) {
	return namedCommand(append([]string{"-s"}, installOptions()...), tokens)
}

// DownloadCommand fetches the archives of T and installs nothing (M4).
func DownloadCommand(tokens []string) (PlanCommand, error) {
	return namedCommand(append([]string{"--download-only", "--trivial-only", "--no-remove"}, installOptions()...), tokens)
}

// InstallCommand is the one command that changes packages (AD-004). --trivial-only
// is a second line of defence only: it compares two counts, and the locks and P
// carry the argument (T5).
func InstallCommand(tokens []string) (PlanCommand, error) {
	return namedCommand(append([]string{"--trivial-only", "--no-remove"}, installOptions()...), tokens)
}

// CheckCommand is the look at the real result through apt. Fix-Broken is forced
// to false: with a host setting "true", a plain check reports success for a
// broken state (M12).
func CheckCommand() PlanCommand {
	return PlanCommand{Path: AptGetPath, Args: []string{"-o", "Debug::NoLocking=true", "-o", "APT::Get::Fix-Broken=false", "check"}}
}

// MarkAutoCommand puts back automatic marks that the install turned manual (X6).
func MarkAutoCommand(tokens []string) (PlanCommand, error) {
	if err := checkTokens(tokens); err != nil {
		return PlanCommand{}, err
	}
	return PlanCommand{Path: AptMarkPath, Args: append([]string{"-o", "Debug::NoLocking=true", "auto", "--"}, tokens...)}, nil
}

// StateQueryCommand reads the installed packages and their holds.
func StateQueryCommand() PlanCommand {
	return PlanCommand{Path: DpkgQueryPath, Args: []string{"-W", "-f=" + DpkgQueryFormat}}
}

// AuditCommand is `dpkg --audit`; the existing CommandAllowed knows it as well.
func AuditCommand() PlanCommand { return PlanCommand{Path: DpkgPath, Args: []string{"--audit"}} }

// NativeArchCommand prints the native architecture.
func NativeArchCommand() PlanCommand {
	return PlanCommand{Path: DpkgPath, Args: []string{"--print-architecture"}}
}

// PlanArgv is the saved plan that commands are checked against: the tokens of T,
// the lists files of the counted and dropped indexes, and the tokens whose
// automatic mark is put back.
type PlanArgv struct {
	Tokens     []string
	ListFiles  []string
	MarkTokens []string
}

// PlanCommandAllowed reports whether path and args are exactly one of the
// commands of the plan library for this plan. It rebuilds each list and requires
// equality; it never inspects an argument on its own.
func PlanCommandAllowed(plan PlanArgv, path string, args []string) bool {
	for _, want := range plan.allCommands() {
		if want.Path == path && reflect.DeepEqual(want.Args, args) {
			return true
		}
	}
	return false
}

func (p PlanArgv) allCommands() []PlanCommand {
	cmds := []PlanCommand{
		StrictRefreshCommand(), FullPlanCommand(), IndexTargetsCommand(), CheckCommand(),
		StateQueryCommand(), AuditCommand(), NativeArchCommand(),
	}
	for _, f := range p.ListFiles {
		if c, err := CatFileCommand(f); err == nil {
			cmds = append(cmds, c)
		}
	}
	for _, build := range []func([]string) (PlanCommand, error){ProofCommand, DownloadCommand, InstallCommand} {
		if c, err := build(p.Tokens); err == nil {
			cmds = append(cmds, c)
		}
	}
	if c, err := MarkAutoCommand(p.MarkTokens); err == nil {
		cmds = append(cmds, c)
	}
	return cmds
}
