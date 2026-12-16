package maintenance

import (
	"fmt"
	"strings"
	"testing"
)

const nativeRows = "apt\tamd64\t3.0.4\tinstall\tinstalled\n" +
	"sec-a\tall\t1\tinstall\tinstalled\n" +
	"plain-b\tall\t1\tinstall\tinstalled\n" +
	"both-d\tall\t1\tinstall\tinstalled\n" +
	"ms\tamd64\t1\tinstall\tinstalled\n" +
	"ms\ti386\t1\tinstall\tinstalled\n" +
	"arch-chg\tamd64\t1\tinstall\tinstalled\n" +
	"gone-pkg\tall\t1\tinstall\tinstalled\n" +
	"rm-old\tall\t1\tinstall\tinstalled\n" +
	"dep-user\tall\t1\tinstall\tinstalled\n"

func TestGrammar_PD_AC042_PackageNames(t *testing.T) {
	good := []string{"curl", "g++", "libstdc++6", "python3.13", "foo+", "foo-", "a0", "x" + strings.Repeat("y", 127)}
	bad := []string{"", "a", "-oX=y", "--allow-downgrades", "foo=1.0", "foo/unstable", "foo;id", "../x", "*", "Foo", "foo bar",
		"fooé", "foo:amd64", "x" + strings.Repeat("y", 128), "+foo", ".foo", "foo\n", "foo\x00"}
	for _, s := range good {
		if !ValidPackageName(s) {
			t.Errorf("[AC-042] %q must pass the request grammar", s)
		}
	}
	for _, s := range bad {
		if ValidPackageName(s) {
			t.Errorf("[AC-042] %q must fail the request grammar", s)
		}
	}
}

func TestGrammar_PD_AC042_TokensNeverActAsOptionVersionOrRemoval(t *testing.T) {
	bad := []string{"foo-", "foo:", ":amd64", "foo:AMD64", "foo=1", "foo/x", "-foo", "foo:amd64:i386", "foo bar", "foo:amd 64", "foo:x" + strings.Repeat("y", 16)}
	for _, s := range bad {
		if ValidToken(s) {
			t.Errorf("[AC-042] token %q must be refused", s)
		}
	}
	for _, s := range []string{"foo", "foo:i386", "g++", "foo+", "libc6:arm64", "a-b.c+d:armhf"} {
		if !ValidToken(s) {
			t.Errorf("[AC-042] token %q must pass", s)
		}
	}
}

func FuzzPackageToken_PD_AC042(f *testing.F) {
	for _, s := range []string{"curl", "foo:i386", "-oX=y", "foo-", "g++", "a\x00b", "Foo", "a:b:c", "ms:i386"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidToken(s) {
			if strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") || strings.ContainsAny(s, "= /\t\n\r\x00;*") {
				t.Fatalf("[AC-042] token %q was accepted and could act as an option, version, removal or pattern", s)
			}
			if strings.Count(s, ":") > 1 {
				t.Fatalf("[AC-042] token %q has more than one architecture", s)
			}
		}
		if ValidPackageName(s) && (strings.HasPrefix(s, "-") || strings.ContainsAny(s, "=/: ")) {
			t.Fatalf("[AC-042] name %q was accepted", s)
		}
	})
}

func TestVersionGrammar_PD_AC050_Strict(t *testing.T) {
	good := []string{"1", "2.0", "1:2.41.5-0+deb13u1", "5.3.28+dfsg2-9", "1.0~rc1", "2.36-9+rpt2+deb12u14", "0" + strings.Repeat("1", 127)}
	bad := []string{"", "-1", ".1", "1 2", "1_2", "1;id", "1\n", "1/2", "é1", "1=2", "x" + strings.Repeat("1", 128), "1)", "1(", "1[2]"}
	for _, s := range good {
		if !ValidPackageVersion(s) {
			t.Errorf("[AC-050] version %q must pass", s)
		}
	}
	for _, s := range bad {
		if ValidPackageVersion(s) {
			t.Errorf("[AC-050] version %q must fail", s)
		}
	}
}

func TestSimulation_PD_AC050_RecordedFullPlan(t *testing.T) {
	for _, rel := range plainReleases {
		t.Run(rel, func(t *testing.T) {
			state := recordedState(t, rel, "dpkgquery.stdout")
			_, changes := resolvedF(t, rel, "F_clean", state)
			wantTokens := []string{"gone-pkg", "arch-chg", "auto-f", "both-d", "newdep", "dep-user", "held-e", "ms", "ms:i386",
				"plain-b", "rm-old", "sec-a", "zfs-dkms", "zfsutils-linux"}
			if len(changes) != len(wantTokens) {
				t.Fatalf("[AC-050] %d changes, want %d: %v", len(changes), len(wantTokens), names(changes))
			}
			if !equalStrings(names(changes), wantTokens) {
				t.Errorf("[AC-050] tokens = %v, want %v", names(changes), wantTokens)
			}
			arch := changes[1]
			if arch.Kind != ChangeUpgrade || arch.Arch != "amd64" || arch.NewArch != "all" || arch.Old != "1" || arch.New != "2" {
				t.Errorf("[AC-050][C15] amd64 to all upgrade resolved as %+v", arch)
			}
			if changes[0].Kind != ChangeRemove || changes[4].Kind != ChangeNew {
				t.Errorf("[AC-050] the removal and the new package were resolved as %+v and %+v", changes[0], changes[4])
			}
			ms := changes[8]
			if ms.Token != "ms:i386" || ms.Arch != "i386" || ms.NewArch != "i386" {
				t.Errorf("[AC-050] ms:i386 resolved as %+v", ms)
			}
		})
	}
}

func TestSimulation_PD_AC047_FullPlanWithRemovalIsR12(t *testing.T) {
	for _, rel := range plainReleases {
		state := recordedState(t, rel, "dpkgquery.stdout")
		_, changes := resolvedF(t, rel, "F_clean", state)
		r := wantRefusal(t, checkFullPlan(changes), PlanRefuseRemovalDowngrade)
		if !equalStrings(r.Names, []string{"gone-pkg"}) {
			t.Errorf("[AC-047] %s: R12 names %v, want [gone-pkg]", rel, r.Names)
		}
	}
}

func TestSimulation_PD_AC047_DowngradeInFullPlanIsR12(t *testing.T) {
	state := stateFrom(t, "amd64", "foo\tall\t2\tinstall\tinstalled\n")
	plan, err := parseFullPlan(PlanOutput{Stdout: "Inst foo [2] (1 Debian:stable [all])\nConf foo (1 Debian:stable [all])\n"})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatal(err)
	}
	if changes[0].Kind != ChangeDowngrade {
		t.Fatalf("[AC-047] kind = %v, want a downgrade", changes[0].Kind)
	}
	wantRefusal(t, checkFullPlan(changes), PlanRefuseRemovalDowngrade)
}

func TestSimulation_PD_AC050_ProofOfRecordedOutput(t *testing.T) {
	for _, rel := range plainReleases {
		heldState := recordedState(t, rel, "dpkgquery_held.stdout")
		cleanState := recordedState(t, rel, "dpkgquery.stdout")
		t.Run(rel+"/held and kept back", func(t *testing.T) {
			plan, err := parseFullPlan(recorded(t, rel, "F_held"))
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.proof(heldState, "held-e", "all"); got != proofKeptBack {
				t.Errorf("[AC-075] held-e = %v, want kept back", got)
			}
			if got := plan.proof(heldState, "zfs-dkms", "all"); got != proofKeptBack {
				t.Errorf("[AC-075] zfs-dkms = %v, want kept back", got)
			}
			if got := plan.proof(heldState, "libc6", "amd64"); got != proofCurrent {
				t.Errorf("[AC-075] an unrelated package = %v, want current", got)
			}
		})
		t.Run(rel+"/nothing kept back", func(t *testing.T) {
			plan, err := parseFullPlan(recorded(t, rel, "F_clean"))
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.proof(cleanState, "libc6", "amd64"); got != proofCurrent {
				t.Errorf("[AC-075] with 0 not upgraded, libc6 = %v, want current", got)
			}
		})
		for _, name := range []string{"F_clean_quiet2", "F_held_quiet2", "F_clean_ov30", "F_clean_ov30_quiet2", "F_held_ov30"} {
			// apt 2.6 does not know APT::Output-Version and keeps its classic text.
			want := proofUnknown
			if rel == "bookworm" && strings.HasSuffix(name, "_ov30") {
				want = proofCurrent
			}
			t.Run(rel+"/"+name, func(t *testing.T) {
				plan, err := parseFullPlan(recorded(t, rel, name))
				if err != nil {
					t.Fatal(err)
				}
				if got := plan.proof(cleanState, "libc6", "amd64"); got != want {
					t.Errorf("[AC-075][C17] a host setting hid apt's text, proof = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestSimulation_PD_AC075_ProofTable(t *testing.T) {
	const upgrades = "Inst pa [1] (2 Debian:stable [all])\nConf pa (2 Debian:stable [all])\n"
	cases := []struct {
		name   string
		stdout string
		pkg    string
		arch   string
		want   currencyProof
	}{
		{"zero not upgraded", "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + upgrades, "xx", "all", proofCurrent},
		{"count equals block, not in block", "The following packages have been kept back:\n  k1 k2\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofCurrent},
		{"count equals block, in block", "The following packages have been kept back:\n  k1 k2\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "k2", "all", proofKeptBack},
		{"foreign architecture in block", "The following packages have been kept back:\n  k1:i386\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + upgrades, "k1", "i386", proofKeptBack},
		{"native name does not match the foreign token", "The following packages have been kept back:\n  k1:i386\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" + upgrades, "k1", "amd64", proofCurrent},
		{"no summary line", upgrades, "xx", "all", proofUnknown},
		{"another wording", "Summary:\n  Upgrading: 1, Installing: 0, Removing: 0, Not Upgrading: 0\n" + upgrades, "xx", "all", proofUnknown},
		{"numbers do not match", "The following packages have been kept back:\n  k1\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"not upgraded but no block", "1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"an unreadable name in the block", "The following packages have been kept back:\n  k1 Bad/Name\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"a block although zero not upgraded", "The following packages have been kept back:\n  k1\n1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"two summary lines", "1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n1 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"a name twice in the block", "The following packages have been kept back:\n  k1 k1\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
		{"two blocks", "The following packages have been kept back:\n  k1\nThe following packages have been kept back:\n  k2\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\n" + upgrades, "xx", "all", proofUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := parseFullPlan(PlanOutput{Stdout: tc.stdout})
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := plan.proof(stateForProof(t, plan, tc.pkg, tc.arch), tc.pkg, tc.arch); got != tc.want {
				t.Errorf("[AC-075] proof of %s:%s = %v, want %v", tc.pkg, tc.arch, got, tc.want)
			}
		})
	}
}

func TestSimulation_PD_AC050_ColourAndBannerLinesAreIgnored(t *testing.T) {
	out := "Installing:\n  foo\n\nInstalling dependencies:\n  bar\n\nRemoving:\n  baz\nSummary:\n  Upgrading: 1\nInst foo [1] (2 Debian:stable [all])\n"
	plan, err := parseFullPlan(PlanOutput{Stdout: out})
	if err != nil {
		t.Fatalf("[AC-050] apt 3's other output style must not be read as plan lines: %v", err)
	}
	if len(plan.lines) != 1 {
		t.Errorf("[AC-050] %d plan lines, want 1", len(plan.lines))
	}
}

func TestSimulation_PD_AC050_AcceptedLineForms(t *testing.T) {
	cases := []struct {
		line            string
		token, old, new string
		arch            string
	}{
		{"Inst curl [8.14.1-2] (8.14.1-3 Debian-Security:13/stable-security [amd64])", "curl", "8.14.1-2", "8.14.1-3", "amd64"},
		{"Inst uuid-runtime [2.41.5-0+deb13u1] (2.41.5-0+deb13u2 Debian:13.8/stable, Debian-Security:13/stable-security [amd64])", "uuid-runtime", "2.41.5-0+deb13u1", "2.41.5-0+deb13u2", "amd64"},
		{"Inst foo (1.0 Debian:stable [all])", "foo", "", "1.0", "all"},
		{"Inst foo [1.0] (2.0 Evil) label (with parens) [amd64])", "foo", "1.0", "2.0", "amd64"},
		{"Inst foo [1.0] (2.0 Evil [all] label ) [x] [amd64])", "foo", "1.0", "2.0", "amd64"},
		{"Inst foo [1.0] (2.0 unknown [arm64]) [bar:amd64 on baz:i386] [baz:i386 ]", "foo", "1.0", "2.0", "arm64"},
		{"Inst ms:i386 [1] (2 Debian:13.8/stable [i386])", "ms:i386", "1", "2", "i386"},
		{"Inst foo [1.0] (2.0 [all])", "foo", "1.0", "2.0", "all"},
	}
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			sl, kind, err := parsePlanLine(tc.line)
			if tc.token == "" {
				if err == nil {
					t.Fatalf("[AC-050] %q must be refused: an origin group is part of the form", tc.line)
				}
				return
			}
			if err != nil {
				t.Fatalf("[AC-050] %q must parse: %v", tc.line, err)
			}
			if kind != "Inst" || sl.token != tc.token || sl.old != tc.old || sl.new != tc.new || sl.newArch != tc.arch {
				t.Errorf("[AC-050] parsed %+v, want token %s old %s new %s arch %s", sl, tc.token, tc.old, tc.new, tc.arch)
			}
		})
	}
}

func TestSimulation_PD_AC050_RefusedLineForms(t *testing.T) {
	bad := []string{
		"Inst", "Inst foo", "Inst foo [1.0]", "Inst foo [1.0] 2.0", "Inst foo [1.0] (2.0)", "Inst foo [1.0] (2.0 Debian)",
		"Inst foo [1.0] (2.0 Debian [AMD64])", "Inst foo [1.0] (2.0 Debian [amd64]", "Inst foo [1.0] (2.0 Debian [amd64]) tail",
		"Inst foo [1.0] (2.0 Debian [amd64]) [a [b]]", "Inst foo [1.0] (2.0 Debian [amd64]) [é]",
		"Inst foo- [1.0] (2.0 Debian [all])", "Inst Foo [1.0] (2.0 Debian [all])", "Inst foo=2.0 [1.0] (2.0 Debian [all])",
		"Inst foo [-1] (2.0 Debian [all])", "Inst foo [1.0] (2;0 Debian [all])", "Inst foo [1.0] (2.0 Debian [amd64 x])",
		"Inst foo  [1.0] (2.0 Debian [all])", "Inst foo [] (2.0 Debian [all])", "Inst foo [1.0](2.0 Debian [all])",
		"Remv", "Remv foo extra", "Remv foo- [1]", "Remv foo [1] tail", "Purg foo [1]", "Purg foo",
		"Conf foo [1.0] (2.0 Debian [all])", "Conf", "Conf foo",
	}
	for _, line := range bad {
		out := PlanOutput{Stdout: line + "\n"}
		if _, err := parseFullPlan(out); err == nil {
			t.Errorf("[AC-050] the line %q must refuse the plan", line)
		} else {
			wantRefusal(t, err, PlanRefusePlanUnverified)
		}
	}
}

func TestSimulation_PD_AC050_StructuralRefusals(t *testing.T) {
	const inst = "Inst pa [1] (2 Debian:stable [all])\n"
	cases := []struct {
		name string
		out  PlanOutput
		code string
	}{
		{"duplicate Inst", PlanOutput{Stdout: inst + inst}, PlanRefusePlanUnverified},
		{"Conf without Inst", PlanOutput{Stdout: "Conf pa (2 Debian:stable [all])\n"}, PlanRefusePlanUnverified},
		{"Conf with another version", PlanOutput{Stdout: inst + "Conf pa (3 Debian:stable [all])\n"}, PlanRefusePlanUnverified},
		{"cut stdout", PlanOutput{Stdout: inst, StdoutCut: true}, PlanRefusePlanUnverified},
		{"timeout", PlanOutput{Stdout: inst, TimedOut: true}, PlanRefusePlanUnverified},
		{"interrupted", PlanOutput{Stdout: inst, Interrupted: true}, PlanRefusePlanUnverified},
		{"exit 100 without text", PlanOutput{Stdout: inst, ExitCode: 100}, PlanRefusePlanUnverified},
		{"exit 100 with unmet dependencies", PlanOutput{ExitCode: 100, Stderr: "E: Unmet dependencies. Try 'apt --fix-broken install' with no packages.\n"}, PlanRefuseStateBroken},
		{"exit 100 with the apt 3 spelling", PlanOutput{ExitCode: 100, Stderr: "Error: Unmet dependencies. Try 'apt --fix-broken install'\n"}, PlanRefuseStateBroken},
		{"unmet text but exit 0 is no refusal of this kind", PlanOutput{Stdout: inst, Stderr: "E: Unmet dependencies\n"}, ""},
		{"packages not fully installed", PlanOutput{Stdout: "1 not fully installed or removed.\n" + inst}, PlanRefuseStateBroken},
		{"line longer than the limit", PlanOutput{Stdout: "Inst pa [1] (2 " + strings.Repeat("x", maxPlanLine) + " [all])\n"}, PlanRefusePlanUnverified},
		{"stdout larger than the limit", PlanOutput{Stdout: strings.Repeat("\n", MaxSimulationBytes+1)}, PlanRefusePlanUnverified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseFullPlan(tc.out)
			if tc.code == "" {
				if err != nil {
					t.Fatalf("[AC-050] unexpected refusal: %v", err)
				}
				return
			}
			wantRefusal(t, err, tc.code)
		})
	}
}

func TestSimulation_PD_AC050_TooManyLinesRefuse(t *testing.T) {
	var b strings.Builder
	for i := 0; i <= MaxPlanChanges; i++ {
		fmt.Fprintf(&b, "Inst p%d [1] (2 D [all])\n", i)
	}
	if _, err := parseFullPlan(PlanOutput{Stdout: b.String()}); err == nil {
		t.Fatalf("[AC-050] %d plan lines must be refused", MaxPlanChanges+1)
	}
}

func TestSimulation_PD_C24_RecordedUnmetDependency(t *testing.T) {
	for _, rel := range plainReleases {
		for _, name := range []string{"F_unmet", "F_unmet_ov30"} {
			_, err := parseFullPlan(recorded(t, rel, name))
			wantRefusal(t, err, PlanRefuseStateBroken)
		}
		_, err := parseFullPlan(recorded(t, rel, "F_half"))
		wantRefusal(t, err, PlanRefuseStateBroken)
	}
}

func TestSimulation_PD_AC050_UnknownNameOfProofIsR16(t *testing.T) {
	for _, rel := range plainReleases {
		_, err := parseProofPlan(recorded(t, rel, "P_unknown"))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	}
}

func TestResolve_PD_AC050_DoubtRefuses(t *testing.T) {
	state := stateFrom(t, "amd64", nativeRows)
	cases := []struct {
		name string
		out  string
	}{
		{"old version differs from dpkg", "Inst sec-a [9] (2 D [all])\n"},
		{"upgrade of a package that is not installed", "Inst nothere [1] (2 D [all])\n"},
		{"new package that is installed", "Inst sec-a (2 D [all])\n"},
		{"change of architecture to another real one", "Inst ms [1] (2 D [i386])\n"},
		{"same version", "Inst sec-a [1] (1 D [all])\n"},
		{"foreign instance that is not installed", "Inst sec-a:i386 [1] (2 D [i386])\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := parseFullPlan(PlanOutput{Stdout: tc.out})
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, err = plan.Resolve(state, testCompare)
			wantRefusal(t, err, PlanRefusePlanUnverified)
		})
	}
}

func TestResolve_PD_AC029_ArchitectureChangeToAllIsAnUpgrade(t *testing.T) {
	state := stateFrom(t, "amd64", "amd64only\tamd64\t1\tinstall\tinstalled\nwasall\tall\t1\tinstall\tinstalled\n")
	plan, err := parseFullPlan(PlanOutput{Stdout: "Inst amd64only [1] (2 D [all])\nInst wasall [1] (2 D [amd64])\n"})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatalf("[AC-029][C15] a change to or from all must resolve: %v", err)
	}
	if changes[0].Arch != "amd64" || changes[0].NewArch != "all" || changes[1].Arch != "all" || changes[1].NewArch != "amd64" {
		t.Errorf("[AC-029] changes = %+v", changes)
	}
}

func TestResolve_PD_AC050_VersionOrderUsesInjectedComparison(t *testing.T) {
	state := stateFrom(t, "amd64", "libc6\tamd64\t2.36-9+rpt2+deb12u14\tinstall\tinstalled\n")
	plan, _ := parseFullPlan(PlanOutput{Stdout: "Inst libc6 [2.36-9+rpt2+deb12u14] (2.36-9+deb12u15 D [amd64])\n"})
	changes, err := plan.Resolve(state, testCompare)
	if err != nil {
		t.Fatal(err)
	}
	if changes[0].Kind != ChangeDowngrade {
		t.Errorf("[AC-047] +d sorts below +r, the plan line is a downgrade; got kind %v", changes[0].Kind)
	}
}

func FuzzSimulationLine_PD_AC050(f *testing.F) {
	seeds := []string{
		"Inst pa [1] (2 Debian:stable [all])", "Inst pa (2 Debian:stable [all])", "Remv pa [1]", "Conf pa (2 Debian:stable [all])",
		"Inst pa [1] (2 Evil) [x] [all])", "Inst pa [1] (2 x [amd64]) [b on c] [c ]", "Inst pa:i386 [1] (2 x [i386])", "Purg pa",
		"Inst uuid-runtime [2.41.5-0+deb13u1] (2.41.5-0+deb13u2 Debian:13.8/stable, Debian-Security:13/stable-security [amd64])",
		"Inst pa [1] (2 \x00 [all])", "Inst pa [1] (2 é [all])", "Inst -pa [1] (2 x [all])",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		out := PlanOutput{Stdout: line + "\n"}
		plan, err := parseFullPlan(out)
		if err != nil {
			if _, ok := err.(*Refusal); !ok {
				t.Fatalf("[AC-050] an error that is not a refusal: %v", err)
			}
			return
		}
		for _, l := range plan.lines {
			if !ValidToken(l.token) || l.name == "" {
				t.Fatalf("[AC-050] accepted token %q", l.token)
			}
			if l.new != "" && !ValidPackageVersion(l.new) || l.old != "" && !ValidPackageVersion(l.old) {
				t.Fatalf("[AC-050] accepted versions %q %q", l.old, l.new)
			}
			if !l.remove && !ValidArch(l.newArch) {
				t.Fatalf("[AC-050] accepted architecture %q", l.newArch)
			}
		}
	})
}

func FuzzSimulationOutput_PD_AC050(f *testing.F) {
	f.Add("The following packages have been kept back:\n  a b\n1 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.\nInst c [1] (2 D [all])\nConf c (2 D [all])\n")
	f.Add("\n\n  \n1 not fully installed or removed.\n")
	f.Add("Inst pa [1] (2 D [all])\r\nConf pa (2 D [all])\r\n")
	f.Fuzz(func(t *testing.T, text string) {
		plan, err := parseFullPlan(PlanOutput{Stdout: text})
		if err != nil {
			return
		}
		// A parsed plan must answer every proof query without panicking, and an
		// answer of "current" needs a summary that says so.
		for _, pkg := range []string{"pa", "pb", "zzz"} {
			if plan.proof(stateForProof(t, plan, pkg, "amd64"), pkg, "amd64") == proofCurrent && plan.summary == nil {
				t.Fatalf("[AC-075] proof of current without a summary line")
			}
		}
	})
}

func TestTarget_PD_AC045_ProofMustEqualTarget(t *testing.T) {
	for _, rel := range plainReleases {
		state := recordedState(t, rel, "dpkgquery.stdout")
		_, f := resolvedF(t, rel, "F_clean", state)
		pick := func(tokens ...string) *planTarget {
			tg := &planTarget{}
			for _, c := range f {
				if hasString(tokens, c.Token) {
					tg.Changes = append(tg.Changes, c)
				}
			}
			return tg
		}
		resolveP := func(name string) []PlanChange {
			p, err := parseProofPlan(recorded(t, rel, name))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			c, err := p.Resolve(state, testCompare)
			if err != nil {
				t.Fatalf("%s resolve: %v", name, err)
			}
			return c
		}
		t.Run(rel+"/equal", func(t *testing.T) {
			if err := compareProof(pick("sec-a", "plain-b"), resolveP("P_sec_plain")); err != nil {
				t.Errorf("[AC-045] P equals T but was refused: %v", err)
			}
		})
		t.Run(rel+"/equal with a change of architecture", func(t *testing.T) {
			if err := compareProof(pick("arch-chg"), resolveP("P_arch_chg")); err != nil {
				t.Errorf("[AC-029] amd64 to all, P equals T, refused: %v", err)
			}
		})
		t.Run(rel+"/needs a new package", func(t *testing.T) {
			r := wantRefusal(t, compareProof(pick("dep-user"), resolveP("P_dep_user")), PlanRefuseNeedsOthers)
			if !equalStrings(r.Names, []string{"newdep"}) {
				t.Errorf("[AC-045] R11 names %v, want [newdep]", r.Names)
			}
		})
		t.Run(rel+"/one instance of a Multi-Arch same pair", func(t *testing.T) {
			r := wantRefusal(t, compareProof(pick("ms:i386"), resolveP("P_ms_i386_only")), PlanRefuseNeedsOthers)
			if !equalStrings(r.Names, []string{"ms"}) {
				t.Errorf("[AC-046] R11 names %v, want [ms]", r.Names)
			}
		})
		t.Run(rel+"/both instances", func(t *testing.T) {
			if err := compareProof(pick("ms", "ms:i386"), resolveP("P_ms_both")); err != nil {
				t.Errorf("[AC-046] ticking both must succeed: %v", err)
			}
		})
		t.Run(rel+"/removal", func(t *testing.T) {
			r := wantRefusal(t, compareProof(pick("rm-old"), resolveP("P_rm_old")), PlanRefuseRemovalDowngrade)
			if !equalStrings(r.Names, []string{"gone-pkg"}) {
				t.Errorf("[AC-047] R12 names %v, want [gone-pkg]", r.Names)
			}
		})
		t.Run(rel+"/a member of T missing from P", func(t *testing.T) {
			wantRefusal(t, compareProof(pick("sec-a", "plain-b", "both-d"), resolveP("P_sec_plain")), PlanRefusePlanUnverified)
		})
	}
}

func TestTarget_PD_AC045_ProofWithAnotherVersionIsR16(t *testing.T) {
	tg := &planTarget{Changes: []PlanChange{{Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "1", New: "2", NewArch: "all"}}}
	for name, p := range map[string]PlanChange{
		"another new version": {Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "1", New: "3", NewArch: "all"},
		"another old version": {Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "0", New: "2", NewArch: "all"},
		"another new arch":    {Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "1", New: "2", NewArch: "amd64"},
	} {
		err := compareProof(tg, []PlanChange{p})
		if code := RefusalCode(err); code != PlanRefuseNeedsOthers && code != PlanRefusePlanUnverified {
			t.Errorf("[AC-045] %s: code %q, want a refusal", name, code)
		}
	}
	if err := compareProof(tg, []PlanChange{{Kind: ChangeUpgrade, Token: "pa:all", Name: "pa", Arch: "all", Old: "1", New: "2", NewArch: "all"}}); err != nil {
		t.Errorf("[AC-045] another spelling of the same token must not matter: %v", err)
	}
}

func TestTarget_PD_AC047_SimulatedDowngradeInProofIsR12(t *testing.T) {
	tg := &planTarget{Changes: []PlanChange{{Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "1", New: "2", NewArch: "all"}}}
	p := []PlanChange{tg.Changes[0], {Kind: ChangeDowngrade, Token: "pb", Name: "pb", Arch: "all", Old: "2", New: "1", NewArch: "all"}}
	wantRefusal(t, compareProof(tg, p), PlanRefuseRemovalDowngrade)
}

func TestVerify_PD_AC049_DifferenceMustEqualTarget(t *testing.T) {
	before := stateFrom(t, "amd64", "pa\tall\t1\tinstall\tinstalled\npb\tamd64\t1\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\n")
	tg := &planTarget{Changes: []PlanChange{
		{Kind: ChangeUpgrade, Token: "pa", Name: "pa", Arch: "all", Old: "1", New: "2", NewArch: "all"},
		{Kind: ChangeUpgrade, Token: "pb", Name: "pb", Arch: "amd64", Old: "1", New: "2", NewArch: "all"},
	}}
	cases := []struct {
		name string
		rows string
		want []string
	}{
		{"exactly the target, with b moving to all", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\n", nil},
		{"a package outside the target changed", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t2\thold\tinstalled\n", []string{"pc"}},
		{"a target package is still old", "pa\tall\t1\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\n", []string{"pa"}},
		{"a target package has another version", "pa\tall\t3\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\n", []string{"pa"}},
		{"a package disappeared", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\n", []string{"pc"}},
		{"a package appeared", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\npd\tall\t1\tinstall\tinstalled\n", []string{"pd"}},
		{"a hold was released", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\tinstall\tinstalled\n", []string{"pc"}},
		{"b did not take its new architecture", "pa\tall\t2\tinstall\tinstalled\npb\tamd64\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\n", []string{"pb"}},
		{"a package is half configured", "pa\tall\t2\tinstall\tinstalled\npb\tall\t2\tinstall\tinstalled\npc\tall\t1\thold\tinstalled\npx\tall\t1\tinstall\thalf-configured\n", []string{"px"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := verifyInstalled(before, stateFrom(t, "amd64", tc.rows), tg)
			if !equalStrings(got, tc.want) {
				t.Errorf("[AC-049] differences = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSelection_PD_AC044_EarlyRefusals(t *testing.T) {
	state := stateFrom(t, "amd64", nativeRows+
		"held-e\tall\t1\thold\tinstalled\nlinux-image-6.12\tamd64\t1\tinstall\tinstalled\nproxmox-kernel-7.0\tall\t1\tinstall\tinstalled\n")
	cases := []struct {
		name  string
		names []string
		code  string
		list  []string
	}{
		{"unknown name beside a good one", []string{"sec-a", "nothere"}, PlanRefuseNotUpgradable, []string{"nothere"}},
		{"held", []string{"sec-a", "held-e"}, PlanRefuseHeldOrKernelGPU, []string{"held-e"}},
		{"kernel class", []string{"linux-image-6.12"}, PlanRefuseHeldOrKernelGPU, []string{"linux-image-6.12"}},
		{"kernel family", []string{"sec-a", "proxmox-kernel-7.0"}, PlanRefuseIncompleteFamily, []string{"proxmox-kernel-7.0"}},
		{"empty", nil, PlanRefuseInvalidSelection, nil},
		{"duplicate", []string{"sec-a", "sec-a"}, PlanRefuseInvalidSelection, nil},
		{"invalid", []string{"Sec-A"}, PlanRefuseInvalidSelection, nil},
		{"option", []string{"--allow-downgrades"}, PlanRefuseInvalidSelection, nil},
		{"version", []string{"sec-a=1"}, PlanRefuseInvalidSelection, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := wantRefusal(t, checkSelectionEarly(state, testClass, tc.names), tc.code)
			if tc.list != nil && !equalStrings(r.Names, tc.list) {
				t.Errorf("[AC-044] names %v, want %v", r.Names, tc.list)
			}
		})
	}
	if err := checkSelectionEarly(state, testClass, []string{"sec-a", "plain-b"}); err != nil {
		t.Errorf("[AC-044] a good selection was refused: %v", err)
	}
	many := make([]string, MaxSelectedNames+1)
	for i := range many {
		many[i] = fmt.Sprintf("p%d", i+10)
	}
	wantRefusal(t, checkSelectionEarly(state, testClass, many), PlanRefuseInvalidSelection)
}

func TestSelection_PD_AC044_NotUpgradableIsJudgedAgainstF(t *testing.T) {
	for _, rel := range plainReleases {
		state := recordedState(t, rel, "dpkgquery.stdout")
		plan, changes := resolvedFWithoutRemoval(t, rel, state)
		in := newTargetInput(plan, changes, state)
		// zz-user is installed and has no change in F.
		r := wantRefusal(t, func() error { _, err := selectedTarget(in, []string{"plain-b", "zz-user"}); return err }(), PlanRefuseNotUpgradable)
		if !equalStrings(r.Names, []string{"zz-user"}) {
			t.Errorf("[AC-044] R9 names %v, want [zz-user]", r.Names)
		}
		// gone-pkg is installed and has no change in this F.
		wantRefusal(t, func() error { _, err := selectedTarget(in, []string{"gone-pkg"}); return err }(), PlanRefuseNotUpgradable)
		// With the removal back in, F removes a package and every selection ends in R12 (S8-01).
		full, fullChanges := resolvedF(t, rel, "F_clean", state)
		wantRefusal(t, func() error { _, err := selectedTarget(newTargetInput(full, fullChanges, state), []string{"plain-b"}); return err }(), PlanRefuseRemovalDowngrade)
	}
}

func TestSelection_PD_AC036_NameCoversEveryInstance(t *testing.T) {
	for _, rel := range plainReleases {
		state := recordedState(t, rel, "dpkgquery.stdout")
		plan, changes := resolvedFWithoutRemoval(t, rel, state)
		tg, err := selectedTarget(newTargetInput(plan, changes, state), []string{"ms"})
		if err != nil {
			t.Fatalf("[AC-036] %v", err)
		}
		if !equalStrings(tg.Tokens(), []string{"ms", "ms:i386"}) {
			t.Errorf("[AC-036] ticked name ms gives tokens %v, want both instances", tg.Tokens())
		}
	}
}

func TestSelection_PD_AC042_UnknownNameNeverBecomesAToken(t *testing.T) {
	state := stateFrom(t, "amd64", nativeRows)
	plan, _ := parseFullPlan(PlanOutput{Stdout: "Inst sec-a [1] (2 D [all])\nConf sec-a (2 D [all])\n"})
	changes, _ := plan.Resolve(state, testCompare)
	for _, name := range []string{"foo+", "foo-", "python3.13", "sec-a-", "sec-a+"} {
		_, err := selectedTarget(newTargetInput(plan, changes, state), []string{name})
		wantRefusal(t, err, PlanRefuseNotUpgradable)
	}
}
