package maintenance

import (
	"context"
	"io"
	"os"
	"strings"
	"time"
)

// The locked section of the plan library (PATCH-DASH-001 AD-004, "The section
// interface"; S8-01, C28).
//
// The review of slice 8 showed that a worker could leave out a check without
// anyone noticing. So the library gives a caller no parser, no argument list and
// no runner: it gives the steps below. Each step returns a closed type, and the
// next step accepts only that type. A value that is empty, belongs to another
// section or whose section is closed is refused with R16.
//
//	EarlyCheck   OpenSection   ReadState   PlanFull   ReadSecurityLists
//	TargetSelected / TargetSecurity   Prove   Download   Install   Verify
//	RestoreMarks   Close
//
// Nothing here takes a list of package names as install tokens. The tokens of a
// download or an install are those of a *ConfirmedTarget, which exists only after
// the second simulation P equalled T.

// aptFingerprintBudget is the most directory entries the fingerprint looks at.
// The limits per command (AD-004 time table) are in planbudget.go.
const aptFingerprintBudget = 1000

// ResultDownloadFailed is the code of a download that did not complete. Nothing
// is installed then. It is not one of the refusals R6 to R17.
const ResultDownloadFailed = "download_failed"

// HostFile names the few files the section reads through its host.
type HostFile int

const (
	// HostOSRelease is /etc/os-release, with the fallback of the usual link.
	HostOSRelease HostFile = iota + 1
	// HostExtendedStates is /var/lib/apt/extended_states; a missing file is "".
	HostExtendedStates
)

// PinFacts is what the host knows about pins without running apt.
type PinFacts struct {
	// Known is false when the preferences could not be read.
	Known bool
	// Any is true when /etc/apt/preferences exists or /etc/apt/preferences.d holds
	// any entry.
	Any bool
}

// HostLocks are the three package locks.
type HostLocks interface {
	// ChildFiles returns fresh duplicates of the lock descriptors for one command.
	ChildFiles() ([]*os.File, error)
	// Close closes the descriptors.
	Close() error
}

// HostCommand is one command the section asks its host to run. Only the section
// can make one; a host reads it through the accessors and runs exactly that.
type HostCommand struct {
	path   string
	args   []string
	limits CommandLimits
	sink   io.Writer
	files  []*os.File
	sealed bool
	locked bool
}

// lockDescriptors is the number of lock descriptors a locked command carries: one
// for each of the three package locks.
const lockDescriptors = 3

// Locked is true for a command that must run with the three lock descriptors.
// A host refuses a locked command that does not carry them (S8-14).
func (c HostCommand) Locked() bool { return c.locked }

// Path is the program.
func (c HostCommand) Path() string { return c.path }

// Args is a copy of the arguments.
func (c HostCommand) Args() []string { return append([]string(nil), c.args...) }

// Limits are the timeout, the grace and the byte caps.
func (c HostCommand) Limits() CommandLimits { return c.limits }

// Sink receives stdout when the output is too large to hold; nil otherwise.
func (c HostCommand) Sink() io.Writer { return c.sink }

// Files are the lock duplicates. The host closes them, on every path.
func (c HostCommand) Files() []*os.File { return c.files }

// Sealed is true for a command that the section built and checked. A host
// refuses any other.
func (c HostCommand) Sealed() bool { return c.sealed }

// Host is how a section reaches the machine: take the locks, run one command,
// read the few files, tell the time. LinuxHost is the only implementation outside
// tests.
type Host interface {
	TakeLocks(ctx context.Context) (HostLocks, error)
	Run(ctx context.Context, cmd HostCommand) (PlanOutput, error)
	ReadText(file HostFile) (string, error)
	DpkgJournalNonEmpty() (bool, error)
	// PackageLockBusy says whether another program holds the dpkg frontend lock
	// right now. The early check uses it: while it is busy, the state of the
	// packages is not judged (R14 is left to the locked step).
	PackageLockBusy() (bool, error)
	PinFacts() (PinFacts, error)
	ConfigFingerprint() (string, error)
	Now() time.Time
}

// PlanView is what the plan callback receives: the confirmed plan, to be saved
// before the download starts.
type PlanView struct {
	Tokens  []string
	Changes []PlanChange
	LeftOut LeftOutSummary
}

// SectionConfig has no silent defaults: every field must be set.
type SectionConfig struct {
	// PackageLimit is the most packages one run may install (110 in slice 9).
	PackageLimit int
	// End is the time at which the install must be over. The install starts only
	// with 15 minutes left before it.
	End time.Time
	// SavePlan stores the confirmed plan; an error stops the run before the download.
	SavePlan func(PlanView) error
	// Classify is collectors.ClassifyPackage.
	Classify func(name string) string
	// Compare is collectors.CompareDebVersion.
	Compare func(a, b string) int
}

func (c SectionConfig) validate(now time.Time) error {
	switch {
	case c.PackageLimit < 1 || c.PackageLimit > MaxPlanTokens:
		return refuse(PlanRefusePlanUnverified, "the section needs a package limit between 1 and %d", MaxPlanTokens)
	case c.End.IsZero() || !c.End.After(now):
		return refuse(PlanRefusePlanUnverified, "the section needs an end time in the future")
	case c.SavePlan == nil || c.Classify == nil || c.Compare == nil:
		return refuse(PlanRefusePlanUnverified, "the section needs a plan callback, a classifier and a version comparison")
	}
	return nil
}

// Section is one locked section. It is not safe for concurrent use.
type Section struct {
	cfg    SectionConfig
	host   Host
	locks  HostLocks
	closed bool

	argv      planArgv
	installed bool // Install ran once

	// The plan without pins runs at most once per section, whichever target step asks.
	noPinsRan  bool
	noPinsPlan *simPlan
	noPinsErr  error
	budget    *listBudget

	checked *CheckedState
}

// CheckedState is the result of ReadState.
type CheckedState struct {
	sec         *Section
	native      string
	state       *dpkgState
	marks       *autoMarks
	config      aptConfigFacts
	pins        PinFacts
	fingerprint string
}

// FullPlan is F, after the state tests and without a removal or downgrade.
type FullPlan struct {
	sec     *Section
	cs      *CheckedState
	plan    *simPlan
	changes []PlanChange
}

// SecurityLists are the offers of the counted and the dropped lists, each read to
// its end.
type SecurityLists struct {
	sec       *Section
	fp        *FullPlan
	selection indexSelection
	counted   *indexOffers
	dropped   *indexOffers
}

// Target is T. It is not installable: only Prove makes a ConfirmedTarget.
type Target struct {
	sec      *Section
	fp       *FullPlan
	target   *planTarget
	security bool
}

// ConfirmedTarget is T after the second simulation P equalled it and the plan was
// saved.
type ConfirmedTarget struct {
	sec    *Section
	target *Target
}

// DownloadedTarget is T with its archives downloaded.
type DownloadedTarget struct {
	sec    *Section
	target *Target
}

// InstallAttempt is the outcome of the install command, whatever it was.
type InstallAttempt struct {
	sec    *Section
	target *Target
	// Output is what the command printed and how it ended.
	Output PlanOutput
	// Started is false when the command could not be started; Verify never proves
	// an install that did not start or did not succeed (S8-17).
	Started bool
}

// VerifiedInstall exists only when the comparison, the audit, the journal and
// apt's check all passed.
type VerifiedInstall struct {
	sec *Section
}

// InstallDifference is the error of Verify: what differs from T.
type InstallDifference struct {
	Names  []string
	Detail string
	// CheckUnfinished is true when apt's check after the install did not run to an
	// end (it timed out, was stopped or could not be started). Names stays empty if
	// nothing else differs: the packages were installed, the proof was not finished.
	CheckUnfinished bool
}

func (d *InstallDifference) Error() string {
	return "the installed packages differ from the target: " + d.Detail + " " + strings.Join(d.Names, ", ")
}

// own refuses a value that belongs to no live section or to another one.
func (s *Section) own(v *Section) error {
	if s == nil || v == nil || v != s || s.closed || s.locks == nil {
		return refuse(PlanRefusePlanUnverified, "a step was given a value of another section, an empty value or a closed section")
	}
	return nil
}

// OpenSection takes the three locks (R6 busy, R16 unusable). The configuration is
// checked first.
func OpenSection(ctx context.Context, host Host, cfg SectionConfig) (*Section, error) {
	if host == nil {
		return nil, refuse(PlanRefusePlanUnverified, "the section needs a host")
	}
	if err := cfg.validate(host.Now()); err != nil {
		return nil, err
	}
	locks, err := host.TakeLocks(ctx)
	if err != nil {
		return nil, err
	}
	if locks == nil {
		return nil, refuse(PlanRefusePlanUnverified, "the host returned no locks")
	}
	return &Section{cfg: cfg, host: host, locks: locks, budget: newListBudget(MaxIndexBytes)}, nil
}

// Close closes the lock descriptors. It is safe to call twice and on a nil section.
func (s *Section) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	locks := s.locks
	s.locks = nil
	if locks == nil {
		return nil
	}
	return locks.Close()
}

// run executes one command of the fixed lists through the host. It adds the lock
// duplicates, the limit and the grace itself and refuses to run without held locks.
func (s *Section) run(ctx context.Context, cmd planCommand, limits CommandLimits, sink io.Writer) (PlanOutput, error) {
	if s == nil || s.closed || s.locks == nil {
		return PlanOutput{}, refuse(PlanRefusePlanUnverified, "no command runs without the package locks")
	}
	if !planCommandAllowed(s.argv, cmd.Path, cmd.Args) {
		return PlanOutput{}, refuse(PlanRefusePlanUnverified, "the command is outside the fixed plan")
	}
	return s.dispatch(ctx, cmd, limits, sink, true)
}

func (s *Section) dispatch(ctx context.Context, cmd planCommand, limits CommandLimits, sink io.Writer, locked bool) (PlanOutput, error) {
	if limits.Timeout <= 0 || limits.Grace <= 0 {
		return PlanOutput{}, refuse(PlanRefusePlanUnverified, "a command needs a timeout and a grace")
	}
	var files []*os.File
	if locked {
		var err error
		if files, err = s.locks.ChildFiles(); err != nil {
			return PlanOutput{}, refuse(PlanRefusePlanUnverified, "the lock descriptors cannot be duplicated: %v", err)
		}
		if len(files) != lockDescriptors {
			_ = closeFiles(files)
			return PlanOutput{}, refuse(PlanRefusePlanUnverified, "a locked command needs %d lock descriptors, the locks gave %d", lockDescriptors, len(files))
		}
	}
	return s.host.Run(ctx, HostCommand{path: cmd.Path, args: append([]string(nil), cmd.Args...), limits: limits, sink: sink, files: files, sealed: true, locked: locked})
}

func quick(timeout time.Duration) CommandLimits {
	return CommandLimits{Timeout: timeout, Grace: planGraceQuick}
}

// within caps the limits of one command by what is left of its step. Every step
// has one deadline, whatever the number of its commands (S8-18); a zero end means
// the step has no deadline of its own.
func (s *Section) within(end time.Time, limits CommandLimits) (CommandLimits, error) {
	if end.IsZero() {
		return limits, nil
	}
	left := end.Sub(s.host.Now())
	if left <= 0 {
		return limits, refuse(PlanRefusePlanUnverified, "the step has no time left for another command")
	}
	if left < limits.Timeout {
		limits.Timeout = left
	}
	return limits, nil
}

// ranOK turns a command that could not run to an end into R16.
func ranOK(out PlanOutput, err error) (PlanOutput, error) {
	if err != nil {
		if r, ok := err.(*Refusal); ok {
			return out, r
		}
		return out, refuse(PlanRefusePlanUnverified, "a command could not be run: %v", err)
	}
	return out, nil
}

// readStateOutputs runs the three read-only state commands and parses them.
func (s *Section) readStateOutputs(ctx context.Context, locked bool, end time.Time) (native string, state *dpkgState, audit PlanOutput, err error) {
	run := func(cmd planCommand) (PlanOutput, error) {
		limits, lerr := s.within(end, quick(limitState))
		if lerr != nil {
			return PlanOutput{}, lerr
		}
		var out PlanOutput
		var rerr error
		if locked {
			out, rerr = s.run(ctx, cmd, limits, nil)
		} else {
			out, rerr = s.dispatch(ctx, cmd, limits, nil, false)
		}
		return ranOK(out, rerr)
	}
	archOut, err := run(nativeArchCommand())
	if err != nil {
		return "", nil, PlanOutput{}, err
	}
	if native, err = parseNativeArch(archOut); err != nil {
		return "", nil, PlanOutput{}, err
	}
	qOut, err := run(stateQueryCommand())
	if err != nil {
		return "", nil, PlanOutput{}, err
	}
	if state, err = parseDpkgQuery(qOut, native); err != nil {
		return "", nil, PlanOutput{}, err
	}
	if audit, err = run(auditCommand()); err != nil {
		return "", nil, PlanOutput{}, err
	}
	return native, state, audit, nil
}

// EarlyCheck makes the cheap tests of AD-005 before the refresh and without the
// locks: the configuration, the state of the packages and, if names are given, the
// selection. It returns only an error; nothing read here is used later.
func EarlyCheck(ctx context.Context, host Host, cfg SectionConfig, names []string) error {
	if host == nil {
		return refuse(PlanRefusePlanUnverified, "the section needs a host")
	}
	if err := cfg.validate(host.Now()); err != nil {
		return err
	}
	s := &Section{cfg: cfg, host: host}
	// The journal is read first (AD-005). While another program holds the package
	// lock, an interrupted or unfinished state is its business: R14 is left to the
	// locked step, which waits for the lock (S8-15).
	busy, berr := host.PackageLockBusy()
	if berr != nil {
		return refuse(PlanRefusePlanUnverified, "the package lock cannot be probed: %v", berr)
	}
	nonEmpty, jerr := host.DpkgJournalNonEmpty()
	if !busy {
		if err := journalRefusal(nonEmpty, jerr); err != nil {
			return err
		}
	}
	// One deadline for the whole step, as the budget table counts it (S9-11).
	_, state, audit, err := s.readStateOutputs(ctx, false, host.Now().Add(limitState))
	if err != nil {
		return err
	}
	if !busy {
		if err := stateRefusal(state, audit); err != nil {
			return err
		}
	}
	if len(names) > 0 {
		return checkSelectionEarly(state, cfg.Classify, names)
	}
	return nil
}

// ReadState reads the state under the locks, in this order: the fingerprint of
// the apt configuration, apt-config dump, the dpkg journal, native architecture,
// dpkg-query, unfinished packages, dpkg --audit and the marks (R14, R16).
func (s *Section) ReadState(ctx context.Context) (*CheckedState, error) {
	if err := s.own(s); err != nil {
		return nil, err
	}
	// The fingerprint comes first, so a change of the configuration between it and
	// the directory check cannot go unseen (S8-16).
	fp, err := s.host.ConfigFingerprint()
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the apt configuration cannot be fingerprinted: %v", err)
	}
	// The commands of this step share one deadline of limitState (S9-11).
	stepEnd := s.host.Now().Add(limitState)
	cfgLimits, err := s.within(stepEnd, quick(limitState))
	if err != nil {
		return nil, err
	}
	out, err := ranOK(s.run(ctx, aptConfigCommand(), cfgLimits, nil))
	if err != nil {
		return nil, err
	}
	facts, err := checkAptConfig(out)
	if err != nil {
		return nil, err
	}
	nonEmpty, jerr := s.host.DpkgJournalNonEmpty()
	if err := journalRefusal(nonEmpty, jerr); err != nil {
		return nil, err
	}
	native, state, audit, err := s.readStateOutputs(ctx, true, stepEnd)
	if err != nil {
		return nil, err
	}
	if err := stateRefusal(state, audit); err != nil {
		return nil, err
	}
	text, err := s.host.ReadText(HostExtendedStates)
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "extended_states cannot be read: %v", err)
	}
	marks, err := parseExtendedStates(text, native)
	if err != nil {
		return nil, err
	}
	pins, err := s.host.PinFacts()
	if err != nil {
		pins = PinFacts{}
	}
	s.checked = &CheckedState{sec: s, native: native, state: state, marks: marks, config: facts, pins: pins, fingerprint: fp}
	return s.checked, nil
}

// Native is the native architecture.
func (c *CheckedState) Native() string {
	if c == nil {
		return ""
	}
	return c.native
}

// PlanFull runs F, parses it, compares it with the state and refuses a removal or
// downgrade (R12, R14, R16).
func (s *Section) PlanFull(ctx context.Context, cs *CheckedState) (*FullPlan, error) {
	if cs == nil {
		return nil, s.own(nil)
	}
	if err := s.own(cs.sec); err != nil {
		return nil, err
	}
	out, err := ranOK(s.run(ctx, fullPlanCommand(), CommandLimits{Timeout: limitPlan, Grace: planGraceQuick}, nil))
	if err != nil {
		return nil, err
	}
	plan, err := parseFullPlan(out)
	if err != nil {
		return nil, err
	}
	changes, err := plan.Resolve(cs.state, s.cfg.Compare)
	if err != nil {
		return nil, err
	}
	if err := checkFullPlan(changes); err != nil {
		return nil, err
	}
	if names := cs.state.Unfinished(); len(names) > 0 {
		return nil, refuseNames(PlanRefuseStateBroken, "packages are not fully installed", names)
	}
	return &FullPlan{sec: s, cs: cs, plan: plan, changes: changes}, nil
}

// Changes are the resolved lines of F, for the record. It is a copy.
func (f *FullPlan) Changes() []PlanChange {
	if f == nil {
		return nil
	}
	return append([]PlanChange(nil), f.changes...)
}

// ReadSecurityLists reads os-release, the index targets, applies the key rule and
// reads every counted and dropped list to its end (R13).
func (s *Section) ReadSecurityLists(ctx context.Context, fp *FullPlan) (*SecurityLists, error) {
	if fp == nil {
		return nil, s.own(nil)
	}
	if err := s.own(fp.sec); err != nil {
		return nil, err
	}
	text, err := s.host.ReadText(HostOSRelease)
	if err != nil {
		return nil, r13("os-release cannot be read: %v", err)
	}
	osr, err := parseOSRelease(text)
	if err != nil {
		return nil, err
	}
	if _, ok := archiveRowFor(osr); !ok {
		return nil, r13("this system has no security archive that the library knows")
	}
	out, err := ranOK(s.run(ctx, indexTargetsCommand(), CommandLimits{Timeout: limitTargets, Grace: planGraceQuick}, nil))
	if err != nil {
		return nil, r13("the index targets could not be read: %v", err)
	}
	targets, err := parseIndexTargets(out)
	if err != nil {
		return nil, err
	}
	selection, err := selectSecurityIndexes(osr, targets)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, group := range [][]indexTarget{selection.Counted, selection.Dropped} {
		for _, t := range group {
			files = append(files, t.Filename)
		}
	}
	s.argv.ListFiles = sortedUnique(files)
	wanted := map[string]bool{}
	for _, p := range fp.cs.state.Installed() {
		wanted[p.Name] = true
	}
	// All the list reads share one deadline of limitList, the step of the budget
	// table (S9-11).
	listEnd := s.host.Now().Add(limitList)
	read := func(group []indexTarget) (*indexOffers, error) {
		offers := newIndexOffers()
		for _, t := range group {
			cmd, cerr := catFileCommand(t.Filename)
			if cerr != nil {
				return nil, r13("a list file name is not usable")
			}
			reader := newIndexReader(wanted, offers, s.budget)
			limits, werr := s.within(listEnd, CommandLimits{Timeout: limitList, Grace: planGraceQuick, StderrBytes: MaxSimulationErrBytes})
			if werr != nil {
				return nil, r13("the lists were not read in time")
			}
			out, rerr := s.run(ctx, cmd, limits, reader)
			if rerr != nil {
				return nil, r13("a package list could not be read: %v", rerr)
			}
			if ferr := reader.finish(out); ferr != nil {
				return nil, ferr
			}
		}
		return offers, nil
	}
	counted, err := read(selection.Counted)
	if err != nil {
		return nil, err
	}
	dropped, err := read(selection.Dropped)
	if err != nil {
		return nil, err
	}
	return &SecurityLists{sec: s, fp: fp, selection: selection, counted: counted, dropped: dropped}, nil
}

// Sources names the origins of the counted lists for the result text.
func (l *SecurityLists) Sources() string {
	if l == nil {
		return ""
	}
	return formatSources(l.selection.Counted)
}

// pins builds the pin oracle of one target step (AD-013).
func (s *Section) pins(ctx context.Context, cs *CheckedState, counted, dropped *indexOffers) pinOracle {
	return &pinEvidence{
		state:   cs.state,
		cmp:     s.cfg.Compare,
		counted: counted,
		dropped: dropped,
		noPins:  cs.pins.Known && !cs.pins.Any && !cs.config.DefaultReleaseSet && !cs.config.DefaultReleaseScoped,
		noPinsPlan: func() (*simPlan, error) {
			if cs.config.DefaultReleaseScoped || !cs.pins.Known {
				return nil, refuse(PlanRefusePlanUnverified, "the pins of this host cannot be switched off for a plan")
			}
			if !s.noPinsRan {
				s.noPinsRan = true
				out, err := ranOK(s.run(ctx, noPinsPlanCommand(), CommandLimits{Timeout: limitNoPins, Grace: planGraceQuick}, nil))
				if err != nil {
					s.noPinsErr = err
				} else {
					s.noPinsPlan, s.noPinsErr = parseFullPlan(out)
				}
			}
			return s.noPinsPlan, s.noPinsErr
		},
	}
}

func (s *Section) targetInput(fp *FullPlan, pins pinOracle) targetInput {
	return targetInput{State: fp.cs.state, Plan: fp.plan, Changes: fp.changes, Class: s.cfg.Classify, Compare: s.cfg.Compare, Limit: s.cfg.PackageLimit, Pins: pins}
}

// TargetSelected builds T for Patch selected from the names of the request (R8 to
// R10, R16, R17). The names are only compared with the state and F; the tokens
// come from apt.
func (s *Section) TargetSelected(ctx context.Context, fp *FullPlan, names []string) (*Target, error) {
	if fp == nil {
		return nil, s.own(nil)
	}
	if err := s.own(fp.sec); err != nil {
		return nil, err
	}
	if err := checkSelectionEarly(fp.cs.state, s.cfg.Classify, names); err != nil {
		return nil, err
	}
	t, err := selectedTarget(s.targetInput(fp, s.pins(ctx, fp.cs, nil, nil)), names)
	if err != nil {
		return nil, err
	}
	return &Target{sec: s, fp: fp, target: t}, nil
}

// TargetSecurity builds T for Security only from the lists (R13, R16, R17).
func (s *Section) TargetSecurity(ctx context.Context, sl *SecurityLists) (*Target, error) {
	if sl == nil {
		return nil, s.own(nil)
	}
	if err := s.own(sl.sec); err != nil {
		return nil, err
	}
	t, err := securityTarget(securityInput{
		targetInput: s.targetInput(sl.fp, s.pins(ctx, sl.fp.cs, sl.counted, sl.dropped)),
		Selection:   sl.selection, Counted: sl.counted, Dropped: sl.dropped,
	})
	if err != nil {
		return nil, err
	}
	return &Target{sec: s, fp: sl.fp, target: t, security: true}, nil
}

// Tokens are the tokens of T, in plan order. A Target cannot be installed; the
// tokens are for the record.
func (t *Target) Tokens() []string {
	if t == nil || t.target == nil {
		return nil
	}
	return t.target.Tokens()
}

// Empty reports that nothing is to be installed.
func (t *Target) Empty() bool { return t == nil || t.target == nil || t.target.Empty() }

// Changes are the resolved lines of T. It is a copy.
func (t *Target) Changes() []PlanChange {
	if t == nil || t.target == nil {
		return nil
	}
	return append([]PlanChange(nil), t.target.Changes...)
}

// LeftOut is what Security only left out.
func (t *Target) LeftOut() LeftOutSummary {
	if t == nil || t.target == nil || !t.security {
		return LeftOutSummary{}
	}
	return t.target.LeftOut
}

// Prove runs the second simulation P for the tokens of T, compares it with T (R11,
// R12, R16) and then saves the plan through the callback. Only then does the
// section accept a download or an install for these tokens.
func (s *Section) Prove(ctx context.Context, t *Target) (*ConfirmedTarget, error) {
	if t == nil {
		return nil, s.own(nil)
	}
	if err := s.own(t.sec); err != nil {
		return nil, err
	}
	if t.target == nil || t.target.Empty() {
		return nil, refuse(PlanRefusePlanUnverified, "there is nothing to prove")
	}
	if s.argv.Confirmed {
		return nil, refuse(PlanRefusePlanUnverified, "a plan was already confirmed in this section")
	}
	tokens := t.target.Tokens()
	s.argv.Tokens, s.argv.Confirmed = tokens, false
	cmd, err := proofCommand(tokens)
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the tokens of the target are not usable")
	}
	out, err := ranOK(s.run(ctx, cmd, CommandLimits{Timeout: limitProof, Grace: planGraceQuick}, nil))
	if err != nil {
		return nil, err
	}
	plan, err := parseProofPlan(out)
	if err != nil {
		return nil, err
	}
	changes, err := plan.Resolve(t.fp.cs.state, s.cfg.Compare)
	if err != nil {
		return nil, err
	}
	if err := compareProof(t.target, changes); err != nil {
		return nil, err
	}
	view := PlanView{Tokens: tokens, Changes: t.Changes(), LeftOut: t.target.LeftOut}
	if err := s.cfg.SavePlan(view); err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the plan could not be saved: %v", err)
	}
	s.argv.Confirmed = true
	return &ConfirmedTarget{sec: s, target: t}, nil
}

// Tokens are the tokens of the confirmed target.
func (c *ConfirmedTarget) Tokens() []string {
	if c == nil {
		return nil
	}
	return c.target.Tokens()
}

// fingerprintCheck compares the configuration of apt with the one the state was
// read under. Any difference is R16 (SEC-010).
func (s *Section) fingerprintCheck(cs *CheckedState) error {
	now, err := s.host.ConfigFingerprint()
	if err != nil || now != cs.fingerprint {
		return refuse(PlanRefusePlanUnverified, "the apt configuration changed during the run")
	}
	return nil
}

// Download compares the fingerprint and downloads the archives of the confirmed
// target. It installs nothing. It ends in time for the install to keep its 15
// minutes.
func (s *Section) Download(ctx context.Context, c *ConfirmedTarget) (*DownloadedTarget, error) {
	if c == nil {
		return nil, s.own(nil)
	}
	if err := s.own(c.sec); err != nil {
		return nil, err
	}
	if !s.argv.Confirmed {
		return nil, refuse(PlanRefusePlanUnverified, "the target is not confirmed")
	}
	if err := s.fingerprintCheck(c.target.fp.cs); err != nil {
		return nil, err
	}
	left := s.cfg.End.Sub(s.host.Now()) - installReserve
	if left <= 0 {
		return nil, refuse(ResultDownloadFailed, "too little time is left to download and still keep the install reserve")
	}
	cmd, err := downloadCommand(c.target.Tokens())
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the tokens of the target are not usable")
	}
	out, err := s.run(ctx, cmd, CommandLimits{Timeout: left, Grace: planGraceQuick}, nil)
	if err != nil {
		return nil, refuse(ResultDownloadFailed, "the download could not be run: %v", err)
	}
	if !out.Succeeded() || out.StdoutCut {
		return nil, refuse(ResultDownloadFailed, "the download did not finish")
	}
	return &DownloadedTarget{sec: s, target: c.target}, nil
}

// Install compares the fingerprint, needs 15 minutes, and installs. It works once
// per section. The attempt is returned also when the command failed or was
// stopped; the error is for a command that was never started.
func (s *Section) Install(ctx context.Context, d *DownloadedTarget) (*InstallAttempt, error) {
	if d == nil {
		return nil, s.own(nil)
	}
	if err := s.own(d.sec); err != nil {
		return nil, err
	}
	if !s.argv.Confirmed {
		return nil, refuse(PlanRefusePlanUnverified, "the target is not confirmed")
	}
	if s.installed {
		return nil, refuse(PlanRefusePlanUnverified, "the install of this section already ran")
	}
	if err := s.fingerprintCheck(d.target.fp.cs); err != nil {
		return nil, err
	}
	left := s.cfg.End.Sub(s.host.Now())
	if left < installReserve {
		return nil, refuse(PlanRefusePlanUnverified, "less than %s is left for the install", installReserve)
	}
	cmd, err := installCommand(d.target.Tokens())
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the tokens of the target are not usable")
	}
	s.installed = true
	s.argv.Installed = true
	out, rerr := s.run(ctx, cmd, CommandLimits{Timeout: left, Grace: planGraceInstall}, nil)
	attempt := &InstallAttempt{sec: s, target: d.target, Output: out, Started: rerr == nil}
	if rerr != nil {
		attempt.Output.Interrupted = true
	}
	return attempt, nil
}

// Verify reads the state again, compares it with T, runs the audit, reads the
// journal and runs apt's check. It returns a VerifiedInstall only if all four
// passed; otherwise an *InstallDifference names what differs.
func (s *Section) Verify(ctx context.Context, a *InstallAttempt) (*VerifiedInstall, error) {
	if a == nil {
		return nil, s.own(nil)
	}
	if err := s.own(a.sec); err != nil {
		return nil, err
	}
	// Steps 12 to 15 have a budget of their own (AD-004): 15 seconds for the
	// comparison and 90 seconds for apt's check, each as one deadline.
	_, after, audit, err := s.readStateOutputs(ctx, true, s.host.Now().Add(limitState))
	if err != nil {
		return nil, err
	}
	var diff []string
	var detail []string
	if !a.Started || !a.Output.Succeeded() {
		detail = append(detail, "the install command did not succeed")
	}
	if names := verifyInstalled(a.target.fp.cs.state, after, a.target.target); len(names) > 0 {
		diff = append(diff, names...)
		detail = append(detail, "packages differ")
	}
	if aerr := stateRefusal(after, audit); aerr != nil {
		detail = append(detail, "state is not sound")
		if r, ok := aerr.(*Refusal); ok {
			diff = append(diff, r.Names...)
		}
	}
	nonEmpty, jerr := s.host.DpkgJournalNonEmpty()
	if jerr != nil || nonEmpty {
		detail = append(detail, "dpkg's journal is not empty")
	}
	chk, cerr := ranOK(s.run(ctx, checkCommand(), quick(limitCheck), nil))
	unfinished := cerr != nil || chk.TimedOut || chk.Interrupted
	if cerr != nil || !chk.Succeeded() || chk.StdoutCut || chk.StderrCut {
		detail = append(detail, "apt-get check failed")
	}
	if len(detail) > 0 {
		return nil, &InstallDifference{Names: sortedUnique(diff), Detail: strings.Join(detail, "; "), CheckUnfinished: unfinished}
	}
	return &VerifiedInstall{sec: s}, nil
}

// RestoreMarks puts back the automatic marks that the install turned manual with
// `apt-mark auto`, for the tokens of the attempt only. It returns the names whose
// mark is still wrong.
func (s *Section) RestoreMarks(ctx context.Context, a *InstallAttempt) ([]string, error) {
	if a == nil {
		return nil, s.own(nil)
	}
	if err := s.own(a.sec); err != nil {
		return nil, err
	}
	cs := a.target.fp.cs
	end := s.host.Now().Add(limitMarks)
	read := func() (*autoMarks, error) {
		text, err := s.host.ReadText(HostExtendedStates)
		if err != nil {
			return nil, refuse(PlanRefusePlanUnverified, "extended_states cannot be read: %v", err)
		}
		return parseExtendedStates(text, cs.native)
	}
	after, err := read()
	if err != nil {
		return nil, err
	}
	tokens := marksToRestore(cs.marks, after, a.target.target)
	if len(tokens) > 0 {
		s.argv.MarkTokens = tokens
		cmd, cerr := markAutoCommand(tokens)
		if cerr != nil {
			return nil, refuse(PlanRefusePlanUnverified, "the tokens of the marks are not usable")
		}
		limits, lerr := s.within(end, quick(limitMarks))
		if lerr != nil {
			return sortedUnique(namesOfTokens(tokens)), lerr
		}
		if _, rerr := ranOK(s.run(ctx, cmd, limits, nil)); rerr != nil {
			return sortedUnique(namesOfTokens(tokens)), rerr
		}
		if after, err = read(); err != nil {
			return nil, err
		}
	}
	_, state, _, err := s.readStateOutputs(ctx, true, end)
	if err != nil {
		return nil, err
	}
	return markDifferences(cs.marks, after, state.Installed()), nil
}

func namesOfTokens(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		n, _ := SplitToken(t)
		out = append(out, n)
	}
	return out
}

// configFingerprintAt is the fingerprint of everything that changes what apt does
// and that a run does not change itself: the source and preference files, the
// preferences file, apt.conf and every entry of apt.conf.d (S8-16). A change of
// any of them during a run is R16.
func configFingerprintAt(root string) (string, error) {
	scan := &aptScan{root: root, remaining: aptFingerprintBudget}
	if err := scan.addFile(aptSourcesListRel); err != nil {
		return "", err
	}
	if err := scan.addDir(aptSourcesDirRel, isAptSourcesName); err != nil {
		return "", err
	}
	if err := scan.addDir(aptPrefsDirRel, isAptPreferencesName); err != nil {
		return "", err
	}
	if err := scan.addFile("etc/apt/preferences"); err != nil {
		return "", err
	}
	if err := scan.addFile("etc/apt/apt.conf"); err != nil {
		return "", err
	}
	if err := scan.addDir("etc/apt/apt.conf.d", func(string) bool { return true }); err != nil {
		return "", err
	}
	return AptSourcesFingerprint(scan.entries), nil
}

// PlanRefuseRefreshFailed is R15, the strict refresh of the package lists failed.
// Putting back the list times is the caller's part (slice 9).
const PlanRefuseRefreshFailed = "refused_refresh_failed"

// RefreshLists runs the strict refresh of the package lists, before the locks are
// taken. The output is returned in every case in which the command ran; the error
// is R15 when it did not end with exit 0, or R16 when it could not be run (S8-21).
func RefreshLists(ctx context.Context, host Host, cfg SectionConfig) (PlanOutput, error) {
	if host == nil {
		return PlanOutput{}, refuse(PlanRefusePlanUnverified, "the section needs a host")
	}
	if err := cfg.validate(host.Now()); err != nil {
		return PlanOutput{}, err
	}
	s := &Section{cfg: cfg, host: host}
	cmd := StrictRefreshCommand()
	if !planCommandAllowed(s.argv, cmd.Path, cmd.Args) {
		return PlanOutput{}, refuse(PlanRefusePlanUnverified, "the command is outside the fixed plan")
	}
	out, err := ranOK(s.dispatch(ctx, cmd, CommandLimits{Timeout: limitRefresh, Grace: planGraceQuick}, nil, false))
	if err != nil {
		return out, err
	}
	if !out.Succeeded() {
		return out, refuse(PlanRefuseRefreshFailed, "the refresh of the package lists did not succeed")
	}
	return out, nil
}

// KeySentence is the sentence that tells why a counted list has no named key, or
// "" if every counted list has one. It is the text the result must show (S8-21).
func (l *SecurityLists) KeySentence() string {
	if l == nil || l.sec == nil || l.fp == nil {
		return ""
	}
	apt, _ := l.fp.cs.state.Version("apt")
	return l.selection.KeySentence(apt, l.sec.cfg.Compare)
}
