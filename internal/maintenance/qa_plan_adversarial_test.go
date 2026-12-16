package maintenance

import (
	"os"
	"strings"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). Adversarial probes of the plan
// library: apt output that is odd in ways the recordings are not, forged archive
// data, families with awkward members, and places where missing information must
// be read as a refusal. Every text below is synthetic.

const qaNative = "amd64"

func qaRow(name, arch, version, want string) string {
	return name + "\t" + arch + "\t" + version + "\t" + want + "\tinstalled\n"
}

func qaState(t *testing.T, rows ...string) *dpkgState {
	t.Helper()
	return stateFrom(t, qaNative, strings.Join(rows, ""))
}

// qaPlan parses and resolves an F text against a state.
func qaPlan(t *testing.T, state *dpkgState, text string) (*simPlan, []PlanChange) {
	t.Helper()
	plan, err := parseFullPlan(PlanOutput{Stdout: text})
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, text)
	}
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatalf("resolve: %v\n%s", err, text)
	}
	return plan, changes
}

func qaInst(name, old, new, arch string) string {
	return "Inst " + name + " [" + old + "] (" + new + " Debian:stable [" + arch + "])\n"
}

func qaConf(name, new, arch string) string {
	return "Conf " + name + " (" + new + " Debian:stable [" + arch + "])\n"
}

const qaSummaryNone = "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"

// Covers AC-050
func TestSimulation_PD_AC050_QA_CRLFEndingsRefuse(t *testing.T) {
	for name, text := range map[string]string{
		"inst":   "Inst foo [1.0] (2.0 Debian:stable [amd64])\r\nConf foo (2.0 Debian:stable [amd64])\r\n",
		"remove": "Remv bar [1.0]\r\nInst foo [1.0] (2.0 Debian:stable [amd64])\nConf foo (2.0 Debian:stable [amd64])\n",
		"nul":    "Remv bar [1.0]\x00\nInst foo [1.0] (2.0 Debian:stable [amd64])\nConf foo (2.0 Debian:stable [amd64])\n",
	} {
		_, err := parseProofPlan(PlanOutput{Stdout: text})
		if RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[AC-050] %s: a line ending in CR or holding NUL gave %v, want %s", name, err, PlanRefusePlanUnverified)
		}
	}
}

// Known defect QA8-D1 (low, hardening): a plan line that is not at the start of a
// line is ignored without a word. A removal behind a carriage return (a progress
// text that apt overwrote) is therefore not seen, and P would equal T although the
// install removes a package. Real apt prints each Remv on a line of its own, so
// this needs output that apt does not produce; the parser should still refuse any
// stdout that holds a control character other than a line feed. The test is
// skipped unless RIOT_QA_KNOWN_DEFECTS=1 so that it shows the defect on demand.
// Covers AC-050, AC-047
func TestSimulation_PD_AC050_QA_KnownDefectCarriageReturnHidesARemoval(t *testing.T) {
	if os.Getenv("RIOT_QA_KNOWN_DEFECTS") != "1" {
		t.Skip("known defect QA8-D1; set RIOT_QA_KNOWN_DEFECTS=1 to show it")
	}
	text := "Reading package lists... Done\rRemv bar [1.0]\n" + qaInst("foo", "1.0", "2.0", "amd64") + qaConf("foo", "2.0", "amd64")
	plan, err := parseProofPlan(PlanOutput{Stdout: text})
	if err != nil {
		return
	}
	for _, l := range plan.lines {
		if l.remove && l.token == "bar" {
			return
		}
	}
	t.Errorf("[AC-050] a removal behind a carriage return was dropped without a refusal")
}

// A package that is both installed and removed in one plan must never reach
// an install: every route ends in R12.
// Covers AC-047
func TestSimulation_PD_AC047_QA_InstalledAndRemovedPackageIsR12(t *testing.T) {
	state := qaState(t, qaRow("foo", "amd64", "1.0", "install"))
	text := qaInst("foo", "1.0", "2.0", "amd64") + "Remv foo [1.0]\n" + qaConf("foo", "2.0", "amd64") + qaSummaryNone
	plan, changes := qaPlan(t, state, text)
	wantRefusal(t, checkFullPlan(changes), PlanRefuseRemovalDowngrade)

	target, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"foo"})
	if err != nil {
		t.Fatalf("[AC-047] T for foo: %v", err)
	}
	proof, err := parseProofPlan(PlanOutput{Stdout: text})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := proof.Resolve(state, testCompare)
	if err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, compareProof(target, pc), PlanRefuseRemovalDowngrade)
}

// Covers AC-047, AC-050
func TestResolve_PD_AC047_QA_VersionOrderWithEpochsTildesAndPlus(t *testing.T) {
	cases := []struct {
		old, new string
		want     ChangeKind
	}{
		{"2.0-1", "1:1.0-1", ChangeUpgrade},
		{"1:1.0-1", "2.0-1", ChangeDowngrade},
		{"1.0-1", "1.0~rc1-1", ChangeDowngrade},
		{"1.0~rc1-1", "1.0-1", ChangeUpgrade},
		{"1.0-1", "1.0-1+b1", ChangeUpgrade},
		{"1.0-1+b1", "1.0-1", ChangeDowngrade},
		{"1.0-1", "1.0-1~bpo12+1", ChangeDowngrade},
		{"1.0-1+deb12u2", "1.0-1+deb12u10", ChangeUpgrade},
		{"1.0-1+deb12u10", "1.0-1+deb12u9", ChangeDowngrade},
	}
	for _, tc := range cases {
		state := qaState(t, qaRow("foo", "amd64", tc.old, "install"))
		plan, err := parseFullPlan(PlanOutput{Stdout: qaInst("foo", tc.old, tc.new, "amd64") + qaConf("foo", tc.new, "amd64")})
		if err != nil {
			t.Fatalf("[AC-047] %s -> %s: %v", tc.old, tc.new, err)
		}
		changes, err := plan.Resolve(state, testCompare)
		if err != nil || len(changes) != 1 || changes[0].Kind != tc.want {
			t.Errorf("[AC-047] %s -> %s: got %+v, %v, want kind %d", tc.old, tc.new, changes, err, tc.want)
		}
	}
}

// A downgrade is never a selectable upgrade.
// Covers AC-044, AC-047
func TestSelection_PD_AC044_QA_DowngradeNameIsNotUpgradable(t *testing.T) {
	state := qaState(t, qaRow("foo", "amd64", "2.0", "install"))
	plan, changes := qaPlan(t, state, qaInst("foo", "2.0", "1.0", "amd64")+qaConf("foo", "1.0", "amd64")+qaSummaryNone)
	_, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"foo"})
	wantRefusal(t, err, PlanRefuseNotUpgradable)
	wantRefusal(t, checkFullPlan(changes), PlanRefuseRemovalDowngrade)
}

// A summary in another language, or two summaries, proves nothing about the
// members that apt leaves alone; a family with such a member is not complete.
// Covers AC-075
func TestSimulation_PD_AC075_QA_TranslatedOrRepeatedSummaryProvesNothing(t *testing.T) {
	german := "0 aktualisiert, 0 neu installiert, 0 zu entfernen und 0 nicht aktualisiert.\n"
	twice := qaSummaryNone + qaSummaryNone
	cut := "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded"
	for name, tail := range map[string]string{"german": german, "twice": twice, "no full stop": cut + "\n", "none": ""} {
		state := qaState(t,
			qaRow("zfsutils-linux", "amd64", "2.1.0", "install"),
			qaRow("libzfs4linux", "amd64", "2.1.0", "install"))
		plan, changes := qaPlan(t, state, qaInst("zfsutils-linux", "2.1.0", "2.1.1", "amd64")+qaConf("zfsutils-linux", "2.1.1", "amd64")+tail)
		if got := plan.Proof("libzfs4linux", "amd64", qaNative); got != proofUnknown {
			t.Errorf("[AC-075] %s: proof = %v, want proofUnknown", name, got)
		}
		_, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"zfsutils-linux"})
		r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
		if len(r.Groups) == 0 || r.Groups[0].Reason != GroupUnproven || !hasString(r.Groups[0].Names, "libzfs4linux") {
			t.Errorf("[AC-075] %s: groups %+v, want not_provable with libzfs4linux", name, r.Groups)
		}
	}
}

// The same family is complete when apt's text does prove the other member
// current, so the refusals above come from the missing proof and nothing else.
// Covers AC-075
func TestSimulation_PD_AC075_QA_ProvenCurrentMemberLetsTheFamilyMove(t *testing.T) {
	state := qaState(t,
		qaRow("zfsutils-linux", "amd64", "2.1.0", "install"),
		qaRow("libzfs4linux", "amd64", "2.1.0", "install"))
	plan, changes := qaPlan(t, state, qaInst("zfsutils-linux", "2.1.0", "2.1.1", "amd64")+qaConf("zfsutils-linux", "2.1.1", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	target, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"zfsutils-linux"})
	if err != nil || len(target.Changes) != 1 {
		t.Fatalf("[AC-075] %v %+v", err, target)
	}
}

// Kept-back members of another architecture are named with their architecture in
// apt's block; the instance that is kept back must block the family.
// Covers AC-063, AC-075
func TestFamilies_PD_AC075_QA_KeptBackForeignInstanceBlocksTheFamily(t *testing.T) {
	state := qaState(t,
		qaRow("systemd", "amd64", "250", "install"),
		qaRow("libsystemd0", "amd64", "250", "install"),
		qaRow("libsystemd0", "i386", "250", "install"))
	text := qaInst("systemd", "250", "251", "amd64") + qaConf("systemd", "251", "amd64") +
		qaInst("libsystemd0", "250", "251", "amd64") + qaConf("libsystemd0", "251", "amd64") +
		"The following packages have been kept back:\n  libsystemd0:i386\n" +
		"2 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n"
	plan, changes := qaPlan(t, state, text)
	_, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"systemd", "libsystemd0"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if len(r.Groups) == 0 || r.Groups[0].Reason != GroupKeptBack || !hasString(r.Groups[0].Names, "libsystemd0") {
		t.Errorf("[AC-075] groups %+v, want kept_back with libsystemd0", r.Groups)
	}
}

// A kept-back block that does not add up to apt's own count proves nothing.
// Covers AC-075
func TestSimulation_PD_AC075_QA_KeptBackBlockMustAddUpToTheCount(t *testing.T) {
	for name, text := range map[string]string{
		"count larger than the list": "The following packages have been kept back:\n  a-pkg\n0 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n",
		"list larger than the count": "The following packages have been kept back:\n  a-pkg b-pkg\n0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n",
		"count with no list":         "0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n",
		"list with a zero count":     "The following packages have been kept back:\n  a-pkg\n0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n",
		"two blocks":                 "The following packages have been kept back:\n  a-pkg\nThe following packages have been kept back:\n  b-pkg\n0 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n",
		"bad token in the list":      "The following packages have been kept back:\n  A_pkg\n0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n",
	} {
		plan, err := parseFullPlan(PlanOutput{Stdout: text})
		if err != nil {
			t.Fatalf("[AC-075] %s: %v", name, err)
		}
		if got := plan.Proof("c-pkg", "amd64", qaNative); got != proofUnknown {
			t.Errorf("[AC-075] %s: proof of an unlisted package = %v, want proofUnknown", name, got)
		}
	}
}

// A held member of the family on another architecture blocks it, and is named.
// Covers AC-063, AC-075
func TestFamilies_PD_AC075_QA_HeldForeignInstanceBlocksTheFamily(t *testing.T) {
	state := qaState(t,
		qaRow("systemd", "amd64", "250", "install"),
		qaRow("libsystemd0", "amd64", "250", "install"),
		qaRow("libsystemd0", "i386", "250", "hold"))
	text := qaInst("systemd", "250", "251", "amd64") + qaConf("systemd", "251", "amd64") +
		qaInst("libsystemd0", "250", "251", "amd64") + qaConf("libsystemd0", "251", "amd64") +
		"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	plan, changes := qaPlan(t, state, text)
	in := targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}
	// The name is held on one instance: the early rules already treat it as held.
	_, err := selectedTarget(in, []string{"systemd", "libsystemd0"})
	if code := RefusalCode(err); code != PlanRefuseHeldOrKernelGPU && code != PlanRefuseIncompleteFamily {
		t.Errorf("[AC-063] got %v, want R10 or R17", err)
	}
	// Selecting only systemd leaves the held libsystemd0 out: that is R17 naming it.
	_, err = selectedTarget(in, []string{"systemd"})
	r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
	if !hasString(r.Names, "libsystemd0") {
		t.Errorf("[AC-063] refusal names %v, want libsystemd0 among them", r.Names)
	}
}

// A member of the family that F removes does not make the family complete; the
// removal reaches P and ends in R12.
// Covers AC-047, AC-063
func TestFamilies_PD_AC047_QA_RemovedMemberEndsInR12AtTheProof(t *testing.T) {
	state := qaState(t,
		qaRow("systemd", "amd64", "250", "install"),
		qaRow("libsystemd0", "amd64", "250", "install"))
	text := qaInst("systemd", "250", "251", "amd64") + "Remv libsystemd0 [250]\n" + qaConf("systemd", "251", "amd64") +
		"1 upgraded, 0 newly installed, 1 to remove and 0 not upgraded.\n"
	plan, changes := qaPlan(t, state, text)
	target, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"systemd"})
	if err != nil {
		t.Logf("[AC-047] T refused early: %v", err)
		return
	}
	proof, perr := parseProofPlan(PlanOutput{Stdout: text})
	if perr != nil {
		t.Fatal(perr)
	}
	pc, rerr := proof.Resolve(state, testCompare)
	if rerr != nil {
		t.Fatal(rerr)
	}
	wantRefusal(t, compareProof(target, pc), PlanRefuseRemovalDowngrade)
}

// A half-installed member is not in the installed list, so the family rules
// cannot see it; only the state test sees it. The two together must refuse.
// Covers AC-076
func TestState_PD_AC076_QA_HalfInstalledFamilyMemberIsCaughtByTheStateTest(t *testing.T) {
	rows := qaRow("systemd", "amd64", "250", "install") + "libsystemd0\tamd64\t250\tinstall\thalf-configured\n"
	state := stateFrom(t, qaNative, rows)
	if state.Has("libsystemd0") {
		t.Fatalf("[AC-076] a half-configured package counted as installed")
	}
	r := stateRefusal(state, PlanOutput{})
	if r == nil || r.Code != PlanRefuseStateBroken || !hasString(r.Names, "libsystemd0") {
		t.Errorf("[AC-076] stateRefusal = %v, want R14 naming libsystemd0", r)
	}
}

// A removed member (configuration files only) is not a member at all.
// Covers AC-063
func TestFamilies_PD_AC063_QA_RemovedMemberIsNotRequired(t *testing.T) {
	state := qaState(t,
		qaRow("zfsutils-linux", "amd64", "2.1.0", "install"),
		"libzfs4linux\tamd64\t2.1.0\tdeinstall\tconfig-files\n")
	plan, changes := qaPlan(t, state, qaInst("zfsutils-linux", "2.1.0", "2.1.1", "amd64")+qaConf("zfsutils-linux", "2.1.1", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	if _, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"zfsutils-linux"}); err != nil {
		t.Errorf("[AC-063] a package that is only removed with its configuration blocked the family: %v", err)
	}
}

// A package name that looks like a plan keyword, a summary or a kept-back line
// is just a name.
// Covers AC-050, AC-042
func TestSimulation_PD_AC050_QA_NamesThatLookLikeOtherLines(t *testing.T) {
	state := qaState(t,
		qaRow("remv-tools", "amd64", "1.0", "install"),
		qaRow("inst", "amd64", "1.0", "install"),
		qaRow("conf", "amd64", "1.0", "install"),
		qaRow("purg", "amd64", "1.0", "install"))
	text := qaInst("remv-tools", "1.0", "2.0", "amd64") + qaInst("inst", "1.0", "2.0", "amd64") +
		qaInst("conf", "1.0", "2.0", "amd64") + qaInst("purg", "1.0", "2.0", "amd64") +
		qaConf("remv-tools", "2.0", "amd64") + qaConf("inst", "2.0", "amd64") + qaConf("conf", "2.0", "amd64") + qaConf("purg", "2.0", "amd64") +
		"4 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	_, changes := qaPlan(t, state, text)
	if len(changes) != 4 {
		t.Fatalf("[AC-050] %d changes, want 4: %+v", len(changes), changes)
	}
	for _, c := range changes {
		if c.Kind != ChangeUpgrade {
			t.Errorf("[AC-050] %s resolved as kind %d, want an upgrade", c.Token, c.Kind)
		}
	}
	// A kept-back line of a package called like a plan keyword is still a name.
	plan, err := parseFullPlan(PlanOutput{Stdout: "The following packages have been kept back:\n  inst remv-tools\n0 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n"})
	if err != nil {
		t.Fatal(err)
	}
	if got := plan.Proof("inst", "amd64", qaNative); got != proofKeptBack {
		t.Errorf("[AC-050] proof of inst = %v, want proofKeptBack", got)
	}
}

// A package listed twice under two spellings of one instance must not be read as
// two changes.
// Covers AC-050
func TestTarget_PD_AC050_QA_TwoSpellingsOfOneInstanceInTheProofRefuse(t *testing.T) {
	state := qaState(t, qaRow("foo", "amd64", "1.0", "install"))
	plan, changes := qaPlan(t, state, qaInst("foo", "1.0", "2.0", "amd64")+qaConf("foo", "2.0", "amd64")+"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	target, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"foo"})
	if err != nil {
		t.Fatal(err)
	}
	proofText := qaInst("foo", "1.0", "2.0", "amd64") + "Inst foo:amd64 [1.0] (2.0 Debian:stable [amd64])\n" + qaConf("foo", "2.0", "amd64")
	proof, err := parseProofPlan(PlanOutput{Stdout: proofText})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := proof.Resolve(state, testCompare)
	if err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, compareProof(target, pc), PlanRefusePlanUnverified)
}

// Covers AC-049
func TestVerify_PD_AC049_QA_AnyOtherChangeIsNamed(t *testing.T) {
	before := qaState(t,
		qaRow("foo", "amd64", "1.0", "install"),
		qaRow("bar", "amd64", "1.0", "install"),
		qaRow("baz", "amd64", "1.0", "hold"))
	plan, changes := qaPlan(t, before, qaInst("foo", "1.0", "2.0", "amd64")+qaConf("foo", "2.0", "amd64")+"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	target, err := selectedTarget(targetInput{State: before, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}, []string{"foo"})
	if err != nil {
		t.Fatal(err)
	}
	good := qaState(t, qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold"))
	if d := verifyInstalled(before, good, target); len(d) != 0 {
		t.Fatalf("[AC-049] the expected result differs: %v", d)
	}
	for name, tc := range map[string]struct {
		after []string
		want  string
	}{
		"another package upgraded":         {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.1", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "bar"},
		"another package downgraded":       {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "0.9", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "bar"},
		"another package gone":             {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "bar"},
		"a new package":                    {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold"), qaRow("extra", "amd64", "1", "install")}, "extra"},
		"a hold dropped":                   {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "install")}, "baz"},
		"a hold added":                     {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.0", "hold"), qaRow("baz", "amd64", "1.0", "hold")}, "bar"},
		"the target not upgraded":          {[]string{qaRow("foo", "amd64", "1.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "foo"},
		"the target to a third":            {[]string{qaRow("foo", "amd64", "3.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "foo"},
		"a package half installed":         {[]string{qaRow("foo", "amd64", "2.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold"), "qux\tamd64\t1\tinstall\thalf-configured\n"}, "qux"},
		"the target as a foreign instance": {[]string{qaRow("foo", "i386", "2.0", "install"), qaRow("bar", "amd64", "1.0", "install"), qaRow("baz", "amd64", "1.0", "hold")}, "foo"},
	} {
		after := qaState(t, tc.after...)
		d := verifyInstalled(before, after, target)
		if !hasString(d, tc.want) {
			t.Errorf("[AC-049] %s: difference %v does not name %s", name, d, tc.want)
		}
	}
}

// Covers AC-033, AC-034
func TestKeyRule_PD_AC033_QA_ImitationsAmongRealStanzas(t *testing.T) {
	row, ok := archiveRowFor(osRelease{ID: "debian", Codename: "bookworm"})
	if !ok {
		t.Fatal("no row")
	}
	stanza := func(site, signed string, hasSigned bool, file string) indexTarget {
		return indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security", CreatedBy: "Packages",
			Site: site, Filename: "/var/lib/apt/lists/" + file, SignedBy: signed, HasSignedBy: hasSigned}
	}
	targets := []indexTarget{
		stanza("security.example.org", "/usr/share/keyrings/debian-archive-keyring.gpg", true, "a_Packages"),
		stanza("mirror.example.net", "/usr/share/keyrings/debian-archive-keyring.pgp", true, "b_Packages"),
		stanza("evil.example.com", "", false, "c_Packages"),
		stanza("evil2.example.com", "/usr/share/keyrings/debian-archive-keyring.gpg /tmp/evil.gpg", true, "d_Packages"),
		stanza("evil3.example.com", "/usr/share/keyrings/debian-archive-../../../tmp/evil.gpg", true, "e_Packages"),
		stanza("evil4.example.com", "/usr/share/keyrings/debian-archive-keyring.gpg/../x", true, "f_Packages"),
		stanza("evil5.example.com", "", true, "g_Packages"),
		stanza("evil6.example.com", "/usr/share/keyrings/debian-archive-keyring.gpg\n", true, "h_Packages"),
		stanza("evil7.example.com", "/usr/share/keyrings/ubuntu-archive-keyring.gpg", true, "i_Packages"),
	}
	sel, err := selectSecurityIndexes(row, targets)
	if err != nil {
		t.Fatal(err)
	}
	if len(sel.Counted) != 2 || len(sel.Dropped) != 7 {
		t.Errorf("[AC-033] counted %d, dropped %d, want 2 and 7: %+v", len(sel.Counted), len(sel.Dropped), sel)
	}
	for _, c := range sel.Counted {
		if strings.HasPrefix(c.Site, "evil") {
			t.Errorf("[AC-033] an imitation counts: %s", c.Site)
		}
	}
	if sel.CountedWithoutKey {
		t.Errorf("[AC-033] a counted index without a key although a proven one exists")
	}
}

// Archive fields that only look like the row: wrong case, trailing text, another
// codename, another kind of index.
// Covers AC-033
func TestArchive_PD_AC033_QA_NearMissesDoNotMatch(t *testing.T) {
	row, _ := archiveRowFor(osRelease{ID: "debian", Codename: "bookworm"})
	base := indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security", CreatedBy: "Packages", Filename: "/var/lib/apt/lists/x_Packages"}
	if !row.matches(base) {
		t.Fatal("the base stanza must match")
	}
	for name, mut := range map[string]func(*indexTarget){
		"origin case":      func(x *indexTarget) { x.Origin = "debian" },
		"origin space":     func(x *indexTarget) { x.Origin = "Debian " },
		"label":            func(x *indexTarget) { x.Label = "Debian-Security-Extra" },
		"codename":         func(x *indexTarget) { x.Codename = "trixie-security" },
		"codename plain":   func(x *indexTarget) { x.Codename = "bookworm" },
		"codename prefix":  func(x *indexTarget) { x.Codename = "bookworm-security2" },
		"created by":       func(x *indexTarget) { x.CreatedBy = "Translations" },
		"created by empty": func(x *indexTarget) { x.CreatedBy = "" },
		"origin empty":     func(x *indexTarget) { x.Origin = "" },
		"all fields empty": func(x *indexTarget) { x.Origin, x.Label, x.Codename = "", "", "" },
	} {
		x := base
		mut(&x)
		if row.matches(x) {
			t.Errorf("[AC-033] %s: a near miss matched the Debian row", name)
		}
	}
	for _, o := range []osRelease{{ID: "raspbian", Codename: "bookworm"}, {ID: "debian"}, {ID: "", Codename: "bookworm"}, {ID: "Debian", Codename: "bookworm"}, {ID: "ubuntu"}, {ID: "linuxmint", Codename: "wilma"}} {
		if _, ok := archiveRowFor(o); ok {
			t.Errorf("[AC-033] %+v has an archive row, want none", o)
		}
	}
}

// A security index that offers a version lower than the installed one, or a
// version other than the one F installs, never puts a package in T.
// Covers AC-033, AC-034, AC-045
func TestSecurityTarget_PD_AC033_QA_OnlyTheExactVersionOfFCounts(t *testing.T) {
	state := qaState(t,
		qaRow("lowsec", "amd64", "1.5-1", "install"),
		qaRow("othersec", "amd64", "1.0-1", "install"),
		qaRow("archsec", "amd64", "1.0-1", "install"),
		qaRow("goodsec", "amd64", "1.0-1", "install"))
	text := qaInst("lowsec", "1.5-1", "1.6-1", "amd64") + qaInst("othersec", "1.0-1", "1.2-1", "amd64") +
		qaInst("archsec", "1.0-1", "1.1-1", "amd64") + qaInst("goodsec", "1.0-1", "1.1-1", "amd64") +
		qaConf("lowsec", "1.6-1", "amd64") + qaConf("othersec", "1.2-1", "amd64") + qaConf("archsec", "1.1-1", "amd64") + qaConf("goodsec", "1.1-1", "amd64") +
		"4 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	plan, changes := qaPlan(t, state, text)
	counted := newIndexOffers()
	for _, o := range [][3]string{
		{"lowsec", "amd64", "1.4-1+deb12u1"},
		{"othersec", "amd64", "1.1-1+deb12u1"},
		{"archsec", "i386", "1.1-1"},
		{"goodsec", "amd64", "1.1-1"},
	} {
		if err := counted.add(o[0], o[1], o[2]); err != nil {
			t.Fatal(err)
		}
	}
	target, err := securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare},
		Counted:     counted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := target.Tokens(); len(got) != 1 || got[0] != "goodsec" {
		t.Errorf("[AC-033] T = %v, want only goodsec", got)
	}
	if target.LeftOut.NoneAvailableProven() {
		t.Errorf("[AC-034] a left-out package exists (othersec has a newer security version than installed), yet nothing was claimed left out")
	}
	var names []string
	for _, it := range target.LeftOut.Items {
		names = append(names, it.Name)
	}
	if !hasString(names, "othersec") || hasString(names, "lowsec") {
		t.Errorf("[AC-034] left out %v: want othersec named and lowsec (its security version is lower than installed) not named", names)
	}
}

// A mirror that repeats a stanza, and two archives of one name, offer the same
// version twice; the offers are kept once.
// Covers AC-033
func TestOffers_PD_AC033_QA_RepeatedOffersCountOnce(t *testing.T) {
	o := newIndexOffers()
	for i := 0; i < 5; i++ {
		if err := o.add("foo", "amd64", "1.1-1"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(o.byName["foo"]); n != 1 {
		t.Errorf("[AC-033] %d offers kept, want 1", n)
	}
}

// Every list that proves nothing, or cannot be read, is a refusal and never an
// empty answer.
// Covers AC-033
func TestIndexReader_PD_AC033_QA_ListsThatProveNothingRefuse(t *testing.T) {
	for name, text := range map[string]string{
		"empty":            "",
		"only blank lines": "\n\n\n",
		"no stanza":        "Origin: x\n",
		"missing version":  "Package: foo\nArchitecture: amd64\n\n",
		"missing arch":     "Package: foo\nVersion: 1\n\n",
		"repeated package": "Package: foo\nPackage: bar\nVersion: 1\nArchitecture: amd64\n\n",
		"not a field":      "Package: foo\nVersion: 1\nArchitecture: amd64\ngarbage\n\n",
	} {
		r := newIndexReader(map[string]bool{"foo": true}, newIndexOffers(), 0)
		_, werr := r.Write([]byte(text))
		ferr := r.Finish()
		if werr == nil && ferr == nil {
			t.Errorf("[AC-033] %s: no error from a list that proves nothing", name)
		}
	}
}

// The three tests below confirm findings S8-02, S8-03 and S8-04 of the security
// review of slice 8. Each asserts today's behaviour, which is the defect: an
// approval (or a "nothing to do") where a refusal belongs. When the finding is
// fixed, the test fails and must be turned round to expect the refusal.

// Known defect S8-02 (medium): apt text that contradicts itself counts as proof.
// Covers AC-075
func TestFamilies_PD_AC075_QA_KnownDefectS8_02_ContradictorySummaryCountsAsProof(t *testing.T) {
	state := qaState(t,
		qaRow("systemd", "amd64", "250", "install"),
		qaRow("libsystemd0", "amd64", "250", "install"))
	in := func(plan *simPlan, changes []PlanChange) targetInput {
		return targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare}
	}
	// 1. The summary says 2 upgraded, only one Inst line was read.
	plan, changes := qaPlan(t, state, qaInst("systemd", "250", "251", "amd64")+qaConf("systemd", "251", "amd64")+
		"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	if _, err := selectedTarget(in(plan, changes), []string{"systemd"}); err != nil {
		t.Logf("S8-02 (counts) seems fixed: %v", err)
	} else {
		t.Log("S8-02 confirmed: systemd approved without libsystemd0 although the summary counts 2 upgrades")
	}
	if _, err := selectedTarget(in(plan, changes), []string{"systemd"}); err != nil {
		t.Errorf("expected today's approval (defect S8-02), got %v; if this is now a refusal, flip the test", err)
	}
	// 2. A kept-back block with an unreadable name and "0 not upgraded".
	plan, _ = qaPlan(t, state, "The following packages have been kept back:\n  Libsystemd0\n0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	if got := plan.Proof("libsystemd0", "amd64", qaNative); got != proofCurrent {
		t.Errorf("S8-02: proof with an unreadable kept-back name = %v, defect expects proofCurrent", got)
	}
	// 3. A kept-back name that matches no installed instance.
	plan, _ = qaPlan(t, state, "The following packages have been kept back:\n  libsystemd0:amd64\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n")
	if got := plan.Proof("libsystemd0", "amd64", qaNative); got != proofCurrent {
		t.Errorf("S8-02: proof with a kept-back name that no lookup finds = %v, defect expects proofCurrent", got)
	}
}

// Known defect S8-03 (medium): a member pinned to its old version looks current
// ("0 not upgraded"), so a family is approved while a counted index offers the
// newer member, which the result then lists as left out.
// Covers AC-075, AC-034
func TestFamilies_PD_AC075_QA_KnownDefectS8_03_PinnedMemberCountsAsCurrent(t *testing.T) {
	state := qaState(t,
		qaRow("grub-fix", "amd64", "1", "install"),
		qaRow("shim-fix", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("grub-fix", "1", "2", "amd64")+qaConf("grub-fix", "2", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	counted := newIndexOffers()
	for _, n := range []string{"grub-fix", "shim-fix"} {
		if err := counted.add(n, "amd64", "2"); err != nil {
			t.Fatal(err)
		}
	}
	target, err := securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare},
		Counted:     counted,
	})
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, it := range target.LeftOut.Items {
		left = append(left, it.Name)
	}
	if got := target.Tokens(); len(got) != 1 || got[0] != "grub-fix" || !hasString(left, "shim-fix") {
		t.Errorf("S8-03: T = %v, left out %v; defect expects grub-fix approved and shim-fix left out", got, left)
	}
}

// Known defect S8-04 (medium): an index list that was read only in part looks
// complete. Finish knows nothing about how the command ended, so a list cut after
// one stanza gives no offers, no refusal and "No security updates are available".
// Covers AC-033, AC-034
func TestIndexReader_PD_AC033_QA_KnownDefectS8_04_PartialListLooksComplete(t *testing.T) {
	state := qaState(t, qaRow("sec-a", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaSummaryNone)
	offers := newIndexOffers()
	r := newIndexReader(map[string]bool{"sec-a": true}, offers, 0)
	// One stanza of another package; the stanza of sec-a was never delivered.
	if _, err := r.Write([]byte("Package: other\nVersion: 1\nArchitecture: all\n\n")); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(); err != nil {
		t.Fatalf("Finish refused (S8-04 seems fixed): %v", err)
	}
	target, err := securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare},
		Counted:     offers,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !target.LeftOut.NoneAvailableProven() {
		t.Errorf("S8-04: defect expects NoneAvailableProven() == true after a partial list")
	}
}

// Known defect QA8-D2 (low): Security only evaluates the ZFS family with every
// counted candidate in T, including a kernel-family package that is taken out of T
// afterwards. AD-013 says ZFS is incomplete when F changes a package of a kernel
// family; here the tools are approved while the kernel package is left out. It
// needs a kernel-family package that a counted index offers, which only a forged
// label can cause. The test asserts today's behaviour; flip it when fixed.
// Covers AC-063
func TestFamilies_PD_AC063_QA_KnownDefectQA8_D2_ZFSApprovedWhileKernelFamilyIsLeftOut(t *testing.T) {
	state := qaState(t,
		qaRow("proxmox-kernel-6.8", "amd64", "1", "install"),
		qaRow("zfsutils-linux", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("proxmox-kernel-6.8", "1", "2", "amd64")+qaInst("zfsutils-linux", "1", "2", "amd64")+
		qaConf("proxmox-kernel-6.8", "2", "amd64")+qaConf("zfsutils-linux", "2", "amd64")+
		"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	counted := newIndexOffers()
	for _, n := range []string{"proxmox-kernel-6.8", "zfsutils-linux"} {
		if err := counted.add(n, "amd64", "2"); err != nil {
			t.Fatal(err)
		}
	}
	target, err := securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare},
		Counted:     counted,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := target.Tokens(); len(got) != 1 || got[0] != "zfsutils-linux" {
		t.Errorf("QA8-D2: T = %v; defect expects zfsutils-linux alone (AD-013 wants nothing)", got)
	}
}
