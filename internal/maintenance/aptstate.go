package maintenance

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Installed state, holds, automatic marks and the dpkg journal verdict
// (PATCH-DASH-001 AD-002, AD-004). Pure: the readers that fetch the text are in
// reader_linux.go and dpkgjournal_linux.go.

// Bounds of the state readers.
const (
	// MaxDpkgQueryBytes is the most output of the state query that is read.
	MaxDpkgQueryBytes = 4 << 20
	// MaxInstalledPackages is the most rows of the state query.
	MaxInstalledPackages = 100000
	// MaxExtendedStatesBytes is the most bytes of extended_states that are read.
	MaxExtendedStatesBytes = 16 << 20
	// MaxExtendedStatesEntries is the most stanzas of extended_states.
	MaxExtendedStatesEntries = 200000

	// DpkgQueryFormat is the one query format for installed packages. The wanted
	// state "hold" is the field that `apt-mark showhold` reads, so a foreign hold
	// counts like rIOt's own (M11).
	DpkgQueryFormat = "${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n"
)

// installedPackage is one installed instance of a package.
type installedPackage struct {
	Name, Arch, Version string
	// Held is true when dpkg's wanted state is "hold".
	Held bool
}

// dpkgState is the parsed output of the state query.
type dpkgState struct {
	native     string
	pkgs       []installedPackage
	index      map[string]int
	byName     map[string][]int
	unfinished []string
}

// parseNativeArch reads the output of `dpkg --print-architecture`.
func parseNativeArch(out PlanOutput) (string, error) {
	if !out.Succeeded() || len(out.Stdout) > 64 {
		return "", refuse(PlanRefusePlanUnverified, "the native architecture could not be read")
	}
	arch := strings.TrimSuffix(out.Stdout, "\n")
	if !ValidArch(arch) {
		return "", refuse(PlanRefusePlanUnverified, "the native architecture is not readable")
	}
	return arch, nil
}

// parseDpkgQuery parses the state query output. Every row that describes an
// installed or unfinished package must pass the grammars; one bad row refuses
// the whole read (no partial parse). Rows of packages that are not installed
// (status not-installed or config-files) cannot affect a run and are skipped.
func parseDpkgQuery(out PlanOutput, native string) (*dpkgState, error) {
	if !out.Succeeded() || out.StderrCut {
		return nil, refuse(PlanRefusePlanUnverified, "the installed packages could not be read")
	}
	if len(out.Stdout) > MaxDpkgQueryBytes {
		return nil, refuse(PlanRefusePlanUnverified, "the list of installed packages is too large")
	}
	if !ValidArch(native) {
		return nil, refuse(PlanRefusePlanUnverified, "the native architecture is not known")
	}
	s := &dpkgState{native: native, index: map[string]int{}, byName: map[string][]int{}}
	text := out.Stdout
	if text != "" && !strings.HasSuffix(text, "\n") {
		return nil, refuse(PlanRefusePlanUnverified, "the list of installed packages ends inside a row")
	}
	rows := 0
	for text != "" {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		rows++
		if rows > MaxInstalledPackages*2 {
			return nil, refuse(PlanRefusePlanUnverified, "the list of installed packages has too many rows")
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			return nil, refuse(PlanRefusePlanUnverified, "a row of the installed packages has %d fields, want 5", len(f))
		}
		name, arch, version, want, status := f[0], f[1], f[2], f[3], f[4]
		switch status {
		case "not-installed", "config-files":
			continue
		case "installed":
		default:
			if ValidPackageName(name) {
				s.unfinished = append(s.unfinished, name)
				continue
			}
			return nil, refuse(PlanRefusePlanUnverified, "a package row has an unreadable name")
		}
		if !ValidPackageName(name) || !ValidArch(arch) || !ValidPackageVersion(version) {
			return nil, refuse(PlanRefusePlanUnverified, "an installed package row fails the name, architecture or version grammar")
		}
		if want != "install" && want != "hold" {
			s.unfinished = append(s.unfinished, name)
			continue
		}
		key := name + ":" + arch
		if _, dup := s.index[key]; dup {
			return nil, refuse(PlanRefusePlanUnverified, "the package %s appears twice", key)
		}
		if len(s.pkgs) >= MaxInstalledPackages {
			return nil, refuse(PlanRefusePlanUnverified, "more than %d installed packages", MaxInstalledPackages)
		}
		s.index[key] = len(s.pkgs)
		s.byName[name] = append(s.byName[name], len(s.pkgs))
		s.pkgs = append(s.pkgs, installedPackage{Name: name, Arch: arch, Version: version, Held: want == "hold"})
	}
	sort.Strings(s.unfinished)
	return s, nil
}

// Native is the native architecture.
func (s *dpkgState) Native() string { return s.native }

// Installed lists the installed instances in the order dpkg printed them.
func (s *dpkgState) Installed() []installedPackage { return s.pkgs }

// Unfinished names the packages that are neither installed nor absent:
// half-installed, unpacked, half-configured, waiting for triggers, or wanted in
// a state other than install or hold.
func (s *dpkgState) Unfinished() []string { return s.unfinished }

// Lookup finds the installed instance with exactly this architecture.
func (s *dpkgState) Lookup(name, arch string) (installedPackage, bool) {
	i, ok := s.index[name+":"+arch]
	if !ok {
		return installedPackage{}, false
	}
	return s.pkgs[i], true
}

// ByName lists every installed instance of a name.
func (s *dpkgState) ByName(name string) []installedPackage {
	idx := s.byName[name]
	out := make([]installedPackage, len(idx))
	for i, j := range idx {
		out[i] = s.pkgs[j]
	}
	return out
}

// Has reports whether any instance of the name is installed.
func (s *dpkgState) Has(name string) bool { return len(s.byName[name]) > 0 }

// Held reports whether any installed instance of the name is held.
func (s *dpkgState) Held(name string) bool {
	for _, i := range s.byName[name] {
		if s.pkgs[i].Held {
			return true
		}
	}
	return false
}

// Version returns the version of the native or "all" instance of a name.
func (s *dpkgState) Version(name string) (string, bool) {
	p, ok := s.ResolveToken(name)
	return p.Version, ok
}

// ProxmoxVE reports a Proxmox VE host: pve-manager is installed.
func (s *dpkgState) ProxmoxVE() bool { return s.Has("pve-manager") }

// ResolveToken finds the instance a plan token means (ADD AD-002): a token
// without an architecture is the installed instance of the native architecture
// or of "all"; with one it is that instance. More than one candidate, or none,
// is not an instance.
func (s *dpkgState) ResolveToken(token string) (installedPackage, bool) {
	name, arch := SplitToken(token)
	if arch != "" || strings.Contains(token, ":") {
		return s.Lookup(name, arch)
	}
	nat, haveNat := s.Lookup(name, s.native)
	all, haveAll := s.Lookup(name, "all")
	switch {
	case haveNat && !haveAll:
		return nat, true
	case haveAll && !haveNat:
		return all, true
	}
	return installedPackage{}, false
}

// stateRefusal is the R14 verdict of the first two tests of "the state F starts
// from" (AD-002): no half-installed package and an empty `dpkg --audit`. The
// journal test is journalRefusal. A failed audit command is R14 too: the state
// could not be shown to be sound.
func stateRefusal(state *dpkgState, audit PlanOutput) *Refusal {
	// Unfinished packages are named first: that is the more useful answer, and
	// `dpkg --audit` lists the same packages in prose.
	if names := state.Unfinished(); len(names) > 0 {
		return refuseNames(PlanRefuseStateBroken, "packages are not fully installed", names)
	}
	if !audit.Succeeded() || audit.StderrCut || strings.TrimSpace(audit.Stdout) != "" {
		return refuse(PlanRefuseStateBroken, "dpkg --audit reports a problem or could not be read")
	}
	return nil
}

// journalRefusal is the third test (SEC-016): dpkg's journal must be readable
// and empty. Under Debug::NoLocking apt does not make this test itself, and
// `dpkg --audit` can be silent while the journal holds an unfinished run.
func journalRefusal(nonEmpty bool, readErr error) *Refusal {
	switch {
	case readErr != nil:
		return refuse(PlanRefuseStateBroken, "dpkg's journal could not be read: %v", readErr)
	case nonEmpty:
		return refuse(PlanRefuseStateBroken, "dpkg's journal is not empty: an earlier package run was interrupted")
	}
	return nil
}

// autoMarks are the automatic-installation marks of /var/lib/apt/extended_states.
// apt stores a package of architecture "all" under the native architecture, and
// keeps the entries of removed packages (M13), so a lookup always goes through an
// installed package.
type autoMarks struct {
	native string
	auto   map[string]bool
}

// parseExtendedStates parses the file. Every stanza needs Package,
// Architecture and Auto-Installed (0 or 1); other well-formed fields are
// ignored. A fault anywhere refuses the whole file. An empty file is valid.
func parseExtendedStates(data string, native string) (*autoMarks, error) {
	if len(data) > MaxExtendedStatesBytes {
		return nil, refuse(PlanRefusePlanUnverified, "extended_states is larger than %d bytes", MaxExtendedStatesBytes)
	}
	m := &autoMarks{native: native, auto: map[string]bool{}}
	var name, arch, flag string
	have := false
	entries := 0
	flush := func() error {
		if !have {
			return nil
		}
		have = false
		if name == "" || arch == "" || (flag != "0" && flag != "1") {
			return errors.New("an entry lacks Package, Architecture or Auto-Installed")
		}
		if !ValidPackageName(name) || !ValidArch(arch) {
			return errors.New("an entry fails the name or architecture grammar")
		}
		key := name + ":" + arch
		if _, dup := m.auto[key]; dup {
			return fmt.Errorf("the entry %s appears twice", key)
		}
		entries++
		if entries > MaxExtendedStatesEntries {
			return errors.New("too many entries")
		}
		m.auto[key] = flag == "1"
		name, arch, flag = "", "", ""
		return nil
	}
	for text := data; text != ""; {
		line, rest, _ := strings.Cut(text, "\n")
		text = rest
		if line == "" {
			if err := flush(); err != nil {
				return nil, refuse(PlanRefusePlanUnverified, "extended_states: %v", err)
			}
			continue
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, refuse(PlanRefusePlanUnverified, "extended_states has an unreadable line")
		}
		have = true
		switch key {
		case "Package":
			if name != "" {
				return nil, refuse(PlanRefusePlanUnverified, "extended_states repeats Package in one entry")
			}
			name = value
		case "Architecture":
			if arch != "" {
				return nil, refuse(PlanRefusePlanUnverified, "extended_states repeats Architecture in one entry")
			}
			arch = value
		case "Auto-Installed":
			if flag != "" {
				return nil, refuse(PlanRefusePlanUnverified, "extended_states repeats Auto-Installed in one entry")
			}
			flag = value
		}
	}
	if err := flush(); err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "extended_states: %v", err)
	}
	return m, nil
}

func (m *autoMarks) key(name, arch string) string {
	if arch == "all" {
		arch = m.native
	}
	return name + ":" + arch
}

// IsAuto reports whether the installed instance is marked as automatically
// installed. A package without an entry is manual.
func (m *autoMarks) IsAuto(name, arch string) bool { return m.auto[m.key(name, arch)] }

// marksToRestore lists the tokens of T that were automatic before the install
// and are manual now (X6): `install` marks a named package as manual. Only T's
// own packages are looked at; the list is in plan order.
func marksToRestore(before, after *autoMarks, t *planTarget) []string {
	var out []string
	for _, c := range t.Changes {
		if before.IsAuto(c.Name, c.Arch) && !after.IsAuto(c.Name, c.NewArch) {
			out = append(out, c.Token)
		}
	}
	return out
}

// markDifferences names the installed packages whose automatic mark differs
// between the two files. After the marks were put back it must be empty.
func markDifferences(before, after *autoMarks, installed []installedPackage) []string {
	var out []string
	for _, p := range installed {
		if before.IsAuto(p.Name, p.Arch) != after.IsAuto(p.Name, p.Arch) {
			out = append(out, p.Name)
		}
	}
	return sortedUnique(out)
}
