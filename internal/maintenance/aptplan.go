package maintenance

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Plan library (PATCH-DASH-001 slice 8, AD-002).
//
// This file is pure: it parses what `apt-get -s` printed, resolves it against
// the installed state, and decides which packages a run may touch. Nothing in
// the helper calls it yet. Every function here either returns a proof or a
// *Refusal; text from apt, from index files and from a request never becomes an
// approval on its own (ADD 12.4 rule 22).

// Refusal codes. They are the codes of ADD 6.3 that only the root side decides.
const (
	PlanRefuseInvalidSelection = "refused_invalid_selection"    // R8
	PlanRefuseNotUpgradable    = "refused_not_upgradable"       // R9
	PlanRefuseHeldOrKernelGPU  = "refused_held_or_reboot_class" // R10
	PlanRefuseNeedsOthers      = "refused_needs_other_packages" // R11
	PlanRefuseRemovalDowngrade = "refused_removal_or_downgrade" // R12
	PlanRefuseSecurityUnknown  = "refused_security_set_unknown" // R13
	PlanRefuseStateBroken      = "refused_package_state_broken" // R14
	PlanRefusePlanUnverified   = "refused_plan_unverified"      // R16
	PlanRefuseIncompleteFamily = "refused_incomplete_family"    // R17
	PlanRefuseBusy             = "refused_busy"                 // R6 from root
)

// Reasons inside an R17 refusal, in the order a message names them: held first,
// then kept back, then not provable, then the packages the selection lacks.
const (
	GroupHeld       = "held"
	GroupKeptBack   = "kept_back"
	GroupPinned      = "pinned"
	GroupUnproven   = "not_provable"
	GroupMissing    = "missing"
	GroupKernelFam  = "kernel_family"
	GroupNotInstall = "not_installed"
	GroupNotUpgrade = "not_upgradable"
	GroupHeldClass  = "held_or_kernel_gpu"
)

// Bounds of this file. Every input is size-limited by the reader before it gets
// here; these are the structural limits.
const (
	// MaxSimulationBytes is the most stdout of one simulation that is read.
	MaxSimulationBytes = 4 << 20
	// MaxSimulationErrBytes is the most stderr of one command that is kept.
	MaxSimulationErrBytes = 256 << 10
	// MaxPlanChanges is the most Inst, Remv and Conf lines of one simulation.
	MaxPlanChanges = 20000
	// MaxPlanTokens is the most packages one run may name (FRD section 7).
	MaxPlanTokens = 500
	// MaxSelectedNames is the most names a request may carry (FRD section 7).
	MaxSelectedNames = 100

	maxPlanLine     = 4096
	maxVersionBytes = 128
	maxNameBytes    = 128
	maxArchBytes    = 16
	maxTrailBytes   = 1024
	maxKeptBack     = MaxPlanChanges
)

// Refusal is a decision of the plan library to install nothing.
type Refusal struct {
	Code string
	// Names are the packages the message names, as tokens, in a fixed order.
	Names []string
	// Family is the label of the family, for R17.
	Family string
	// Groups say why each name is listed. Order is significant.
	Groups []RefusalGroup
	Detail string
}

// RefusalGroup is one reason with the packages it applies to.
type RefusalGroup struct {
	Reason string
	Names  []string
}

func (r *Refusal) Error() string {
	var b strings.Builder
	b.WriteString(r.Code)
	if r.Family != "" {
		b.WriteString(" (" + r.Family + ")")
	}
	if r.Detail != "" {
		b.WriteString(": " + r.Detail)
	}
	if len(r.Names) > 0 {
		b.WriteString(": " + strings.Join(r.Names, ", "))
	}
	return b.String()
}

// RefusalCode returns the code of a *Refusal in err's chain, or "".
func RefusalCode(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}

func refuse(code, format string, args ...any) *Refusal {
	return &Refusal{Code: code, Detail: fmt.Sprintf(format, args...)}
}

func refuseNames(code, detail string, names []string) *Refusal {
	return &Refusal{Code: code, Detail: detail, Names: sortedUnique(names)}
}

func sortedUnique(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	n := 0
	for i, s := range out {
		if i == 0 || s != out[i-1] {
			out[n] = s
			n++
		}
	}
	return out[:n]
}

// ValidPackageName is the request grammar of FRD section 7:
// ^[a-z0-9][a-z0-9+.-]{1,127}$. A name that passes it can still be unusable
// (`foo-` and `foo+` pass), which is why names only ever select from F.
func ValidPackageName(s string) bool {
	if len(s) < 2 || len(s) > maxNameBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '+' || c == '.' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// ValidArch is ^[a-z0-9-]{1,16}$.
func ValidArch(s string) bool {
	if len(s) == 0 || len(s) > maxArchBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '-' {
			return false
		}
	}
	return true
}

// ValidPackageVersion is ^[0-9A-Za-z][0-9A-Za-z.+:~-]{0,127}$ (SEC-012).
func ValidPackageVersion(s string) bool {
	if len(s) == 0 || len(s) > maxVersionBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c == '.' || c == '+' || c == ':' || c == '~' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// ValidToken is a package name with an optional :ARCH, exactly as apt prints it
// and as it may be given to apt. It must not end in "-", which apt reads as a
// removal. No token holds "=", "/" or a space, so a token is never a version, a
// release or an option.
func ValidToken(s string) bool {
	if s == "" || strings.HasSuffix(s, "-") {
		return false
	}
	name, arch := SplitToken(s)
	if !ValidPackageName(name) {
		return false
	}
	if !strings.Contains(s, ":") {
		return true
	}
	return ValidArch(arch)
}

// SplitToken splits "name:arch" at its only colon. A token with no colon has an
// empty arch.
func SplitToken(tok string) (name, arch string) {
	if i := strings.IndexByte(tok, ':'); i >= 0 {
		return tok[:i], tok[i+1:]
	}
	return tok, ""
}

// PlanOutput is what one command printed, with stdout and stderr kept apart
// (ADD 12.4 rule 4). A cut stream, a timeout or an interruption is never a
// partial answer: the parsers refuse it.
type PlanOutput struct {
	Stdout, Stderr       string
	ExitCode             int
	StdoutCut, StderrCut bool
	TimedOut             bool
	Interrupted          bool
}

// Unusable reports an output that cannot be trusted as complete.
func (o PlanOutput) Unusable() bool {
	return o.StdoutCut || o.TimedOut || o.Interrupted
}

// Succeeded is a complete answer with exit code 0.
func (o PlanOutput) Succeeded() bool {
	return !o.Unusable() && !o.StderrCut && o.ExitCode == 0
}

// simLine is one parsed Inst or Remv line.
type simLine struct {
	remove    bool
	token     string
	name      string
	tokenArch string
	old       string
	new       string
	newArch   string
}

// simSummary is apt's classic summary line.
type simSummary struct {
	Upgraded, NewlyInstalled, ToRemove, NotUpgraded int
}

// simPlan is a parsed `apt-get -s` output. It carries only text that passed the
// grammar.
type simPlan struct {
	lines   []simLine
	summary *simSummary
	// keptBack is the block "The following packages have been kept back:", nil if
	// there was none. It is only usable together with a summary whose "not
	// upgraded" count equals its length, and only after resolve has matched every
	// name of it to an installed instance (AD-013, S8-02).
	keptBack map[string]bool
	// keptTokens counts the names of the block as printed; keptReadable is false if
	// one of them failed the grammar or the block came twice.
	keptTokens   int
	keptReadable bool
	// keptInstances caches the installed instances that the block names, for keptState.
	keptInstances map[string]bool
	keptResolved  bool
	keptState     *dpkgState
}

// parseFullPlan parses the simulation F of `apt-get -s dist-upgrade`. Unmet
// dependencies are R14, every other fault R16.
func parseFullPlan(out PlanOutput) (*simPlan, error) {
	return parseSimulation(out, PlanRefuseStateBroken)
}

// parseProofPlan parses the simulation P of the chosen names. There an unmet
// dependency means that the chosen set needs something else (R11).
func parseProofPlan(out PlanOutput) (*simPlan, error) {
	return parseSimulation(out, PlanRefuseNeedsOthers)
}

// parseSimulation reads a simulation. Besides the line forms of AD-002 it makes
// these tests, each of which only ever refuses:
//
//   - no carriage return anywhere in stdout: a "\r" would hide the rest of a line
//     from every parser that splits at "\n" (QA8-D1);
//   - after the first plan line every line that is not empty is a plan line: a
//     repository label with a line break makes apt print the rest of a plan line on
//     a line of its own, and read alone, the first half shows a wrong architecture
//     (S8-08);
//   - if the summary line is there, its counts of upgraded, newly installed and
//     removed packages equal the plan lines that were read (S8-02);
//   - a package is never named twice, a repeated Conf line included (S8-12).
func parseSimulation(out PlanOutput, unmetCode string) (*simPlan, error) {
	if out.Unusable() {
		return nil, refuse(PlanRefusePlanUnverified, "the simulation was cut, timed out or was interrupted")
	}
	if len(out.Stdout) > MaxSimulationBytes {
		return nil, refuse(PlanRefusePlanUnverified, "the simulation is larger than %d bytes", MaxSimulationBytes)
	}
	if out.ExitCode != 0 {
		if hasUnmetDependencies(out.Stderr) {
			return nil, refuse(unmetCode, "unmet dependencies")
		}
		return nil, refuse(PlanRefusePlanUnverified, "the simulation exited with code %d", out.ExitCode)
	}
	if strings.IndexByte(out.Stdout, '\r') >= 0 {
		return nil, refuse(PlanRefusePlanUnverified, "the simulation holds a carriage return")
	}
	plan := &simPlan{keptReadable: true}
	seen := map[string]bool{}
	confs := []simLine{}
	summaries := 0
	inKept := false
	seenPlanLine := false
	var upgraded, installed, removed int
	rest := out.Stdout
	for rest != "" {
		line := rest
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = ""
		}
		if inKept {
			if strings.HasPrefix(line, "  ") {
				for _, tok := range strings.Fields(line) {
					plan.keptTokens++
					if plan.keptTokens > maxKeptBack || !ValidToken(tok) {
						plan.keptReadable = false
						continue
					}
					plan.keptBack[tok] = true
				}
				continue
			}
			inKept = false
		}
		if seenPlanLine && line != "" && !isPlanKeyword(line) {
			return nil, refuse(PlanRefusePlanUnverified, "a line that is not a plan line follows the plan lines")
		}
		switch {
		case isPlanKeyword(line):
			seenPlanLine = true
			if len(line) > maxPlanLine {
				return nil, refuse(PlanRefusePlanUnverified, "a plan line is longer than %d bytes", maxPlanLine)
			}
			if len(plan.lines)+len(confs) >= MaxPlanChanges {
				return nil, refuse(PlanRefusePlanUnverified, "the plan has more than %d lines", MaxPlanChanges)
			}
			sl, kind, err := parsePlanLine(line)
			if err != nil {
				return nil, refuse(PlanRefusePlanUnverified, "unreadable plan line: %v", err)
			}
			key := kind + " " + sl.token
			if seen[key] {
				return nil, refuse(PlanRefusePlanUnverified, "duplicate plan line for %s", sl.token)
			}
			seen[key] = true
			switch {
			case kind == "Conf":
				confs = append(confs, sl)
			case sl.remove:
				removed++
				plan.lines = append(plan.lines, sl)
			case sl.old != "":
				upgraded++
				plan.lines = append(plan.lines, sl)
			default:
				installed++
				plan.lines = append(plan.lines, sl)
			}
		case line == "The following packages have been kept back:":
			if plan.keptBack != nil {
				plan.keptReadable = false
			}
			plan.keptBack = map[string]bool{}
			inKept = true
		default:
			if s, ok := parseSummaryLine(line); ok {
				summaries++
				plan.summary = &s
			} else if isNotFullyInstalledLine(line) {
				return nil, refuse(PlanRefuseStateBroken, "apt reports packages that are not fully installed or removed")
			}
		}
	}
	unpacked := map[string]string{}
	for _, l := range plan.lines {
		if !l.remove {
			unpacked[l.token] = l.new
		}
	}
	for _, c := range confs {
		if v, ok := unpacked[c.token]; !ok || v != c.new {
			return nil, refuse(PlanRefusePlanUnverified, "configure line for %s has no unpack line", c.token)
		}
	}
	if summaries != 1 {
		plan.summary = nil
	}
	if s := plan.summary; s != nil && (s.Upgraded != upgraded || s.NewlyInstalled != installed || s.ToRemove != removed) {
		return nil, refuse(PlanRefusePlanUnverified,
			"the summary counts %d upgraded, %d new and %d removed, the plan lines %d, %d and %d",
			s.Upgraded, s.NewlyInstalled, s.ToRemove, upgraded, installed, removed)
	}
	return plan, nil
}

// isPlanKeyword reports a line that starts with Inst, Remv, Conf or Purg as a
// word of its own. "Installing:" of apt 3's other output style is not one.
func isPlanKeyword(line string) bool {
	if len(line) < 4 || (len(line) > 4 && line[4] != ' ') {
		return false
	}
	switch line[:4] {
	case "Inst", "Remv", "Conf", "Purg":
		return true
	}
	return false
}

func hasUnmetDependencies(stderr string) bool {
	for rest := stderr; rest != ""; {
		line := rest
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i], rest[i+1:]
		} else {
			rest = ""
		}
		if strings.HasPrefix(line, "E: Unmet dependencies") || strings.HasPrefix(line, "Error: Unmet dependencies") {
			return true
		}
	}
	return false
}

func isNotFullyInstalledLine(line string) bool {
	_, rest, ok := cutNumber(line)
	return ok && rest == " not fully installed or removed."
}

// parseSummaryLine reads "N upgraded, M newly installed, K to remove and J not
// upgraded." and nothing else (a host setting can change the wording; then the
// proof is simply not available).
func parseSummaryLine(line string) (simSummary, bool) {
	var s simSummary
	var ok bool
	var rest string
	if s.Upgraded, rest, ok = cutNumber(line); !ok || !strings.HasPrefix(rest, " upgraded, ") {
		return s, false
	}
	rest = rest[len(" upgraded, "):]
	if s.NewlyInstalled, rest, ok = cutNumber(rest); !ok || !strings.HasPrefix(rest, " newly installed, ") {
		return s, false
	}
	rest = rest[len(" newly installed, "):]
	if s.ToRemove, rest, ok = cutNumber(rest); !ok || !strings.HasPrefix(rest, " to remove and ") {
		return s, false
	}
	rest = rest[len(" to remove and "):]
	if s.NotUpgraded, rest, ok = cutNumber(rest); !ok || rest != " not upgraded." {
		return s, false
	}
	return s, true
}

// cutNumber reads a leading decimal number of at most 7 digits.
func cutNumber(s string) (int, string, bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 7 {
		return 0, s, false
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0, s, false
	}
	return n, s[i:], true
}

// parsePlanLine reads one Inst, Remv or Conf line (ADD AD-002):
//
//	Inst TOKEN [OLD] (NEW <anything> [ARCH]) [<anything>] ...
//	Inst TOKEN (NEW <anything> [ARCH])
//	Remv TOKEN [OLD] [<anything>] ...
//	Conf TOKEN (NEW <anything> [ARCH])
//
// The closing parenthesis is the last ")" of the line, because a repository
// label may contain one, and ARCH is the last bracket before it. Text between
// NEW and ARCH, and text after the parenthesis, is never interpreted. Any other
// line that starts with Inst, Remv, Conf or Purg is refused.
func parsePlanLine(line string) (simLine, string, error) {
	var sl simLine
	kind := line[:4]
	if kind == "Purg" {
		return sl, kind, errors.New("a purge line")
	}
	if len(line) < 6 || line[4] != ' ' {
		return sl, kind, errors.New("no token")
	}
	body := line[5:]
	sp := strings.IndexByte(body, ' ')
	tok := body
	rest := ""
	if sp >= 0 {
		tok, rest = body[:sp], body[sp+1:]
	}
	if !ValidToken(tok) {
		return sl, kind, fmt.Errorf("token %q is not a package name", clip(tok))
	}
	sl.token = tok
	sl.name, sl.tokenArch = SplitToken(tok)
	if kind == "Remv" {
		sl.remove = true
		old, trailing, hasOld := cutBracket(rest)
		if rest != "" && !hasOld {
			return sl, kind, errors.New("text after the removal token")
		}
		if hasOld && ValidPackageVersion(old) {
			sl.old = old
		}
		if !validTrailing(trailing) {
			return sl, kind, errors.New("unreadable text after the removal")
		}
		return sl, kind, nil
	}
	if kind != "Inst" && kind != "Conf" {
		return sl, kind, errors.New("unknown plan line")
	}
	if strings.HasPrefix(rest, "[") {
		if kind == "Conf" {
			return sl, kind, errors.New("old version in a configure line")
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 || end+2 >= len(rest) || rest[end+1] != ' ' {
			return sl, kind, errors.New("unreadable old version")
		}
		if sl.old = rest[1:end]; !ValidPackageVersion(sl.old) {
			return sl, kind, fmt.Errorf("old version %q fails the version grammar", clip(sl.old))
		}
		rest = rest[end+2:]
	}
	if !strings.HasPrefix(rest, "(") {
		return sl, kind, errors.New("no version group")
	}
	closing := strings.LastIndexByte(rest, ')')
	if closing < 0 {
		return sl, kind, errors.New("version group is not closed")
	}
	inner, trailing := rest[1:closing], rest[closing+1:]
	if !validTrailing(trailing) {
		return sl, kind, errors.New("unreadable text after the version group")
	}
	sp = strings.IndexByte(inner, ' ')
	if sp < 0 {
		return sl, kind, errors.New("no origin group")
	}
	sl.new = inner[:sp]
	if !ValidPackageVersion(sl.new) {
		return sl, kind, fmt.Errorf("new version %q fails the version grammar", clip(sl.new))
	}
	tail := inner[sp+1:]
	if !strings.HasSuffix(tail, "]") {
		return sl, kind, errors.New("no architecture bracket")
	}
	lb := strings.LastIndexByte(tail, '[')
	if lb < 0 || (lb > 0 && tail[lb-1] != ' ') {
		return sl, kind, errors.New("no architecture bracket")
	}
	sl.newArch = tail[lb+1 : len(tail)-1]
	if !ValidArch(sl.newArch) {
		return sl, kind, fmt.Errorf("architecture %q fails the grammar", clip(sl.newArch))
	}
	return sl, kind, nil
}

// cutBracket reads a leading "[text]" and returns it with the rest.
func cutBracket(s string) (inner, rest string, ok bool) {
	if !strings.HasPrefix(s, "[") {
		return "", s, false
	}
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return "", s, false
	}
	return s[1:end], s[end+1:], true
}

// validTrailing accepts nothing, or groups of " [text]" where text holds no
// bracket and only printable ASCII (apt names the packages that a change drags
// along there, for example " [ms:amd64 on ms:i386] [ms:i386 ]"). Its content is
// never used.
func validTrailing(s string) bool {
	if len(s) > maxTrailBytes {
		return false
	}
	for s != "" {
		if !strings.HasPrefix(s, " [") {
			return false
		}
		end := -1
		for i := 2; i < len(s); i++ {
			c := s[i]
			if c == ']' {
				end = i
				break
			}
			if c == '[' || c < ' ' || c > '~' {
				return false
			}
		}
		if end < 0 {
			return false
		}
		s = s[end+1:]
	}
	return true
}

func clip(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

// currencyProof says whether an installed package that F does not change is at
// its newest version (ADD AD-013).
type currencyProof int

const (
	// proofUnknown means apt's text did not prove anything. It only ever refuses.
	proofUnknown currencyProof = iota
	// proofCurrent means nothing newer exists for the package.
	proofCurrent
	// proofKeptBack means apt kept the package back.
	proofKeptBack
)

// proof returns what the simulation says about an installed instance that it
// does not change. The text is used only to prove that a package is current or
// kept back, never that something is missing (ADD 12.4 rule 22): a host setting
// that removes it gives proofUnknown, and so does any contradiction (S8-02):
//
//   - no summary line, or another wording;
//   - a block of kept-back names together with "0 not upgraded";
//   - "not upgraded" numbers that differ from the names of the block, a name that
//     is repeated or fails the grammar, a block that comes twice;
//   - a name of the block that matches no installed instance, or two names that
//     match the same one.
func (p *simPlan) proof(st *dpkgState, name, arch string) currencyProof {
	if p == nil || p.summary == nil {
		return proofUnknown
	}
	if p.summary.NotUpgraded == 0 {
		if p.keptBack != nil {
			return proofUnknown
		}
		return proofCurrent
	}
	if p.keptBack == nil || !p.keptReadable || p.keptTokens != len(p.keptBack) || p.summary.NotUpgraded != len(p.keptBack) {
		return proofUnknown
	}
	inst := p.keptInstancesIn(st)
	if inst == nil {
		return proofUnknown
	}
	if inst[name+":"+arch] {
		return proofKeptBack
	}
	return proofCurrent
}

// keptInstancesIn resolves the names of the kept-back block against the installed
// state. It returns nil if one name matches no installed instance or if two names
// match the same one.
func (p *simPlan) keptInstancesIn(st *dpkgState) map[string]bool {
	if p.keptResolved && p.keptState == st {
		return p.keptInstances
	}
	p.keptResolved, p.keptState, p.keptInstances = true, st, nil
	out := make(map[string]bool, len(p.keptBack))
	for tok := range p.keptBack {
		inst, ok := st.ResolveToken(tok)
		if !ok {
			return nil
		}
		key := inst.Name + ":" + inst.Arch
		if out[key] {
			return nil
		}
		out[key] = true
	}
	p.keptInstances = out
	return out
}

// ChangeKind classifies a resolved plan line.
type ChangeKind int

const (
	// ChangeUpgrade is an installed package moving to a higher version.
	ChangeUpgrade ChangeKind = iota + 1
	// ChangeNew is a package that is not installed.
	ChangeNew
	// ChangeRemove is a removal.
	ChangeRemove
	// ChangeDowngrade is an installed package moving to a lower version.
	ChangeDowngrade
)

// PlanChange is a plan line resolved against the installed state.
type PlanChange struct {
	Kind  ChangeKind
	Token string
	Name  string
	// Arch is the architecture of the installed instance (an upgrade, a
	// downgrade) or of the new instance (a new package); a removal keeps the
	// token's architecture, which may be empty.
	Arch    string
	Old     string
	New     string
	NewArch string
}

// Resolve checks every line against the installed state: OLD must be the
// version dpkg reports for the instance the token names, a change of
// architecture is allowed only to or from "all" (T14), and a new package must
// not already be installed. Anything else is R16. A line that moves to an equal
// version is R16 as well.
func (p *simPlan) Resolve(state *dpkgState, cmp func(a, b string) int) ([]PlanChange, error) {
	out := make([]PlanChange, 0, len(p.lines))
	for _, l := range p.lines {
		if l.remove {
			out = append(out, PlanChange{Kind: ChangeRemove, Token: l.token, Name: l.name, Arch: l.tokenArch, Old: l.old})
			continue
		}
		inst, installed := state.ResolveToken(l.token)
		if l.old == "" {
			if installed {
				return nil, refuse(PlanRefusePlanUnverified, "plan installs %s as new, but it is installed", l.token)
			}
			arch := l.tokenArch
			if arch == "" {
				arch = l.newArch
			}
			out = append(out, PlanChange{Kind: ChangeNew, Token: l.token, Name: l.name, Arch: arch, New: l.new, NewArch: l.newArch})
			continue
		}
		if !installed {
			return nil, refuse(PlanRefusePlanUnverified, "plan upgrades %s, which is not installed", l.token)
		}
		if inst.Version != l.old {
			return nil, refuse(PlanRefusePlanUnverified, "plan says %s is at %s, dpkg says %s", l.token, l.old, inst.Version)
		}
		if l.newArch != inst.Arch && l.newArch != "all" && inst.Arch != "all" {
			return nil, refuse(PlanRefusePlanUnverified, "plan changes the architecture of %s from %s to %s", l.token, inst.Arch, l.newArch)
		}
		ch := PlanChange{Token: l.token, Name: l.name, Arch: inst.Arch, Old: l.old, New: l.new, NewArch: l.newArch}
		switch c := cmp(l.new, l.old); {
		case c > 0:
			ch.Kind = ChangeUpgrade
		case c < 0:
			ch.Kind = ChangeDowngrade
		default:
			return nil, refuse(PlanRefusePlanUnverified, "plan moves %s to the version it has", l.token)
		}
		out = append(out, ch)
	}
	return out, nil
}

// checkFullPlan refuses a full plan that removes or downgrades anything: Patch
// everything would then change nothing at this moment (R12).
func checkFullPlan(changes []PlanChange) error {
	var names []string
	for _, c := range changes {
		if c.Kind == ChangeRemove || c.Kind == ChangeDowngrade {
			names = append(names, c.Token)
		}
	}
	if len(names) > 0 {
		return refuseNames(PlanRefuseRemovalDowngrade, "the plan of Patch everything would remove or downgrade", names)
	}
	return nil
}

// tokensOf returns the tokens of changes, as apt printed them, in order.
func tokensOf(changes []PlanChange) []string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Token
	}
	return out
}

// planTarget is T: the upgrades of F that an action allows, and what was left out.
type planTarget struct {
	Changes []PlanChange
	LeftOut LeftOutSummary
}

// Tokens are the arguments of the install command, in plan order.
func (t *planTarget) Tokens() []string { return tokensOf(t.Changes) }

// Empty reports that nothing is to be installed.
func (t *planTarget) Empty() bool { return len(t.Changes) == 0 }

// Names are the distinct package names of T.
func (t *planTarget) Names() map[string]bool {
	out := map[string]bool{}
	for _, c := range t.Changes {
		out[c.Name] = true
	}
	return out
}

// targetInput is what the rules that build T read. Class is
// collectors.ClassifyPackage and Compare is collectors.CompareDebVersion; both
// are injected because maintenance must not import collectors.
type targetInput struct {
	State *dpkgState
	// Plan is F, Changes its resolved lines.
	Plan    *simPlan
	Changes []PlanChange
	Class   func(name string) string
	Compare func(a, b string) int
	// Limit is the most packages one run may install; 0 means MaxPlanTokens.
	Limit int
	// Pins answers the second question about a member that apt calls current: does
	// a pin hide a newer version? nil means "not known" (S8-03).
	Pins pinOracle
}

func (in targetInput) limit() int {
	if in.Limit <= 0 || in.Limit > MaxPlanTokens {
		return MaxPlanTokens
	}
	return in.Limit
}

func (in targetInput) familyInput(set *familySet, inT map[string]bool) familyEval {
	return familyEval{State: in.State, Plan: in.Plan, Changes: in.Changes, InT: inT, Class: in.Class, Set: set, Pins: in.Pins}
}

// precheck is what both target builders require on their own, so that a caller
// that skipped a step still cannot get a target out of a state that failed it
// (S8-01): the injected rules exist, no package is unfinished (R14), and F has no
// removal or downgrade (R12). A missing classifier or comparison is a refusal,
// not a crash.
func (in targetInput) precheck() error {
	if in.State == nil || in.Plan == nil || in.Class == nil || in.Compare == nil {
		return refuse(PlanRefusePlanUnverified, "the plan, the state or a rule for the target is missing")
	}
	if names := in.State.Unfinished(); len(names) > 0 {
		return refuseNames(PlanRefuseStateBroken, "packages are not fully installed", names)
	}
	return checkFullPlan(in.Changes)
}

// checkSelectionEarly makes the refusals that need nothing but the state query
// (AD-005): the grammar and the count of the names (R8), a name that is not
// installed (R9), a held or kernel/GPU package (R10) and a package of a kernel
// family (R17). The first kind that applies refuses, naming every name of that
// kind. It runs before the refresh and again under the locks.
func checkSelectionEarly(state *dpkgState, class func(string) string, names []string) error {
	if len(names) == 0 || len(names) > MaxSelectedNames {
		return refuse(PlanRefuseInvalidSelection, "a selection holds 1 to %d names", MaxSelectedNames)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if !ValidPackageName(n) || seen[n] {
			return refuse(PlanRefuseInvalidSelection, "a selected name is invalid or repeated")
		}
		seen[n] = true
	}
	var absent, heldOrClass, kernelFamily []string
	for _, n := range names {
		switch f, inFamily := FamilyOf(n, state.ProxmoxVE()); {
		case !state.Has(n):
			absent = append(absent, n)
		case state.Held(n) || class(n) != "":
			heldOrClass = append(heldOrClass, n)
		case inFamily && f.Kernel:
			kernelFamily = append(kernelFamily, n)
		}
	}
	switch {
	case len(absent) > 0:
		return &Refusal{Code: PlanRefuseNotUpgradable, Names: sortedUnique(absent), Detail: "not installed",
			Groups: []RefusalGroup{{GroupNotInstall, sortedUnique(absent)}}}
	case len(heldOrClass) > 0:
		return &Refusal{Code: PlanRefuseHeldOrKernelGPU, Names: sortedUnique(heldOrClass),
			Groups: []RefusalGroup{{GroupHeldClass, sortedUnique(heldOrClass)}}}
	case len(kernelFamily) > 0:
		return &Refusal{Code: PlanRefuseIncompleteFamily, Names: sortedUnique(kernelFamily), Detail: "only Patch everything upgrades these",
			Groups: []RefusalGroup{{GroupKernelFam, sortedUnique(kernelFamily)}}}
	}
	return nil
}

// selectedTarget builds T for Patch selected under the locks (AD-002, AD-013):
// every ticked name covers all its instances in F; a name that is no upgrade in F
// is R9; and a family of which a part is ticked must be complete, else R17.
func selectedTarget(in targetInput, names []string) (*planTarget, error) {
	if err := in.precheck(); err != nil {
		return nil, err
	}
	if err := checkSelectionEarly(in.State, in.Class, names); err != nil {
		return nil, err
	}
	ticked := map[string]bool{}
	for _, n := range names {
		ticked[n] = true
	}
	upgradable := map[string]bool{}
	inT := map[string]bool{}
	var t0 []PlanChange
	for _, c := range in.Changes {
		if c.Kind == ChangeUpgrade && ticked[c.Name] {
			upgradable[c.Name] = true
			inT[c.Name+":"+c.Arch] = true
			t0 = append(t0, c)
		}
	}
	var notUpgradable []string
	for _, n := range names {
		if !upgradable[n] {
			notUpgradable = append(notUpgradable, n)
		}
	}
	if len(notUpgradable) > 0 {
		return nil, &Refusal{Code: PlanRefuseNotUpgradable, Names: sortedUnique(notUpgradable), Detail: "not upgradable right now",
			Groups: []RefusalGroup{{GroupNotUpgrade, sortedUnique(notUpgradable)}}}
	}
	set := newFamilySet(in.State, in.Changes)
	families := map[string]Family{}
	for _, c := range t0 {
		if f, ok := set.Of(c.Name); ok {
			families[f.Key()] = f
		}
	}
	for _, key := range sortedKeys(families) {
		rep := evaluateFamily(in.familyInput(set, inT), families[key])
		if !rep.Complete() {
			var all []string
			for _, g := range rep.Groups() {
				all = append(all, g.Names...)
			}
			return nil, &Refusal{Code: PlanRefuseIncompleteFamily, Family: rep.Family.Label, Names: sortedUnique(all),
				Detail: "the family must be upgraded together", Groups: rep.Groups()}
		}
	}
	if len(t0) > in.limit() {
		return nil, refuse(PlanRefusePlanUnverified, "the selection needs %d packages, the limit is %d", len(t0), in.limit())
	}
	return &planTarget{Changes: t0}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// securityInput adds the security indexes to targetInput. Counted holds the
// offers of the indexes that count, Dropped those of the indexes that matched
// the archive but did not; Selection says which is which. Both must have been
// read to their end (S8-04).
type securityInput struct {
	targetInput
	Selection        indexSelection
	Counted, Dropped *indexOffers
}

// securityTarget builds T for Security only (AD-002, AD-003, AD-013): the
// upgrades of F that a counted index offers with exactly that name, version and
// architecture, minus held and kernel/GPU packages, minus every package of which
// F moves more instances than the list offers, minus every kernel family and every
// incomplete family, which are left out and named. A security update that Patch
// everything would not install is never in T, because F is the upper limit.
//
// The order matters (QA8-D2): kernel families are taken out first, and the set
// that the other families are measured against is built from what is left. A
// family is measured by instance, name and architecture (S8-10).
func securityTarget(in securityInput) (*planTarget, error) {
	if err := in.precheck(); err != nil {
		return nil, err
	}
	if in.Counted == nil || !in.Counted.complete() || (in.Dropped != nil && !in.Dropped.complete()) {
		return nil, r13("a package list was not read to its end")
	}
	why := map[string]LeftOut{}
	for _, p := range in.State.Installed() {
		switch {
		case p.Held:
			why[p.Name] = LeftOut{Name: p.Name, Reason: LeftOutHeld}
		case in.Class(p.Name) != "":
			why[p.Name] = LeftOut{Name: p.Name, Reason: LeftOutKernelGPU}
		}
	}
	moved := map[string]int{}
	for _, c := range in.Changes {
		if c.Kind == ChangeUpgrade || c.Kind == ChangeNew {
			moved[c.Name]++
		}
	}
	offered := map[string]int{}
	var cand []PlanChange
	for _, c := range in.Changes {
		if _, out := why[c.Name]; out || c.Kind != ChangeUpgrade || !in.Counted.Has(c.Name, c.NewArch, c.New) {
			continue
		}
		offered[c.Name]++
		cand = append(cand, c)
	}
	// apt moves all instances of a Multi-Arch package together (M6). If the list
	// offers only some of them, the proof would show the others as extras and end
	// the whole run, so the package is left out alone.
	for name, n := range offered {
		if n != moved[name] {
			why[name] = LeftOut{Name: name, Reason: LeftOutOther, Detail: "not every installed architecture of it is in the security list"}
		}
	}
	cand = withoutNames(cand, why)
	set := newFamilySet(in.State, in.Changes)
	// Kernel families first: they are never installed here.
	var rest []PlanChange
	for _, c := range cand {
		if f, ok := set.Of(c.Name); ok && f.Kernel {
			why[c.Name] = LeftOut{Name: c.Name, Reason: LeftOutFamily, Detail: f.Label + " packages are only upgraded by Patch everything"}
			continue
		}
		rest = append(rest, c)
	}
	inT := map[string]bool{}
	families := map[string]Family{}
	for _, c := range rest {
		inT[c.Name+":"+c.Arch] = true
		if f, ok := set.Of(c.Name); ok {
			families[f.Key()] = f
		}
	}
	blocked := map[string]string{}
	for _, key := range sortedKeys(families) {
		fam := families[key]
		if rep := evaluateFamily(in.familyInput(set, inT), fam); !rep.Complete() {
			blocked[key] = fam.Label + ": " + describeBlockers(rep)
		}
	}
	var chosen []PlanChange
	finalT := map[string]bool{}
	for _, c := range rest {
		if f, ok := set.Of(c.Name); ok {
			if detail, gone := blocked[f.Key()]; gone {
				why[c.Name] = LeftOut{Name: c.Name, Reason: LeftOutFamily, Detail: detail}
				continue
			}
		}
		chosen = append(chosen, c)
		finalT[c.Name+":"+c.Arch] = true
	}
	if len(chosen) > in.limit() {
		return nil, refuse(PlanRefusePlanUnverified, "Security only needs %d packages, the limit is %d", len(chosen), in.limit())
	}
	dropped := in.Dropped
	if dropped == nil {
		dropped = newIndexOffers()
	}
	left := computeLeftOut(in.State, in.Counted, dropped, len(in.Selection.Dropped) > 0, finalT, why, in.Compare)
	return &planTarget{Changes: chosen, LeftOut: left}, nil
}

func withoutNames(changes []PlanChange, drop map[string]LeftOut) []PlanChange {
	var out []PlanChange
	for _, c := range changes {
		if _, gone := drop[c.Name]; !gone {
			out = append(out, c)
		}
	}
	return out
}

// describeBlockers names what holds a family back, held members first.
func describeBlockers(rep familyReport) string {
	var parts []string
	for _, g := range rep.Groups() {
		switch g.Reason {
		case GroupHeld:
			parts = append(parts, strings.Join(g.Names, ", ")+" held")
		case GroupKeptBack:
			parts = append(parts, strings.Join(g.Names, ", ")+" kept back")
		case GroupPinned:
			parts = append(parts, strings.Join(g.Names, ", ")+" held back by a pin")
		case GroupUnproven:
			parts = append(parts, "could not check "+strings.Join(g.Names, ", "))
		case GroupMissing:
			parts = append(parts, strings.Join(g.Names, ", ")+" not installable by this action")
		}
	}
	return strings.Join(parts, "; ")
}

// compareProof compares the second simulation P with T (AD-002). P must equal T
// exactly in name, architecture, old and new version.
func compareProof(t *planTarget, p []PlanChange) error {
	var removals, extras, wrong []string
	want := map[string]PlanChange{}
	for _, c := range t.Changes {
		want[changeKey(c)] = c
	}
	got := map[string]PlanChange{}
	for _, c := range p {
		switch c.Kind {
		case ChangeRemove, ChangeDowngrade:
			removals = append(removals, c.Token)
			continue
		}
		k := changeKey(c)
		if _, dup := got[k]; dup {
			wrong = append(wrong, c.Token)
		}
		got[k] = c
		if _, ok := want[k]; !ok {
			extras = append(extras, c.Token)
		}
	}
	if len(removals) > 0 {
		return refuseNames(PlanRefuseRemovalDowngrade, "the chosen packages would remove or downgrade", removals)
	}
	if len(extras) > 0 {
		return refuseNames(PlanRefuseNeedsOthers, "the chosen packages also need", extras)
	}
	for k, w := range want {
		g, ok := got[k]
		if !ok || !sameChange(g, w) {
			wrong = append(wrong, w.Token)
		}
	}
	if len(wrong) > 0 {
		return refuseNames(PlanRefusePlanUnverified, "the proof differs from the target for", wrong)
	}
	return nil
}

// sameChange compares everything but the spelling of the token.
func sameChange(a, b PlanChange) bool {
	return a.Kind == b.Kind && a.Name == b.Name && a.Arch == b.Arch && a.Old == b.Old && a.New == b.New && a.NewArch == b.NewArch
}

// changeKey identifies an upgrade by its package and instance, and a new package
// by its token: P may print the same instance with another token spelling.
func changeKey(c PlanChange) string {
	if c.Kind == ChangeNew {
		return "new " + c.Name + ":" + c.Arch
	}
	return "up " + c.Name + ":" + c.Arch
}

// verifyInstalled compares the installed packages before and after the install
// for all packages. The difference must equal T exactly: every change of T made
// (an architecture change to or from "all" replaces the instance), no other
// package changed, no hold changed, and nothing is half installed. It returns
// the names that differ; an empty list is success.
func verifyInstalled(before, after *dpkgState, t *planTarget) []string {
	type slot struct {
		version string
		held    bool
	}
	expect := map[string]slot{}
	for _, p := range before.Installed() {
		expect[p.Name+":"+p.Arch] = slot{p.Version, p.Held}
	}
	var diff []string
	for _, c := range t.Changes {
		old, ok := expect[c.Name+":"+c.Arch]
		if !ok || old.version != c.Old {
			diff = append(diff, c.Token)
			continue
		}
		delete(expect, c.Name+":"+c.Arch)
		expect[c.Name+":"+c.NewArch] = slot{c.New, old.held}
	}
	seen := map[string]bool{}
	for _, p := range after.Installed() {
		k := p.Name + ":" + p.Arch
		seen[k] = true
		if e, ok := expect[k]; !ok || e.version != p.Version || e.held != p.Held {
			diff = append(diff, p.Name)
		}
	}
	for k := range expect {
		if !seen[k] {
			diff = append(diff, strings.SplitN(k, ":", 2)[0])
		}
	}
	diff = append(diff, after.Unfinished()...)
	return sortedUnique(diff)
}
