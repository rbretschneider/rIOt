package maintenance

import (
	"strings"
	"testing"
)

// Tests for the fixes after the security review and the QA of slice 8
// (S8-01..S8-12, QA8-D1, QA8-D2). Every text below is synthetic.

// Covers AC-033
func TestListFile_PD_AC033_PortAndPercent(t *testing.T) {
	for _, ok := range []string{
		"/var/lib/apt/lists/mirror.example_8080_debian_dists_bookworm-security_main_binary-amd64_Packages",
		"/var/lib/apt/lists/host%3a8080_x_Packages",
		"/var/lib/apt/lists/a:b",
	} {
		if !validListFile(ok) {
			t.Errorf("[AC-033] %q must be a list file (S8-06)", ok)
		}
	}
	for _, bad := range []string{
		"/var/lib/apt/lists/a/b", "/var/lib/apt/lists/", "/var/lib/apt/lists/.hidden", "/var/lib/apt/lists/lock",
		"/var/lib/apt/lists/partial", "/var/lib/apt/lists/a b", "/var/lib/apt/lists/a;b", "/var/lib/apt/lists/..",
		"/var/lib/apt/lists/a\nb", "/etc/passwd", "/var/lib/apt/lists/" + strings.Repeat("a", 256),
	} {
		if validListFile(bad) {
			t.Errorf("[AC-033] %q must not be a list file", bad)
		}
	}
}

// Covers AC-033
func TestApt_PD_AC033_TwoLineLabelElsewhere(t *testing.T) {
	// A field that continues on the next line belongs to its field. A stanza whose
	// Label wraps cannot be taken for the archive row by the first line alone, and a
	// continuation never opens a field of its own (S8-05).
	text := "Origin: Debian\nLabel: Debian-Security\n Elsewhere\nCodename: bookworm-security\nCreated-By: Packages\nFilename: /var/lib/apt/lists/a_Packages\n\n"
	targets, err := parseIndexTargets(PlanOutput{Stdout: text})
	if err != nil || len(targets) != 1 {
		t.Fatalf("[AC-033] parse: %v %v", targets, err)
	}
	if targets[0].Label == "Debian-Security" {
		t.Errorf("[AC-033] label = %q: the continuation line was lost", targets[0].Label)
	}
	row, _ := archiveRowFor(osRelease{ID: "debian", Codename: "bookworm"})
	if row.matches(targets[0]) {
		t.Errorf("[AC-033] a stanza with a two-line label matched the archive row")
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: " continuation first\nFilename: /a\n\n"}); RefusalCode(err) != PlanRefuseSecurityUnknown {
		t.Errorf("[AC-033] a continuation without a field: err %v, want %s", err, PlanRefuseSecurityUnknown)
	}
	if _, err := parseIndexTargets(PlanOutput{Stdout: "Filename: /a\n\n continuation after blank\n"}); RefusalCode(err) != PlanRefuseSecurityUnknown {
		t.Errorf("[AC-033] a continuation after a blank line: err %v, want %s", err, PlanRefuseSecurityUnknown)
	}
}

// Covers AC-033
func TestArchive_PD_AC033_EmptyRowMatchesNothing(t *testing.T) {
	stanza := indexTarget{Origin: "", Label: "", Suite: "", Codename: "", CreatedBy: "Packages"}
	if (archiveRow{}).matches(stanza) {
		t.Errorf("[AC-033] the empty row matched an empty stanza (S8-07)")
	}
	full := archiveRow{Name: "x", Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security"}
	for name, row := range map[string]archiveRow{
		"no name":                  {Origin: "Debian", Label: "Debian-Security", Codename: "c"},
		"no origin":                {Name: "x", Label: "Debian-Security", Codename: "c"},
		"no label":                 {Name: "x", Origin: "Debian", Codename: "c"},
		"no codename and no suite": {Name: "x", Origin: "Debian", Label: "Debian-Security"},
	} {
		if row.matches(indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "c", CreatedBy: "Packages"}) {
			t.Errorf("[AC-033] a row with %s matched", name)
		}
	}
	if !full.matches(indexTarget{Origin: "Debian", Label: "Debian-Security", Codename: "bookworm-security", CreatedBy: "Packages"}) {
		t.Errorf("[AC-033] a complete row must still match")
	}
	if _, err := selectSecurityIndexes(osRelease{ID: "debian"}, nil); RefusalCode(err) != PlanRefuseSecurityUnknown {
		t.Errorf("[AC-033] a system without a row: err %v, want %s", err, PlanRefuseSecurityUnknown)
	}
}

// Covers AC-050
func TestSimulation_PD_AC050_TextAfterPlanLinesRefuses(t *testing.T) {
	good := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + qaInst("foo", "1", "2", "amd64") + qaConf("foo", "2", "amd64")
	if _, err := parseFullPlan(PlanOutput{Stdout: good}); err != nil {
		t.Fatalf("[AC-050] a good plan: %v", err)
	}
	for name, tail := range map[string]string{
		"a line of free text":       "Something happened\n",
		"a second summary":          "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n",
		"a kept-back block":         "The following packages have been kept back:\n  bar\n",
		"a blank line then text":    "\nstray\n",
		"a plan word in the middle": " Inst bar [1] (2 Debian:stable [amd64])\n",
	} {
		_, err := parseFullPlan(PlanOutput{Stdout: good + tail})
		if RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[AC-050][S8-08] %s: err = %v, want %s", name, err, PlanRefusePlanUnverified)
		}
	}
}

// Covers AC-033
func TestIndexReader_PD_AC033_OneBudgetForAllLists(t *testing.T) {
	stanza := "Package: aa\nVersion: 1\nArchitecture: all\n\n"
	budget := newListBudget(int64(len(stanza) * 2))
	for i := 0; i < 2; i++ {
		r := newIndexReader(map[string]bool{"aa": true}, newIndexOffers(), budget)
		if _, err := r.Write([]byte(stanza)); err != nil {
			t.Fatalf("[AC-033] list %d inside the budget: %v", i, err)
		}
	}
	r := newIndexReader(map[string]bool{"aa": true}, newIndexOffers(), budget)
	if _, err := r.Write([]byte("x")); err == nil {
		t.Errorf("[AC-033][S8-09] a third list drew from a spent budget")
	}
	if _, err := newIndexReader(map[string]bool{}, newIndexOffers(), nil).Write([]byte("x")); err == nil {
		t.Errorf("[AC-033] a reader without a budget read a byte")
	}
	if _, err := newIndexReader(map[string]bool{}, newIndexOffers(), newListBudget(0)).Write([]byte("x")); err == nil {
		t.Errorf("[AC-033] a reader with an empty budget read a byte")
	}
}

// Covers AC-033
func TestIndexReader_PD_AC033_UnfinishedListIsR13(t *testing.T) {
	const stanza = "Package: aa\nVersion: 1\nArchitecture: all\n\n"
	cases := map[string]struct {
		text string
		out  PlanOutput
	}{
		"exit 100":             {stanza, PlanOutput{ExitCode: 100}},
		"timed out":            {stanza, PlanOutput{TimedOut: true}},
		"interrupted":          {stanza, PlanOutput{Interrupted: true}},
		"cut inside a line":    {"Package: aa\nVersion: 1\nArchitecture: al", PlanOutput{}},
		"cut inside a stanza":  {"Package: aa\nVersion: 1\n", PlanOutput{}},
		"cut before the blank": {"Package: aa\nVersion: 1\nArchitecture: all\n", PlanOutput{}},
		"no byte at all":       {"", PlanOutput{}},
		"only blank lines":     {"\n\n", PlanOutput{}},
	}
	for name, c := range cases {
		offers := newIndexOffers()
		r := newIndexReader(map[string]bool{"aa": true}, offers, newListBudget(MaxIndexBytes))
		_, _ = r.Write([]byte(c.text))
		if err := r.finish(c.out); RefusalCode(err) != PlanRefuseSecurityUnknown {
			t.Errorf("[AC-033][S8-04] %s: finish = %v, want %s", name, err, PlanRefuseSecurityUnknown)
		}
		if offers.complete() {
			t.Errorf("[AC-033][S8-04] %s: the offers are complete after a failed list", name)
		}
	}
	offers := newIndexOffers()
	r := newIndexReader(map[string]bool{"aa": true}, offers, newListBudget(MaxIndexBytes))
	if offers.complete() {
		t.Errorf("[AC-033] offers with an open reader are complete")
	}
	_, _ = r.Write([]byte(stanza))
	if err := r.finish(PlanOutput{}); err != nil || !offers.complete() {
		t.Errorf("[AC-033] a whole list: finish %v, complete %v", err, offers.complete())
	}
}

// Covers AC-044, AC-064
func TestTarget_PD_AC064_InstancesNotNames(t *testing.T) {
	// ms is installed for two architectures; the counted list offers only the
	// amd64 build. F moves both. Counting by name would approve ms:i386 too; the
	// instance rule leaves the name out as a whole (S8-10).
	state := qaState(t, qaRow("ms", "amd64", "1", "install"), qaRow("ms", "i386", "1", "install"))
	plan, changes := qaPlan(t, state,
		qaInst("ms", "1", "2", "amd64")+qaInst("ms:i386", "1", "2", "i386")+qaConf("ms", "2", "amd64")+qaConf("ms:i386", "2", "i386")+
			"2 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	counted := newIndexOffers()
	if err := counted.add("ms", "amd64", "2"); err != nil {
		t.Fatal(err)
	}
	counted.pending = 0
	tg, err := securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}},
		Counted:     counted, Dropped: newIndexOffers(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := tg.Tokens(); len(got) != 0 {
		t.Errorf("[AC-064] T = %v, want nothing: not every installed architecture of ms is in the list", got)
	}
	found := false
	for _, it := range tg.LeftOut.Items {
		if it.Name == "ms" && it.Reason == LeftOutOther {
			found = true
		}
	}
	if !found {
		t.Errorf("[AC-064] left out %+v, want ms named as left out", tg.LeftOut.Items)
	}
	// Both architectures offered: both are in T, in plan order.
	if err := counted.add("ms", "i386", "2"); err != nil {
		t.Fatal(err)
	}
	tg, err = securityTarget(securityInput{
		targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}},
		Counted:     counted, Dropped: newIndexOffers(),
	})
	if err != nil || !equalStrings(tg.Tokens(), []string{"ms", "ms:i386"}) {
		t.Errorf("[AC-064] both builds offered: T = %v, err %v", tg.Tokens(), err)
	}
}

// Covers AC-034, AC-075
func TestTarget_PD_AC034_IncompleteOffersAreR13(t *testing.T) {
	state := qaState(t, qaRow("foo", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("foo", "1", "2", "amd64")+qaConf("foo", "2", "amd64")+"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	done, open := newIndexOffers(), newIndexOffers()
	_ = newIndexReader(map[string]bool{"foo": true}, open, newListBudget(MaxIndexBytes)) // never finished
	for name, c := range map[string][2]*indexOffers{
		"counted unfinished": {open, done},
		"dropped unfinished": {done, open},
		"counted missing":    {nil, done},
	} {
		_, err := securityTarget(securityInput{
			targetInput: targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}},
			Counted:     c[0], Dropped: c[1],
		})
		if RefusalCode(err) != PlanRefuseSecurityUnknown {
			t.Errorf("[AC-034][S8-04] %s: err %v, want %s", name, err, PlanRefuseSecurityUnknown)
		}
	}
}

// Covers AC-075
func TestPins_PD_AC075_NoEvidenceMeansIncomplete(t *testing.T) {
	state := qaState(t, qaRow("grub-fix", "amd64", "1", "install"), qaRow("shim-fix", "amd64", "1", "install"))
	plan, changes := qaPlan(t, state, qaInst("grub-fix", "1", "2", "amd64")+qaConf("grub-fix", "2", "amd64")+"1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n")
	run := func(pins pinOracle) (*planTarget, error) {
		return selectedTarget(targetInput{State: state, Plan: plan, Changes: changes, Class: testClass, Compare: testCompare, Pins: pins}, []string{"grub-fix"})
	}
	for name, pins := range map[string]pinOracle{
		"nil oracle":     nil,
		"empty evidence": &pinEvidence{},
		"pinned member":  pinsOf{"shim-fix": pinPinned},
		"unknown member": pinsOf{},
	} {
		_, err := run(pins)
		r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
		if len(r.Groups) == 0 {
			t.Errorf("[AC-075] %s: no group in %+v", name, r)
			continue
		}
		want := GroupUnproven
		if name == "pinned member" {
			want = GroupPinned
		}
		if r.Groups[0].Reason != want {
			t.Errorf("[AC-075] %s: reason %s, want %s", name, r.Groups[0].Reason, want)
		}
	}
	if _, err := run(noPinsEvidence{}); err != nil {
		t.Errorf("[AC-075] a host without pins must approve the whole family: %v", err)
	}
}

// Covers AC-075
func TestPins_PD_AC075_EvidenceOrder(t *testing.T) {
	state := qaState(t, qaRow("shim-fix", "amd64", "1", "install"))
	member := installedPackage{Name: "shim-fix", Arch: "amd64", Version: "1"}
	offers := newIndexOffers()
	_ = offers.add("shim-fix", "amd64", "2")
	offers.pending = 0

	// 1. An offered higher version beats "no pins".
	if got := (&pinEvidence{state: state, cmp: testCompare, counted: offers, noPins: true}).member(member); got != pinPinned {
		t.Errorf("[AC-075] evidence 1 = %v, want pinned", got)
	}
	// 2. No pins on the host.
	if got := (&pinEvidence{state: state, cmp: testCompare, noPins: true}).member(member); got != pinNone {
		t.Errorf("[AC-075] evidence 2 = %v, want none", got)
	}
	// 3. The plan without pins runs once, and decides.
	calls := 0
	planText := func(text string) func() (*simPlan, error) {
		return func() (*simPlan, error) {
			calls++
			return parseFullPlan(PlanOutput{Stdout: text})
		}
	}
	moves := "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + qaInst("shim-fix", "1", "2", "amd64") + qaConf("shim-fix", "2", "amd64")
	e := &pinEvidence{state: state, cmp: testCompare, noPinsPlan: planText(moves)}
	for i := 0; i < 3; i++ {
		if got := e.member(member); got != pinPinned {
			t.Errorf("[AC-075] evidence 3, plan moves the member = %v, want pinned", got)
		}
	}
	if calls != 1 {
		t.Errorf("[AC-075] the plan without pins ran %d times, want once per run", calls)
	}
	quiet := "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"
	if got := (&pinEvidence{state: state, cmp: testCompare, noPinsPlan: planText(quiet)}).member(member); got != pinNone {
		t.Errorf("[AC-075] evidence 3, nothing moves = %v, want none", got)
	}
	kept := "The following packages have been kept back:\n  shim-fix\n0 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n"
	if got := (&pinEvidence{state: state, cmp: testCompare, noPinsPlan: planText(kept)}).member(member); got != pinPinned {
		t.Errorf("[AC-075] evidence 3, member kept back = %v, want pinned", got)
	}
	noSummary := qaInst("other", "1", "2", "amd64") + qaConf("other", "2", "amd64")
	for name, run := range map[string]func() (*simPlan, error){
		"plan failed":           func() (*simPlan, error) { return nil, refuse(PlanRefusePlanUnverified, "cut") },
		"plan is nil":           func() (*simPlan, error) { return nil, nil },
		"plan cannot be placed": planText(noSummary),
	} {
		if got := (&pinEvidence{state: state, cmp: testCompare, noPinsPlan: run}).member(member); got != pinUnknown {
			t.Errorf("[AC-075] %s = %v, want not known", name, got)
		}
	}
	if got := (*pinEvidence)(nil).member(member); got != pinUnknown {
		t.Errorf("[AC-075] a nil evidence = %v, want not known", got)
	}
}
