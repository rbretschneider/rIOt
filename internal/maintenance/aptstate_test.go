package maintenance

import (
	"errors"
	"strings"
	"testing"
)

func TestState_PD_AC076_RecordedStateAndHolds(t *testing.T) {
	for _, rel := range plainReleases {
		state := recordedState(t, rel, "dpkgquery_held.stdout")
		if !state.Held("held-e") || !state.Held("zfs-dkms") {
			t.Errorf("[AC-076] %s: the holds of the recording are not read", rel)
		}
		if state.Held("sec-a") {
			t.Errorf("[AC-076] %s: sec-a is not held", rel)
		}
		ms := state.ByName("ms")
		if len(ms) != 2 {
			t.Errorf("[AC-036] %s: ms has %d instances, want 2", rel, len(ms))
		}
		if v, ok := state.Version("dpkg"); !ok || v == "" {
			t.Errorf("[AC-076] %s: dpkg has no version", rel)
		}
	}
}

func TestState_PD_AC076_HalfConfiguredIsBroken(t *testing.T) {
	for _, rel := range plainReleases {
		rows := mustRecording(t, rel, "dpkgquery_half_rows.stdout")
		state := stateFrom(t, "amd64", rows)
		audit := recorded(t, rel, "audit_half")
		if got := state.Unfinished(); !equalStrings(got, []string{"halfcfg"}) {
			t.Fatalf("[AC-076] %s: unfinished = %v", rel, got)
		}
		wantRefusal(t, stateRefusal(state, PlanOutput{}), PlanRefuseStateBroken)
		r := stateRefusal(state, audit)
		if r == nil || r.Code != PlanRefuseStateBroken {
			t.Errorf("[AC-076] %s: refusal = %v, want R14", rel, r)
		}
	}
}

func TestState_PD_AC076_AuditFailureIsBroken(t *testing.T) {
	state := stateFrom(t, "amd64", "foo\tall\t1\tinstall\tinstalled\n")
	cases := map[string]PlanOutput{
		"audit prints a package":   {Stdout: "The following packages are only half configured:\n foo\n"},
		"audit exits 2":            {ExitCode: 2},
		"audit was cut":            {StderrCut: true},
		"audit was interrupted":    {Interrupted: true},
		"audit timed out":          {TimedOut: true},
		"audit text on stdout cut": {StdoutCut: true},
	}
	for name, out := range cases {
		if r := stateRefusal(state, out); r == nil || r.Code != PlanRefuseStateBroken {
			t.Errorf("[AC-076] %s: refusal = %v, want R14", name, r)
		}
	}
	if r := stateRefusal(state, PlanOutput{}); r != nil {
		t.Errorf("[AC-076] a silent audit and a clean state refused: %v", r)
	}
}

func TestState_PD_AC076_RecordedJunkJournalAudit(t *testing.T) {
	for _, rel := range plainReleases {
		audit := recorded(t, rel, "audit_journal")
		if audit.ExitCode == 0 {
			t.Fatalf("[AC-076] %s: the recording of a junk journal file must exit non-zero", rel)
		}
		state := stateFrom(t, "amd64", "foo\tall\t1\tinstall\tinstalled\n")
		wantRefusal(t, stateRefusal(state, audit), PlanRefuseStateBroken)
	}
}

func TestDpkgJournal_PD_AC076_UnreadableIsBroken(t *testing.T) {
	wantRefusal(t, journalRefusal(true, nil), PlanRefuseStateBroken)
	wantRefusal(t, journalRefusal(false, errors.New("permission denied")), PlanRefuseStateBroken)
	wantRefusal(t, journalRefusal(true, errors.New("x")), PlanRefuseStateBroken)
	if r := journalRefusal(false, nil); r != nil {
		t.Errorf("[AC-076] an empty, readable journal must pass: %v", r)
	}
}

func TestState_PD_AC050_BadRowsRefuseTheWholeRead(t *testing.T) {
	good := "foo\tall\t1\tinstall\tinstalled\n"
	bad := []string{
		"Foo\tall\t1\tinstall\tinstalled\n", "foo\tAll\t1\tinstall\tinstalled\n", "foo\tall\t-1\tinstall\tinstalled\n",
		"foo\tall\t1\tinstall\n", "foo\tall\t1\tinstall\tinstalled\textra\n", "foo\tall\t1\tinstall\tinstalled",
		"foo\tall\t1\tinstall\tinstalled\nfoo\tall\t2\tinstall\tinstalled\n", "foo\tall\t1;x\tinstall\tinstalled\n",
	}
	for _, rows := range bad {
		if _, err := parseDpkgQuery(PlanOutput{Stdout: good + rows}, "amd64"); err == nil {
			t.Errorf("[AC-050] rows %q must refuse the whole read", rows)
		}
	}
	for _, out := range []PlanOutput{{Stdout: good, ExitCode: 1}, {Stdout: good, StdoutCut: true}, {Stdout: good, TimedOut: true}} {
		if _, err := parseDpkgQuery(out, "amd64"); err == nil {
			t.Errorf("[AC-050] output %+v must refuse", out)
		}
	}
	if _, err := parseDpkgQuery(PlanOutput{Stdout: good}, "AMD64"); err == nil {
		t.Error("[AC-050] a bad native architecture must refuse")
	}
	if _, err := parseDpkgQuery(PlanOutput{Stdout: strings.Repeat("a", MaxDpkgQueryBytes+1)}, "amd64"); err == nil {
		t.Error("[AC-050] output over the limit must refuse")
	}
}

func TestState_PD_AC050_RemovedPackageRowsAreSkipped(t *testing.T) {
	state := stateFrom(t, "amd64", "gone\tall\t1\tdeinstall\tconfig-files\nnever\tall\t\tunknown\tnot-installed\nfoo\tall\t1\tinstall\tinstalled\n")
	if state.Has("gone") || state.Has("never") || !state.Has("foo") || len(state.Unfinished()) != 0 {
		t.Errorf("[AC-050] state = %+v", state.Installed())
	}
}

func TestState_PD_AC076_UnusualWantIsUnfinished(t *testing.T) {
	state := stateFrom(t, "amd64", "foo\tall\t1\tdeinstall\tinstalled\nbar\tall\t1\tinstall\tunpacked\n")
	if !equalStrings(state.Unfinished(), []string{"bar", "foo"}) {
		t.Errorf("[AC-076] unfinished = %v, want [bar foo]", state.Unfinished())
	}
}

func TestState_PD_AC050_NativeArchitecture(t *testing.T) {
	if a, err := parseNativeArch(PlanOutput{Stdout: "arm64\n"}); err != nil || a != "arm64" {
		t.Errorf("[AC-050] arch = %q, %v", a, err)
	}
	for _, out := range []PlanOutput{{Stdout: "ARM64\n"}, {Stdout: "\n"}, {Stdout: "amd64\n", ExitCode: 1}, {Stdout: strings.Repeat("a", 65)}} {
		if _, err := parseNativeArch(out); err == nil {
			t.Errorf("[AC-050] %+v must refuse", out)
		}
	}
}

func TestState_PD_AC050_ResolveTokenAndLookup(t *testing.T) {
	state := stateFrom(t, "amd64", "ms\tamd64\t1\tinstall\tinstalled\nms\ti386\t1\tinstall\tinstalled\nall-p\tall\t1\tinstall\tinstalled\n")
	for token, arch := range map[string]string{"ms": "amd64", "ms:i386": "i386", "ms:amd64": "amd64", "all-p": "all"} {
		p, ok := state.ResolveToken(token)
		if !ok || p.Arch != arch {
			t.Errorf("[AC-050] token %s resolves to %+v (ok=%v), want arch %s", token, p, ok, arch)
		}
	}
	if _, ok := state.ResolveToken("ms:arm64"); ok {
		t.Error("[AC-050] a token of an architecture that is not installed must not resolve")
	}
}

func TestExtendedStates_PD_C22_AllPackagesLiveUnderNativeArchitecture(t *testing.T) {
	for _, rel := range plainReleases {
		marks, err := parseExtendedStates(mustRecording(t, rel, "extended_states"), "amd64")
		if err != nil {
			t.Fatalf("[X6] %s: %v", rel, err)
		}
		// auto-f is architecture all and the file stores it under amd64.
		if !marks.IsAuto("auto-f", "all") {
			t.Errorf("[X6] %s: auto-f (all) must read as automatic through the native architecture", rel)
		}
		if marks.IsAuto("sec-a", "all") {
			t.Errorf("[X6] %s: a package without an entry is manual", rel)
		}
	}
}

func TestExtendedStates_PD_AC050_StrictGrammar(t *testing.T) {
	ok := "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"
	if _, err := parseExtendedStates(ok, "amd64"); err != nil {
		t.Fatal(err)
	}
	if _, err := parseExtendedStates("", "amd64"); err != nil {
		t.Errorf("[X6] an empty file is valid: %v", err)
	}
	bad := []string{
		"Package: foo\nArchitecture: amd64\n\n", "Package: foo\nAuto-Installed: 1\n\n", "Package: foo\nArchitecture: amd64\nAuto-Installed: 2\n\n",
		"Package: Foo\nArchitecture: amd64\nAuto-Installed: 1\n\n", "Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n" + ok,
		"Package: foo\nPackage: bar\nArchitecture: amd64\nAuto-Installed: 1\n\n", "garbage\n", "Package: foo\nArchitecture: AMD\nAuto-Installed: 1\n\n",
		strings.Repeat("x", MaxExtendedStatesBytes+1),
	}
	for _, b := range bad {
		if _, err := parseExtendedStates(b, "amd64"); err == nil {
			head := b
			if len(head) > 60 {
				head = head[:60]
			}
			t.Errorf("[X6] %q must be refused", head)
		}
	}
}

func TestExtendedStates_PD_C22_MarksToRestoreAndDifferences(t *testing.T) {
	before, _ := parseExtendedStates("Package: aa\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: bb\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: gone-x\nArchitecture: amd64\nAuto-Installed: 1\n\n", "amd64")
	after, _ := parseExtendedStates("Package: aa\nArchitecture: amd64\nAuto-Installed: 0\n\nPackage: bb\nArchitecture: amd64\nAuto-Installed: 1\n\nPackage: gone-x\nArchitecture: amd64\nAuto-Installed: 1\n\n", "amd64")
	tg := &planTarget{Changes: []PlanChange{
		{Kind: ChangeUpgrade, Token: "aa", Name: "aa", Arch: "all", NewArch: "all", Old: "1", New: "2"},
		{Kind: ChangeUpgrade, Token: "bb", Name: "bb", Arch: "all", NewArch: "all", Old: "1", New: "2"},
	}}
	if got := marksToRestore(before, after, tg); !equalStrings(got, []string{"aa"}) {
		t.Errorf("[X6] marks to restore = %v, want [aa]", got)
	}
	inst := []installedPackage{{Name: "aa", Arch: "all"}, {Name: "bb", Arch: "all"}}
	if got := markDifferences(before, after, inst); !equalStrings(got, []string{"aa"}) {
		t.Errorf("[X6] differences = %v, want [aa]; the entry of a removed package must be ignored", got)
	}
	if got := markDifferences(before, before, inst); len(got) != 0 {
		t.Errorf("[X6] identical files differ: %v", got)
	}
}

func FuzzDpkgQuery_PD_AC050(f *testing.F) {
	f.Add("foo\tall\t1\tinstall\tinstalled\n")
	f.Add("foo\tall\t1\thold\tinstalled\nbar\tamd64\t1:2-3\tinstall\thalf-configured\n")
	f.Add("\t\t\t\t\n")
	f.Fuzz(func(t *testing.T, rows string) {
		state, err := parseDpkgQuery(PlanOutput{Stdout: rows}, "amd64")
		if err != nil {
			return
		}
		for _, p := range state.Installed() {
			if !ValidPackageName(p.Name) || !ValidArch(p.Arch) || !ValidPackageVersion(p.Version) {
				t.Fatalf("[AC-050] accepted %+v", p)
			}
		}
	})
}

func FuzzExtendedStates_PD_AC050(f *testing.F) {
	f.Add("Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n")
	f.Add("Package: foo\nArchitecture: amd64\nAuto-Installed: 0\nExtra: x\n\n")
	f.Fuzz(func(t *testing.T, data string) {
		m, err := parseExtendedStates(data, "amd64")
		if err != nil {
			if _, ok := err.(*Refusal); !ok {
				t.Fatalf("[AC-050] error that is not a refusal: %v", err)
			}
			return
		}
		_ = m.IsAuto("foo", "all")
	})
}
