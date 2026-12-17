package maintenance

import (
	"strings"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). Second batch, written after the
// mutation checks showed which behaviour no test pinned. Synthetic data.

// The argument lists of every command that the other tests leave to the real
// apt fixtures. They are written out here from ADD AD-004, not computed from the
// code, so a dropped or renamed option fails on any platform.
// Covers AC-060
func TestPlanArgv_PD_AC060_QA_EveryListIsPinnedLiterally(t *testing.T) {
	hard := []string{"-o", "Debug::NoLocking=true", "-o", "APT::Get::Fix-Broken=false", "-o", "APT::Get::allow-downgrades=false",
		"-o", "APT::Get::allow-remove-essential=false", "-o", "APT::Get::allow-change-held-packages=false",
		"-o", "APT::Get::AllowUnauthenticated=false", "-o", "APT::Get::AutomaticRemove=false"}
	named := append([]string{"--only-upgrade", "--no-install-recommends", "-o", "APT::Cmd::Pattern-Only=true", "-o", "Acquire::Retries=0",
		"-o", "Dpkg::Options::=--force-confold", "-o", "Dpkg::Options::=--force-confdef", "-o", "APT::Get::Assume-Yes=false", "-o", "APT::Get::Force-Yes=false"}, hard...)
	cat := func(parts ...[]string) []string {
		var out []string
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	toks := []string{"foo", "bar:i386"}
	tail := []string{"install", "--", "foo", "bar:i386"}
	mk := func(c planCommand, err error) planCommand {
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	cases := []struct {
		name string
		got  planCommand
		path string
		args []string
	}{
		{"refresh", StrictRefreshCommand(), "/usr/bin/apt-get", []string{"-o", "Acquire::Retries=0", "-o", "APT::Update::Error-Mode=any", "update"}},
		{"full plan", fullPlanCommand(), "/usr/bin/apt-get", cat([]string{"-s"}, hard, []string{"dist-upgrade"})},
		{"index targets", indexTargetsCommand(), "/usr/bin/apt-get", []string{"-o", "Debug::NoLocking=true", "indextargets", "Created-By: Packages"}},
		{"cat file", mk(catFileCommand("/var/lib/apt/lists/a_Packages")), "/usr/lib/apt/apt-helper", []string{"cat-file", "/var/lib/apt/lists/a_Packages"}},
		{"proof", mk(proofCommand(toks)), "/usr/bin/apt-get", cat([]string{"-s"}, named, tail)},
		{"download", mk(downloadCommand(toks)), "/usr/bin/apt-get", cat([]string{"--download-only", "--trivial-only", "--no-remove"}, named, tail)},
		{"install", mk(installCommand(toks)), "/usr/bin/apt-get", cat([]string{"--trivial-only", "--no-remove", "-o", "Dpkg::Use-Pty=0"}, named, tail)},
		{"check", checkCommand(), "/usr/bin/apt-get", []string{"-o", "Debug::NoLocking=true", "-o", "APT::Get::Fix-Broken=false", "check"}},
		{"mark auto", mk(markAutoCommand(toks)), "/usr/bin/apt-mark", []string{"-o", "Debug::NoLocking=true", "auto", "--", "foo", "bar:i386"}},
		{"state query", stateQueryCommand(), "/usr/bin/dpkg-query", []string{"-W", "-f=${Package}\t${Architecture}\t${Version}\t${db:Status-Want}\t${db:Status-Status}\n"}},
		{"audit", auditCommand(), "/usr/bin/dpkg", []string{"--audit"}},
		{"native architecture", nativeArchCommand(), "/usr/bin/dpkg", []string{"--print-architecture"}},
	}
	for _, c := range cases {
		if c.got.Path != c.path || strings.Join(c.got.Args, "\x00") != strings.Join(c.args, "\x00") {
			t.Errorf("[AC-060] %s: %s %q, want %s %q", c.name, c.got.Path, c.got.Args, c.path, c.args)
		}
		if !planCommandAllowed(planArgv{Tokens: toks, Confirmed: true, Installed: true, MarkTokens: toks, ListFiles: []string{"/var/lib/apt/lists/a_Packages"}}, c.got.Path, c.got.Args) {
			t.Errorf("[AC-060] %s is not allowed by its own plan", c.name)
		}
	}
	if planGraceQuick != 10e9 || planGraceInstall != 90e9 {
		t.Errorf("[AC-060] kill graces %v and %v, want 10 s and 90 s (ADD AD-004)", planGraceQuick, planGraceInstall)
	}
}

// Covers AC-063, AC-075
func TestFamilies_PD_AC075_QA_KernelPackageAndZFSTools(t *testing.T) {
	build := func(held bool) (*dpkgState, *simPlan, []PlanChange) {
		kernel := qaRow("linux-image-6.1-amd64", "amd64", "1", "install")
		if held {
			kernel = qaRow("linux-image-6.1-amd64", "amd64", "1", "hold")
		}
		state := qaState(t, kernel, qaRow("zfsutils-linux", "amd64", "1", "install"))
		f := qaInst("zfsutils-linux", "1", "2", "amd64") + qaConf("zfsutils-linux", "2", "amd64")
		sum := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
		if !held {
			f += qaInst("linux-image-6.1-amd64", "1", "2", "amd64") + qaConf("linux-image-6.1-amd64", "2", "amd64")
			sum = "2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
		}
		plan, changes := qaPlan(t, state, f+sum)
		return state, plan, changes
	}
	// A kernel package that F changes keeps the ZFS tools back (the module may sit in it).
	state, plan, changes := build(false)
	_, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"zfsutils-linux"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if len(r.Groups) == 0 || r.Groups[0].Reason != GroupMissing || !hasString(r.Groups[0].Names, "linux-image-6.1-amd64") {
		t.Errorf("[AC-063] groups %+v, want missing with the kernel package", r.Groups)
	}
	// A held kernel does the same, and is named first.
	state, plan, changes = build(true)
	_, err = selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"zfsutils-linux"})
	r = wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if len(r.Groups) == 0 || r.Groups[0].Reason != GroupHeld || !hasString(r.Groups[0].Names, "linux-image-6.1-amd64") {
		t.Errorf("[AC-075] groups %+v, want held with the kernel package", r.Groups)
	}
}

// A stanza with a key that names no distribution keyring does not prove the host.
// Covers AC-033
func TestKeyRule_PD_AC033_QA_ForeignKeyDoesNotProveTheHost(t *testing.T) {
	sys := osRelease{ID: "debian", Codename: "bookworm"}
	mk := func(file string, signed string, has bool) indexTarget {
		return indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security", CreatedBy: "Packages",
			Filename: "/var/lib/apt/lists/" + file, SignedBy: signed, HasSignedBy: has}
	}
	sel, err := selectSecurityIndexes(sys, []indexTarget{mk("a_Packages", "/tmp/other.gpg", true), mk("b_Packages", "", false)})
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Dropped) != 1 || sel.Dropped[0].Filename != "/var/lib/apt/lists/a_Packages" || len(sel.Counted) != 1 || !sel.CountedWithoutKey {
		t.Errorf("[AC-033] counted %+v dropped %+v: want the unsigned one counted (no stanza is proven) and the foreign one dropped", sel.Counted, sel.Dropped)
	}
	if _, err = selectSecurityIndexes(sys, []indexTarget{mk("../x", "", false)}); err == nil {
		t.Errorf("[AC-033] a file outside the lists directory was accepted")
	}
}

// The default read limit of a list is 256 MiB and not a byte more.
// Covers AC-033
func TestIndexReader_PD_AC033_QA_DefaultLimitIs256MiB(t *testing.T) {
	block := []byte("X: " + strings.Repeat("v", 1<<20-4) + "\n")
	r := newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	for i := 0; i < MaxIndexBytes>>20; i++ {
		if _, err := r.Write(block); err != nil {
			t.Fatalf("[AC-033] block %d of the limit: %v", i, err)
		}
	}
	if _, err := r.Write([]byte("\n")); err == nil {
		t.Errorf("[AC-033] the byte after 256 MiB was accepted")
	}
}

// Covers AC-050
func TestState_PD_AC050_QA_ByteAndRowLimitsOfTheStateQuery(t *testing.T) {
	row := "x\tamd64\t1\tinstall\tnot-installed\n"
	if len(row) != 32 || MaxDpkgQueryBytes%32 != 0 {
		t.Fatalf("test row is %d bytes", len(row))
	}
	n := MaxDpkgQueryBytes / 32
	if _, err := parseDpkgQuery(PlanOutput{Stdout: strings.Repeat(row, n)}, qaNative); err != nil {
		t.Errorf("[AC-050] a state query of exactly %d bytes: %v", MaxDpkgQueryBytes, err)
	}
	_, err := parseDpkgQuery(PlanOutput{Stdout: strings.Repeat(row, n+1)}, qaNative)
	wantRefusal(t, err, PlanRefusePlanUnverified)
	short := "\t\t\t\tnot-installed\n"
	if _, err = parseDpkgQuery(PlanOutput{Stdout: strings.Repeat(short, MaxInstalledPackages*2)}, qaNative); err != nil {
		t.Errorf("[AC-050] %d rows of removed packages: %v", MaxInstalledPackages*2, err)
	}
	_, err = parseDpkgQuery(PlanOutput{Stdout: strings.Repeat(short, MaxInstalledPackages*2+1)}, qaNative)
	wantRefusal(t, err, PlanRefusePlanUnverified)
}

// Covers C22, AC-050
func TestExtendedStates_PD_C22_QA_ALineInsideAStanzaThatIsNoFieldRefuses(t *testing.T) {
	if _, err := parseExtendedStates("Package: a1\nArchitecture: amd64\nAuto-Installed: 1\nthis is not a field\n\n", qaNative); err == nil {
		t.Errorf("[C22] a line without a field name inside a stanza was accepted")
	}
	if _, err := parseExtendedStates("Package: a1\nArchitecture: amd64\nAuto-Installed: 1\nBad Key: x\n\n", qaNative); err == nil {
		t.Errorf("[C22] a key with a space inside a stanza was accepted")
	}
}

// Covers AC-050
func TestSimulation_PD_AC050_QA_BracketInsideATrailingGroupRefuses(t *testing.T) {
	for _, tail := range []string{" [a[b]", " [a] [b[c]", " [a]x", " [a] ", " []x", " [unterminated"} {
		_, err := parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])" + tail + "\n"})
		wantRefusal(t, err, PlanRefusePlanUnverified)
	}
	for _, tail := range []string{"", " [a]", " [a b] [c:amd64 ]", " [ms:amd64 on ms:i386] [ms:i386 ]"} {
		if _, err := parseProofPlan(PlanOutput{Stdout: "Inst foo [1.0] (2.0 Debian:stable [amd64])" + tail + "\n"}); err != nil {
			t.Errorf("[AC-050] trailing %q refused: %v", tail, err)
		}
	}
}
