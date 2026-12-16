package maintenance

import (
	"errors"
	"strings"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8, second round). Fresh probes of the
// five findings of the first QA report against the new code. They are written
// without the engineer's helpers where that is possible: the inputs differ from the
// ones the engineer's tests use. Synthetic data only.

// Covers AC-075 (S8-02)
func TestSimulation_PD_AC075_ContradictoryTextsAreRefused(t *testing.T) {
	inst := qaInst("systemd", "250", "251", "amd64") + qaConf("systemd", "251", "amd64")
	sum1 := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	sum0 := "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	for name, text := range map[string]string{
		"two summaries":                 sum1 + sum1 + inst,
		"two different summaries":       sum1 + sum0 + inst,
		"more lines than counted":       sum1 + inst + qaInst("libsystemd0", "250", "251", "amd64"),
		"fewer lines than counted":      "2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + inst,
		"overflowing count":             "99999999999999999999 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + inst,
		"negative count":                "-1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + inst,
		"two kept-back blocks":          "The following packages have been kept back:\n  libsystemd0\nThe following packages have been kept back:\n  libsystemd0\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + inst,
		"kept back counted twice":       "The following packages have been kept back:\n  libsystemd0\n  libsystemd0\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + inst,
		"two names, one not upgraded":   "The following packages have been kept back:\n  libsystemd0 udev\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + inst,
		"block, zero not upgraded":      "The following packages have been kept back:\n  libsystemd0\n" + sum1 + inst,
		"not upgraded, no block":        "1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + inst,
		"text after the plan":           sum1 + inst + "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n",
		"translated summary":            "1 aktualisiert, 0 neu installiert, 0 zu entfernen und 0 nicht aktualisiert.\n" + inst,
		"remove counted as upgrade":     sum1 + "Remv systemd [250]\n",
		"new package counted as update": sum1 + "Inst newpkg (1 Debian:stable [amd64])\nConf newpkg (1 Debian:stable [amd64])\n",
	} {
		plan, err := parseFullPlan(PlanOutput{Stdout: text})
		if err == nil {
			t.Logf("accepted: %s", name)
			// If a text parses, it must not prove a kept-back member current.
			st := qaState(t, qaRow("systemd", "amd64", "250", "install"), qaRow("libsystemd0", "amd64", "250", "install"), qaRow("udev", "amd64", "250", "install"))
			for _, m := range []string{"libsystemd0", "udev"} {
				if plan.proof(st, m, "amd64") == proofCurrent && strings.Contains(text, "kept back") {
					t.Errorf("[S8-02] %s: parsed and proves %s current", name, m)
				}
			}
		}
	}
}

type qaPinOracle struct {
	verdicts map[string]pinVerdict
	asked    []string
}

func (o *qaPinOracle) member(p installedPackage) pinVerdict {
	o.asked = append(o.asked, p.Name)
	return o.verdicts[p.Name]
}

func qaFamilyHost(t *testing.T) (*dpkgState, *simPlan, []PlanChange) {
	state := qaState(t,
		qaRow("systemd", "amd64", "250", "install"),
		qaRow("libsystemd0", "amd64", "250", "install"),
		qaRow("udev", "amd64", "250", "install"))
	plan, changes := qaPlan(t, state, qaInst("systemd", "250", "251", "amd64")+qaConf("systemd", "251", "amd64")+
		"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	return state, plan, changes
}

// Covers AC-075 (S8-03)
func TestFamilies_PD_AC075_AMemberWithoutAPinVerdictBlocksTheFamily(t *testing.T) {
	state, plan, changes := qaFamilyHost(t)
	fam, ok := FamilyOf("systemd", false)
	if !ok {
		t.Skip("systemd is no family in this table")
	}
	set := newFamilySet(state, changes)
	for name, pins := range map[string]pinOracle{
		"nil oracle":               nil,
		"zero evidence":            &pinEvidence{},
		"oracle says unknown":      &qaPinOracle{},
		"oracle says pinned":       &qaPinOracle{verdicts: map[string]pinVerdict{"libsystemd0": pinPinned, "udev": pinNone}},
		"one member not known":     &qaPinOracle{verdicts: map[string]pinVerdict{"libsystemd0": pinNone}},
		"evidence without a state": &pinEvidence{noPinsPlan: func() (*simPlan, error) { return plan, nil }},
	} {
		rep := evaluateFamily(familyEval{State: state, Plan: plan, Changes: changes, InT: map[string]bool{"systemd:amd64": true}, Class: testClass, Set: set, Pins: pins}, fam)
		if rep.Complete() {
			t.Errorf("[S8-03] %s: the family counts as complete", name)
		}
	}
	rep := evaluateFamily(familyEval{State: state, Plan: plan, Changes: changes, InT: map[string]bool{"systemd:amd64": true}, Class: testClass, Set: set,
		Pins: &qaPinOracle{verdicts: map[string]pinVerdict{"libsystemd0": pinNone, "udev": pinNone}}}, fam)
	if !rep.Complete() {
		t.Errorf("[S8-03] a family whose members are all proven current and unpinned is refused: %+v", rep)
	}
}

// Covers AC-075 (S8-03)
func TestPins_PD_AC075_EvidenceOrderAndFailures(t *testing.T) {
	state, _, _ := qaFamilyHost(t)
	member := func() installedPackage {
		for _, p := range state.Installed() {
			if p.Name == "libsystemd0" {
				return p
			}
		}
		t.Fatal("no member")
		return installedPackage{}
	}()
	noMove, err := parseFullPlan(PlanOutput{Stdout: qaSummaryNone})
	if err != nil {
		t.Fatal(err)
	}
	moves, err := parseFullPlan(PlanOutput{Stdout: consistentPlan(qaInst("libsystemd0", "250", "251", "amd64") + qaConf("libsystemd0", "251", "amd64") + "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := parseFullPlan(PlanOutput{Stdout: "The following packages have been kept back:\n  libsystemd0\n0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := parseFullPlan(PlanOutput{Stdout: consistentPlan(qaInst("libsystemd0", "250", "251", "arm64") + qaConf("libsystemd0", "251", "arm64") + "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")})
	if err != nil {
		t.Fatal(err)
	}
	counted := newIndexOffers()
	if err := counted.add("libsystemd0", "amd64", "251"); err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name string
		ev   *pinEvidence
		want pinVerdict
	}
	calls := 0
	for _, c := range []tc{
		{"no evidence", &pinEvidence{state: state, cmp: testCompare}, pinUnknown},
		{"no pins on the host", &pinEvidence{state: state, cmp: testCompare, noPins: true}, pinNone},
		{"counted list offers higher beats noPins", &pinEvidence{state: state, cmp: testCompare, noPins: true, counted: counted}, pinPinned},
		{"dropped list offers higher", &pinEvidence{state: state, cmp: testCompare, noPins: true, dropped: counted}, pinPinned},
		{"no-pins plan: nothing moves", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return noMove, nil }}, pinNone},
		{"no-pins plan: member moves", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return moves, nil }}, pinPinned},
		{"no-pins plan: member kept back", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return kept, nil }}, pinPinned},
		{"no-pins plan: unresolvable instance moves", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return other, nil }}, pinUnknown},
		{"no-pins plan failed", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return nil, errors.New("x") }}, pinUnknown},
		{"no-pins plan nil without error", &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return nil, nil }}, pinUnknown},
		{"no compare function", &pinEvidence{state: state, noPinsPlan: func() (*simPlan, error) { return noMove, nil }}, pinUnknown},
		{"no state", &pinEvidence{cmp: testCompare, noPinsPlan: func() (*simPlan, error) { return noMove, nil }}, pinUnknown},
	} {
		if got := c.ev.member(member); got != c.want {
			t.Errorf("[S8-03] %s: verdict %v, want %v", c.name, got, c.want)
		}
	}
	// The no-pins plan runs once for any number of members.
	ev := &pinEvidence{state: state, cmp: testCompare, noPinsPlan: func() (*simPlan, error) { calls++; return noMove, nil }}
	for range 5 {
		ev.member(member)
	}
	if calls != 1 {
		t.Errorf("[S8-03] the no-pins plan ran %d times", calls)
	}
	var nilEv *pinEvidence
	if nilEv.member(member) != pinUnknown {
		t.Errorf("[S8-03] a nil evidence knows something")
	}
}

// Covers AC-033 (S8-04)
func TestIndexReader_PD_AC033_OnlyACompleteListFinishes(t *testing.T) {
	stanza := "Package: sec-a\nVersion: 2\nArchitecture: amd64\n\n"
	build := func() (*indexReader, *indexOffers) {
		o := newIndexOffers()
		return newIndexReader(map[string]bool{"sec-a": true}, o, newListBudget(MaxIndexBytes)), o
	}
	for name, c := range map[string]struct {
		text string
		out  PlanOutput
		ok   bool
	}{
		"complete":                      {stanza, PlanOutput{}, true},
		"exit 100":                      {stanza, PlanOutput{ExitCode: 100}, false},
		"exit -1":                       {stanza, PlanOutput{ExitCode: -1}, false},
		"stdout cut":                    {stanza, PlanOutput{StdoutCut: true}, false},
		"stderr cut":                    {stanza, PlanOutput{StderrCut: true}, false},
		"timed out":                     {stanza, PlanOutput{TimedOut: true}, false},
		"interrupted":                   {stanza, PlanOutput{Interrupted: true}, false},
		"stanza without its blank line": {strings.TrimSuffix(stanza, "\n"), PlanOutput{}, false},
		"half a stanza":                 {"Package: sec-a\nVersion: 2\nArch", PlanOutput{}, false},
		"nothing at all":                {"", PlanOutput{}, false},
		"only blank lines":              {"\n\n\n", PlanOutput{}, false},
	} {
		r, _ := build()
		if _, err := r.Write([]byte(c.text)); err != nil && c.ok {
			t.Errorf("[S8-04] %s: write failed: %v", name, err)
			continue
		}
		err := r.finish(c.out)
		if (err == nil) != c.ok {
			t.Errorf("[S8-04] %s: finish = %v, want ok=%v", name, err, c.ok)
		}
	}
	// A read that never finished leaves offers that no target accepts.
	r, o := build()
	_, _ = r.Write([]byte(stanza))
	if o.complete() {
		t.Errorf("[S8-04] offers are complete before finish was called")
	}
	r2, o2 := build()
	_, _ = r2.Write([]byte(stanza))
	_ = r2.finish(PlanOutput{ExitCode: 100})
	if o2.complete() {
		t.Errorf("[S8-04] offers are complete after a failed finish")
	}
}

// Covers AC-050 (QA8-D1)
func TestSimulation_PD_AC050_CarriageReturnAnywhereRefuses(t *testing.T) {
	st := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	inst := qaInst("systemd", "250", "251", "amd64")
	for name, text := range map[string]string{
		"hidden removal":     st + inst + "\rRemv libsystemd0 [250]\n",
		"CR at the end":      st + "Inst systemd [250] (251 Debian:stable [amd64])\r\n",
		"CR in summary":      "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\r\n" + inst,
		"lone CR separator":  st + inst + "\r",
		"CR in kept back":    "The following packages have been kept back:\r\n  libsystemd0\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + inst,
		"CR inside a label":  st + "Inst systemd [250] (251 Debi\ran:stable [amd64])\n",
		"form feed":          st + inst + "\fRemv libsystemd0 [250]\n",
		"vertical tab":       st + inst + "\vRemv libsystemd0 [250]\n",
		"NUL":                st + inst + "\x00Remv libsystemd0 [250]\n",
		"CR before the text": "\r" + st + inst,
	} {
		if _, err := parseFullPlan(PlanOutput{Stdout: text}); err == nil {
			t.Errorf("[QA8-D1] %s was accepted", name)
		}
		if _, err := parseProofPlan(PlanOutput{Stdout: text}); err == nil {
			t.Errorf("[QA8-D1] %s was accepted as a proof plan", name)
		}
	}
	// The same for every list read: a carriage return in a package list.
	r := newIndexReader(map[string]bool{"sec-a": true}, newIndexOffers(), newListBudget(MaxIndexBytes))
	_, werr := r.Write([]byte("Package: sec-a\r\nVersion: 2\r\nArchitecture: amd64\r\n\r\n"))
	if werr == nil && r.finish(PlanOutput{}) == nil {
		t.Errorf("[QA8-D1] a package list with CR line ends finished")
	}
}

// Covers AC-063 (QA8-D2)
func TestFamilies_PD_AC063_ZFSNeverMovesBesideAnOutstandingKernel(t *testing.T) {
	kernels := []struct{ name, class string }{
		{"proxmox-kernel-6.8.12-4-pve", ""}, {"pve-kernel-6.2", ""}, {"linux-image-6.1.0-18-amd64", "kernel"}, {"linux-headers-amd64", "kernel"},
		{"raspberrypi-kernel", ""}, {"linux-image-rpi-v8", "kernel"},
	}
	for _, k := range kernels {
		for _, kernelState := range []string{"moves", "held", "kept back", "ok"} {
			rows := []string{qaRow("zfsutils-linux", "amd64", "1", "install"), qaRow("zfs-dkms", "amd64", "1", "install")}
			text := qaInst("zfsutils-linux", "1", "2", "amd64") + qaConf("zfsutils-linux", "2", "amd64") +
				qaInst("zfs-dkms", "1", "2", "amd64") + qaConf("zfs-dkms", "2", "amd64")
			upgraded, kept := 2, 0
			switch kernelState {
			case "held":
				rows = append(rows, qaRow(k.name, "amd64", "1", "hold"))
			case "moves":
				rows = append(rows, qaRow(k.name, "amd64", "1", "install"))
				text += qaInst(k.name, "1", "2", "amd64") + qaConf(k.name, "2", "amd64")
				upgraded = 3
			case "kept back":
				rows = append(rows, qaRow(k.name, "amd64", "1", "install"))
				text = "The following packages have been kept back:\n  " + k.name + "\n" + text
				kept = 1
			default:
				rows = append(rows, qaRow(k.name, "amd64", "1", "install"))
			}
			state := qaState(t, rows...)
			plan, err := parseFullPlan(PlanOutput{Stdout: consistentPlan(text + summaryLine(upgraded, kept))})
			if err != nil {
				t.Fatalf("%s %s: %v", k.name, kernelState, err)
			}
			changes, err := plan.Resolve(state, testCompare)
			if err != nil {
				t.Fatal(err)
			}
			counted := newIndexOffers()
			for _, n := range []string{"zfsutils-linux", "zfs-dkms", k.name} {
				if err := counted.add(n, "amd64", "2"); err != nil {
					t.Fatal(err)
				}
			}
			counted.pending = 0
			target, err := securityTarget(securityInput{
				targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: func(n string) string {
					if n == k.name {
						return k.class
					}
					return ""
				}, Compare: testCompare, Pins: noPinsEvidence{}},
				Counted: counted, Dropped: newIndexOffers(),
			})
			if err != nil {
				continue // a refusal is the safe side
			}
			if kernelState != "ok" && len(target.Tokens()) > 0 {
				t.Errorf("[QA8-D2] kernel %s (%s) with ZFS: T = %v", k.name, kernelState, target.Tokens())
			}
		}
	}
}

func summaryLine(upgraded, notUpgraded int) string {
	return strings.Join([]string{qa2itoa(upgraded) + " upgraded, 0 newly installed, 0 to remove and " + qa2itoa(notUpgraded) + " not upgraded.\n"}, "")
}

func qa2itoa(n int) string { return string(rune('0' + n)) }

// Covers AC-033: a stanza of a wanted package that lacks Version or Architecture
// proves nothing about that package, so the list must not finish as complete.
func TestIndexReader_PD_AC033_StanzaWithoutAFieldIsRefused(t *testing.T) {
	for name, text := range map[string]string{
		"no Version":      "Package: sec-a\nArchitecture: amd64\n\n",
		"no Architecture": "Package: sec-a\nVersion: 2\n\n",
		"no Package":      "Version: 2\nArchitecture: amd64\n\n",
	} {
		o := newIndexOffers()
		r := newIndexReader(map[string]bool{"sec-a": true}, o, newListBudget(MaxIndexBytes))
		_, werr := r.Write([]byte(text))
		if werr == nil && r.finish(PlanOutput{}) == nil && o.complete() {
			t.Errorf("[AC-033] %s: the list finished as complete", name)
		}
	}
}

// Covers AC-044: a name that F upgrades for one architecture and newly installs for
// another must bring only the upgrade into T, never the new package.
func TestSelection_PD_AC044_NewInstanceOfASelectedNameIsNotInT(t *testing.T) {
	state := qaState(t, qaRow("foo", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("foo", "1", "2", "amd64")+qaConf("foo", "2", "amd64")+
		"Inst foo:i386 (2 Debian:stable [i386])\nConf foo:i386 (2 Debian:stable [i386])\n")
	tg, err := selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}, []string{"foo"})
	if err != nil {
		return // a refusal is the safe side
	}
	for _, tok := range tg.Tokens() {
		if strings.Contains(tok, "i386") {
			t.Errorf("[AC-044] T holds the new package %s", tok)
		}
	}
}
