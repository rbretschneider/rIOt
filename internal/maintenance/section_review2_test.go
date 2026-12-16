package maintenance

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tests for the second security review of slice 8 (S8-13 to S8-21).

const secListFile = "/var/lib/apt/lists/_srv_sec_._Packages.lz4"

// secSecurityWorld scripts a host with one installed package foo (version 1) and
// one security archive whose list offers nothing higher. aptVersion, if not empty,
// is the installed version of apt.
func secSecurityWorld(t *testing.T, aptVersion string) (*scriptHost, SectionConfig) {
	t.Helper()
	h, cfg := secWorld(t)
	rows := "foo\tamd64\t1\tinstall\tinstalled\n"
	if aptVersion != "" {
		rows += "apt\tamd64\t" + aptVersion + "\tinstall\tinstalled\n"
	}
	prev := h.fallback
	h.fallback = func(key string) (PlanOutput, bool) {
		if key == argvJoin(stateQueryCommand()) {
			return PlanOutput{Stdout: rows}, true
		}
		return prev(key)
	}
	h.set(fullPlanCommand(), PlanOutput{Stdout: "0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n"})
	h.set(indexTargetsCommand(), PlanOutput{Stdout: "Filename: " + secListFile + "\nCodename: trixie-security\nLabel: Debian-Security\nOrigin: Debian\nSuite: stable-security\n" +
		"Site: http://deb.debian.org/debian-security\nCreated-By: Packages\n\n"})
	cat, err := catFileCommand(secListFile)
	if err != nil {
		t.Fatal(err)
	}
	h.set(cat, PlanOutput{Stdout: "Package: foo\nVersion: 1\nArchitecture: amd64\n\n"})
	return h, cfg
}

func secLists(t *testing.T, h *scriptHost, cfg SectionConfig) (*Section, *SecurityLists) {
	t.Helper()
	ctx := context.Background()
	s, err := OpenSection(ctx, h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := s.ReadState(ctx)
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	fp, err := s.PlanFull(ctx, cs)
	if err != nil {
		t.Fatalf("PlanFull: %v", err)
	}
	sl, err := s.ReadSecurityLists(ctx, fp)
	if err != nil {
		t.Fatalf("ReadSecurityLists: %v", err)
	}
	return s, sl
}

// Covers AC-034 (S8-13)
func TestSection_PD_AC034_OnlyASecurityTargetCanProveNone(t *testing.T) {
	ctx := context.Background()
	h, cfg := secSecurityWorld(t, "")
	s, sl := secLists(t, h, cfg)
	defer s.Close()
	tg, err := s.TargetSecurity(ctx, sl)
	if err != nil {
		t.Fatalf("TargetSecurity: %v", err)
	}
	if !tg.Empty() || !tg.LeftOut().NoneAvailableProven() {
		t.Errorf("[AC-034][S8-13] a read, empty security target must prove none: empty %v, summary %+v", tg.Empty(), tg.LeftOut())
	}
	var none *Target
	for name, sum := range map[string]LeftOutSummary{
		"zero summary": {}, "nil target": none.LeftOut(), "empty target": (&Target{}).LeftOut(),
		"dropped list": {ListsDropped: true, made: true}, "left out": {Items: []LeftOut{{}}, made: true},
	} {
		if sum.NoneAvailableProven() {
			t.Errorf("[AC-034][S8-13] %s proves that no security update is available", name)
		}
	}
}

// Covers AC-034 (S8-13)
func TestSection_PD_AC034_ASelectedTargetProvesNothingAboutSecurity(t *testing.T) {
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	defer s.Close()
	if tg.LeftOut().NoneAvailableProven() {
		t.Errorf("[AC-034][S8-13] a Patch selected target says that no security update is available")
	}
}

// Covers AC-080 (S8-14)
func TestSection_PD_AC080_ALockedCommandNeedsThreeDescriptors(t *testing.T) {
	h, cfg := secWorld(t)
	h.locks = &fakeLocks{t: t, short: true}
	s, err := OpenSection(context.Background(), h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.ReadState(context.Background())
	wantRefusal(t, err, PlanRefusePlanUnverified)
	if len(h.ran) != 0 {
		t.Errorf("[AC-080][S8-14] commands ran with too few lock descriptors: %v", h.ran)
	}
}

// Covers AC-080 (S8-14)
func TestSection_PD_AC080_NoOtherHostIsDeclaredInTheModule(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "web", ".claude":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(fset, p, nil, 0)
		if perr != nil {
			return nil
		}
		for _, decl := range f.Decls {
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Recv != nil && fd.Name.Name == "TakeLocks" {
				found = append(found, filepath.ToSlash(p))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		filepath.ToSlash(filepath.Join(root, "internal", "maintenance", "section_linux.go")): true,
		filepath.ToSlash(filepath.Join(root, "internal", "maintenance", "section_other.go")): true,
	}
	for _, p := range found {
		if !want[p] {
			t.Errorf("[AC-080][S8-14] %s declares a host of its own; only LinuxHost may", p)
		}
		delete(want, p)
	}
	if len(want) != 0 {
		t.Errorf("[AC-080][S8-14] the scan did not find LinuxHost in %v", want)
	}
}

// Covers AC-080 (S8-15)
func TestSection_PD_AC080_EarlyCheckReadsTheJournalFirst(t *testing.T) {
	h, cfg := secWorld(t)
	h.journal = true
	err := EarlyCheck(context.Background(), h, cfg, nil)
	wantRefusal(t, err, PlanRefuseStateBroken)
	if len(h.ran) != 0 {
		t.Errorf("[AC-080][S8-15] the journal was not read first: %v ran before the refusal", h.ran)
	}
}

// Covers AC-080 (S8-15)
func TestSection_PD_AC080_EarlyCheckLeavesR14ToTheLockedStepWhileTheLockIsBusy(t *testing.T) {
	h, cfg := secWorld(t)
	h.journal = true
	h.lockBusy = true
	if err := EarlyCheck(context.Background(), h, cfg, nil); err != nil {
		t.Errorf("[AC-080][S8-15] a busy package lock must not be reported as a broken state: %v", err)
	}
	// A name that cannot be selected is still refused while the lock is busy.
	if err := EarlyCheck(context.Background(), h, cfg, []string{"no-such-package"}); RefusalCode(err) != PlanRefuseNotUpgradable {
		t.Errorf("[AC-080][S8-15] a bad name while the lock is busy: %v, want R9", err)
	}
}

// Covers AC-049 (S8-16)
func TestSection_PD_AC049_FingerprintIsTakenBeforeTheDirectoryCheck(t *testing.T) {
	h, cfg := secWorld(t)
	s, err := OpenSection(context.Background(), h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.ReadState(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.fpCalls != 1 || h.ranAtFirstFP != 0 {
		t.Errorf("[AC-049][S8-16] the fingerprint was taken after %d commands (%d calls), want before the first", h.ranAtFirstFP, h.fpCalls)
	}
}

// Covers AC-049 (S8-16)
func TestSection_PD_AC049_FingerprintCoversTheAptConfiguration(t *testing.T) {
	root := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("etc/apt/sources.list", "deb http://example.invalid/debian stable main\n")
	write("etc/apt/apt.conf.d/10keep", "APT::Install-Recommends \"0\";\n")
	base, err := configFingerprintAt(root)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := configFingerprintAt(root); again != base {
		t.Fatalf("[AC-049][S8-16] the fingerprint is not stable")
	}
	for name, change := range map[string]func(){
		"a new apt.conf.d file":   func() { write("etc/apt/apt.conf.d/99new", "Dir::Cache::archives \"/srv/a\";\n") },
		"a changed apt.conf.d":    func() { write("etc/apt/apt.conf.d/10keep", "APT::Install-Recommends \"1\"; // longer\n") },
		"an apt.conf":             func() { write("etc/apt/apt.conf", "Dir::State::lists \"/srv/l\";\n") },
		"a new preferences file":  func() { write("etc/apt/preferences", "Package: *\nPin: release a=x\nPin-Priority: 1\n") },
		"a new sources.list.d":    func() { write("etc/apt/sources.list.d/x.list", "deb http://example.invalid/x stable main\n") },
		"a new preferences.d pin": func() { write("etc/apt/preferences.d/x", "Package: *\nPin: release a=x\nPin-Priority: 1\n") },
	} {
		before, _ := configFingerprintAt(root)
		change()
		after, err := configFingerprintAt(root)
		if err != nil {
			t.Fatal(err)
		}
		if after == before {
			t.Errorf("[AC-049][S8-16] %s did not change the fingerprint", name)
		}
	}
}

// Covers AC-049 (S8-17)
func TestSection_PD_AC049_AFailedInstallIsNeverVerified(t *testing.T) {
	ctx := context.Background()
	for name, mode := range map[string]string{"exit 100": "exit", "never started": "error"} {
		t.Run(name, func(t *testing.T) {
			h, cfg := secWorld(t)
			s, tg := runToTarget(t, h, cfg)
			defer s.Close()
			c, err := s.Prove(ctx, tg)
			if err != nil {
				t.Fatal(err)
			}
			d, err := s.Download(ctx, c)
			if err != nil {
				t.Fatal(err)
			}
			inst := installOf(t, "foo")
			after := "foo\tamd64\t2\tinstall\tinstalled\n"
			h.fallback = func(key string) (PlanOutput, bool) {
				switch key {
				case argvJoin(stateQueryCommand()):
					return PlanOutput{Stdout: after}, true
				case argvJoin(inst):
					if mode == "exit" {
						return PlanOutput{ExitCode: 100}, true
					}
				}
				return PlanOutput{}, false
			}
			a, err := s.Install(ctx, d)
			if err != nil {
				t.Fatalf("Install: %v", err)
			}
			if a.Started != (mode == "exit") {
				t.Errorf("[AC-049][S8-17] Started = %v for %s", a.Started, name)
			}
			// The versions match, the audit and the check pass: only the command failed.
			v, err := s.Verify(ctx, a)
			var diff *InstallDifference
			if v != nil || !errors.As(err, &diff) || !strings.Contains(diff.Detail, "install command did not succeed") {
				t.Errorf("[AC-049][S8-17] Verify after %s = %v, %v; want an InstallDifference", name, v, err)
			}
		})
	}
}

// Covers AC-070 (S8-18)
func TestSection_PD_AC070_EveryStepAfterTheInstallHasOneDeadline(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	s, tg := runToTarget(t, h, cfg)
	defer s.Close()
	c, _ := s.Prove(ctx, tg)
	d, _ := s.Download(ctx, c)
	a, err := s.Install(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	// Every command now takes as long as its limit allows.
	h.advance = true
	start := h.now
	_, verr := s.Verify(ctx, a)
	if used := h.now.Sub(start); used > limitState+limitCheck {
		t.Errorf("[AC-070][S8-18] Verify used %s, the budget of steps 12 and 13 is %s", used, limitState+limitCheck)
	}
	if verr == nil {
		t.Errorf("[AC-070][S8-18] Verify went on although every command used its whole limit")
	}
	start = h.now
	_, _ = s.RestoreMarks(ctx, a)
	if used := h.now.Sub(start); used > limitMarks {
		t.Errorf("[AC-070][S8-18] RestoreMarks used %s, the budget of step 14 is %s", used, limitMarks)
	}
}

// Covers AC-070 (S8-18)
func TestSection_PD_AC070_WithinCapsTheLimitByTheStep(t *testing.T) {
	h, cfg := secWorld(t)
	s := &Section{cfg: cfg, host: h}
	got, err := s.within(h.now.Add(10*time.Second), quick(limitState))
	if err != nil || got.Timeout != 10*time.Second {
		t.Errorf("[AC-070][S8-18] limit %s, %v; want 10s", got.Timeout, err)
	}
	if got, err = s.within(h.now.Add(time.Hour), quick(limitState)); err != nil || got.Timeout != limitState {
		t.Errorf("[AC-070][S8-18] a far deadline changed the limit to %s, %v", got.Timeout, err)
	}
	if _, err = s.within(h.now, quick(limitState)); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-070][S8-18] a step with no time left: %v, want R16", err)
	}
}

// Covers AC-034 (S8-20)
func TestSources_PD_AC034_RealSitesNameTheirHost(t *testing.T) {
	for site, want := range map[string]string{
		"http://deb.debian.org/debian-security":      "deb.debian.org",
		"https://security.debian.org/debian-security": "security.debian.org",
		"http://deb.debian.org/debian":               "deb.debian.org",
		"http://user@evil.example/x@good.example":    "evil.example",
		"https://mirror.example:8443/debian/":        "mirror.example:8443",
	} {
		if got := sourceLabel(site); got != want {
			t.Errorf("[AC-034][S8-20] sourceLabel(%q) = %q, want %q", site, got, want)
		}
	}
}

// Covers AC-034 (S8-21)
func TestSection_PD_AC034_SecurityListsGiveTheKeySentence(t *testing.T) {
	for _, tc := range []struct{ apt, want string }{
		{"2.6.2", KeyTextNotKnown},
		{"3.0.4", KeyTextNotNamed},
	} {
		h, cfg := secSecurityWorld(t, tc.apt)
		s, sl := secLists(t, h, cfg)
		if got := sl.KeySentence(); got != tc.want {
			t.Errorf("[AC-034][S8-21] apt %s: key sentence %q, want %q", tc.apt, got, tc.want)
		}
		_ = s.Close()
	}
	var none *SecurityLists
	if none.KeySentence() != "" {
		t.Errorf("[AC-034][S8-21] a nil value gave a sentence")
	}
}

// Covers AC-040 (S8-21)
func TestSection_PD_AC040_RefreshListsIsAStepOfTheLibrary(t *testing.T) {
	ctx := context.Background()
	h, cfg := secWorld(t)
	h.set(StrictRefreshCommand(), PlanOutput{Stdout: "Reading package lists...\n"})
	out, err := RefreshLists(ctx, h, cfg)
	if err != nil || !strings.Contains(out.Stdout, "Reading") {
		t.Fatalf("[AC-040][S8-21] RefreshLists: %q, %v", out.Stdout, err)
	}
	if len(h.filesSeen) != 1 || h.filesSeen[0] != 0 {
		t.Errorf("[AC-040][S8-21] the refresh runs before the locks, got %v descriptors", h.filesSeen)
	}
	h.set(StrictRefreshCommand(), PlanOutput{ExitCode: 100, Stderr: "E: Failed to fetch\n"})
	if out, err = RefreshLists(ctx, h, cfg); RefusalCode(err) != PlanRefuseRefreshFailed || out.ExitCode != 100 {
		t.Errorf("[AC-040][S8-21] a failed refresh: exit %d, %v; want R15 and the output", out.ExitCode, err)
	}
	if _, err = RefreshLists(ctx, nil, cfg); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-040][S8-21] a missing host: %v", err)
	}
}
