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
//   - A list is built, not parsed: planCommandAllowed rebuilds each list from the
//     saved plan and requires equality, so a command that is not exactly one of
//     them is refused.

// Programs of the plan library.
const (
	aptGetPath    = "/usr/bin/apt-get"
	aptMarkPath   = "/usr/bin/apt-mark"
	dpkgPath      = "/usr/bin/dpkg"
	dpkgQueryPath = "/usr/bin/dpkg-query"
	aptHelperPath = "/usr/lib/apt/apt-helper"
	aptConfigPath = "/usr/bin/apt-config"
)

// planCommand is a program path and its complete argument list.
type planCommand struct {
	Path string
	Args []string
}

// Grace between SIGTERM and SIGKILL (AD-004). A command that changes no package
// is killed 10 seconds after the stop signal; only the real install keeps the 90
// seconds of TerminationGrace, because stopping dpkg half way is the worst case.
const (
	planGraceQuick   = 10 * time.Second
	planGraceInstall = TerminationGrace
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

// planCommandSpec is one command of the locked section.
type planCommandSpec struct {
	Command planCommand
	Limits  CommandLimits
	// Files are duplicates of the lock descriptors (aptLockSet.ChildFiles). They
	// become descriptors 3 and up of the child and are closed here, whatever
	// happens, so a duplicate never outlives the call in the parent.
	Files []*os.File
	// Sink, if set, receives stdout as it is written instead of the buffer, for
	// package lists too large to hold. A write error ends the command; the sink
	// must keep its own limit.
	Sink io.Writer
}

// errPlanToken is returned for a token that may not reach an argument list.
var errPlanToken = errors.New("a package token fails the plan grammar")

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
		return errPlanToken
	}
	seen := map[string]bool{}
	for _, t := range tokens {
		if !ValidToken(t) || seen[t] {
			return errPlanToken
		}
		seen[t] = true
	}
	return nil
}

func namedCommand(front []string, tokens []string) (planCommand, error) {
	if err := checkTokens(tokens); err != nil {
		return planCommand{}, err
	}
	args := append(append([]string{}, front...), "install", "--")
	return planCommand{Path: aptGetPath, Args: append(args, tokens...)}, nil
}

// StrictRefreshCommand is the refresh of the new modes: no retries, and a
// partial failure ends with exit 100 (AD-007, X5).
func StrictRefreshCommand() planCommand {
	return planCommand{Path: aptGetPath, Args: []string{"-o", "Acquire::Retries=0", "-o", "APT::Update::Error-Mode=any", "update"}}
}

// fullPlanCommand simulates Patch everything. It leaves out --no-remove on
// purpose: a removal then shows in F and is refused with its name (R12).
func fullPlanCommand() planCommand {
	return planCommand{Path: aptGetPath, Args: append(append([]string{"-s"}, hardenedOptions()...), "dist-upgrade")}
}

// indexTargetsCommand lists the package index files apt knows.
func indexTargetsCommand() planCommand {
	return planCommand{Path: aptGetPath, Args: []string{"-o", "Debug::NoLocking=true", "indextargets", "Created-By: Packages"}}
}

// catFileCommand streams one lists file, decompressed.
func catFileCommand(file string) (planCommand, error) {
	if !validListFile(file) {
		return planCommand{}, errPlanToken
	}
	return planCommand{Path: aptHelperPath, Args: []string{"cat-file", file}}, nil
}

// proofCommand simulates the install of the names of T: the second simulation P.
// It drops --trivial-only and --no-remove, so that extras and removals show.
func proofCommand(tokens []string) (planCommand, error) {
	return namedCommand(append([]string{"-s"}, installOptions()...), tokens)
}

// downloadCommand fetches the archives of T and installs nothing (M4).
func downloadCommand(tokens []string) (planCommand, error) {
	return namedCommand(append([]string{"--download-only", "--trivial-only", "--no-remove"}, installOptions()...), tokens)
}

// installFront are the options that only the install command has. --trivial-only is
// a second line of defence only: it compares two counts, and the locks and P carry
// the argument (T5). Dpkg::Use-Pty=0 keeps dpkg in apt's own process group: with
// apt's default pty, dpkg and its maintainer scripts run in a group of their own,
// which the runner neither signals nor waits for, so a stopped or timed-out install
// left dpkg running behind the record (S9-01). The command line wins over any host
// setting. Only the new modes use this command; the argv of `full`, `security` and
// `repair` is unchanged.
var installFront = []string{"--trivial-only", "--no-remove", "-o", "Dpkg::Use-Pty=0"}

// installCommand is the one command that changes packages (AD-004).
func installCommand(tokens []string) (planCommand, error) {
	return namedCommand(append(append([]string{}, installFront...), installOptions()...), tokens)
}

// checkCommand is the look at the real result through apt. Fix-Broken is forced
// to false: with a host setting "true", a plain check reports success for a
// broken state (M12).
func checkCommand() planCommand {
	return planCommand{Path: aptGetPath, Args: []string{"-o", "Debug::NoLocking=true", "-o", "APT::Get::Fix-Broken=false", "check"}}
}

// markAutoCommand puts back automatic marks that the install turned manual (X6).
func markAutoCommand(tokens []string) (planCommand, error) {
	if err := checkTokens(tokens); err != nil {
		return planCommand{}, err
	}
	return planCommand{Path: aptMarkPath, Args: append([]string{"-o", "Debug::NoLocking=true", "auto", "--"}, tokens...)}, nil
}

// stateQueryCommand reads the installed packages and their holds.
func stateQueryCommand() planCommand {
	return planCommand{Path: dpkgQueryPath, Args: []string{"-W", "-f=" + DpkgQueryFormat}}
}

// auditCommand is `dpkg --audit`; the existing CommandAllowed knows it as well.
func auditCommand() planCommand { return planCommand{Path: dpkgPath, Args: []string{"--audit"}} }

// aptConfigCommand prints apt's configuration for the directory rule (C34).
func aptConfigCommand() planCommand {
	return planCommand{Path: aptConfigPath, Args: []string{"dump"}}
}

// noPinsPlanCommand is the plan of F with every pin switched off: evidence 3 of the
// pin rule (AD-013). The three options give an empty preferences file, an empty
// preferences directory and no default release.
func noPinsPlanCommand() planCommand {
	args := append([]string{"-s"}, hardenedOptions()...)
	args = append(args, "-o", "Dir::Etc::preferences=/dev/null", "-o", "Dir::Etc::preferencesparts=/dev/null", "-o", "APT::Default-Release=", "dist-upgrade")
	return planCommand{Path: aptGetPath, Args: args}
}

// nativeArchCommand prints the native architecture.
func nativeArchCommand() planCommand {
	return planCommand{Path: dpkgPath, Args: []string{"--print-architecture"}}
}

// planArgv is the saved plan that commands are checked against: the tokens of T,
// the lists files of the counted and dropped indexes, and the tokens whose
// automatic mark is put back.
type planArgv struct {
	// Tokens are the tokens of T. They allow the simulation P; download and install
	// only once Confirmed is set, which the section does after P equalled T.
	Tokens    []string
	Confirmed bool
	// Installed is set when the install ran; only then may marks be put back.
	Installed  bool
	ListFiles  []string
	MarkTokens []string
}

// planCommandAllowed reports whether path and args are exactly one of the
// commands of the plan library for this plan. It rebuilds each list and requires
// equality; it never inspects an argument on its own.
func planCommandAllowed(plan planArgv, path string, args []string) bool {
	for _, want := range plan.allCommands() {
		if want.Path == path && reflect.DeepEqual(want.Args, args) {
			return true
		}
	}
	return false
}

func (p planArgv) allCommands() []planCommand {
	cmds := []planCommand{
		StrictRefreshCommand(), fullPlanCommand(), indexTargetsCommand(), checkCommand(),
		stateQueryCommand(), auditCommand(), nativeArchCommand(), aptConfigCommand(), noPinsPlanCommand(),
	}
	for _, f := range p.ListFiles {
		if c, err := catFileCommand(f); err == nil {
			cmds = append(cmds, c)
		}
	}
	builders := []func([]string) (planCommand, error){proofCommand}
	if p.Confirmed {
		builders = append(builders, downloadCommand, installCommand)
	}
	for _, build := range builders {
		if c, err := build(p.Tokens); err == nil {
			cmds = append(cmds, c)
		}
	}
	if p.Installed {
		if c, err := markAutoCommand(p.MarkTokens); err == nil {
			cmds = append(cmds, c)
		}
	}
	return cmds
}
