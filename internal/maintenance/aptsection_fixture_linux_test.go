//go:build linux && aptfixture

package maintenance

import (
	"errors"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Real-apt tests of the section interface, the directory rule and the pin
// evidence (PATCH-DASH-001 slice 8 after review and QA: S8-03, S8-11, C30, C34).
// They share the world of aptplan_fixture_linux_test.go and run on the same
// two releases.

const (
	planPrefsFile = "/etc/apt/preferences"
	planPrefsPart = "/etc/apt/preferences.d/riot-pin.pref"
	shimPin       = "Package: shim-fix\nPin: version 1\nPin-Priority: 1001\n"
)

func (w *planWorld) config(t *testing.T) SectionConfig {
	t.Helper()
	return SectionConfig{
		PackageLimit: 110, End: time.Now().Add(30 * time.Minute),
		SavePlan: func(PlanView) error { return nil }, Classify: testClass, Compare: testCompare,
	}
}

func (w *planWorld) openSection(t *testing.T) *Section {
	t.Helper()
	s, err := OpenSection(context.Background(), NewLinuxHost(), w.config(t))
	if err != nil {
		t.Fatalf("OpenSection: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// sectionPlan opens a section and runs it up to F.
func (w *planWorld) sectionPlan(t *testing.T) (*Section, *FullPlan) {
	t.Helper()
	s := w.openSection(t)
	cs, err := s.ReadState(context.Background())
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	fp, err := s.PlanFull(context.Background(), cs)
	if err != nil {
		t.Fatalf("PlanFull: %v", err)
	}
	return s, fp
}

// pinScenario sets up one way of holding shim-fix at version 1 and says how to
// take it down.
type pinScenario struct {
	name  string
	setup func(t *testing.T, w *planWorld)
}

var pinScenarios = []pinScenario{
	{"pin in /etc/apt/preferences", func(t *testing.T, w *planWorld) {
		writeFileT(t, planPrefsFile, shimPin)
		t.Cleanup(func() { _ = os.Remove(planPrefsFile) })
	}},
	{"pin in /etc/apt/preferences.d", func(t *testing.T, w *planWorld) {
		writeFileT(t, planPrefsPart, shimPin)
		t.Cleanup(func() { _ = os.Remove(planPrefsPart) })
	}},
	{"APT::Default-Release", func(t *testing.T, w *planWorld) {
		w.addThirdParty("pinrepo", "Debian", "Debian", "pinsuite", w.codename(), "", []offered{{"shim-fix", "1", "all", nil, "pin"}})
		w.writeConf("APT::Default-Release \"pinsuite\";\n")
	}},
}

func writeFileT(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *planWorld) plan(c planCommand) string {
	w.t.Helper()
	return w.run(c.Path, c.Args...)
}

// The three options of the plan without pins must switch off every pin on both
// releases: with each scenario, F leaves shim-fix at 1 and the plan without pins
// moves it to 2 (C30, S8-03).
func TestApt_PD_AC075_NoPinsOptionsSwitchOffEveryPin(t *testing.T) {
	for _, sc := range pinScenarios {
		t.Run(sc.name, func(t *testing.T) {
			w := newPlanWorld(t, false)
			sc.setup(t, w)
			const moves = "Inst shim-fix [1] (2 "
			if got := w.plan(fullPlanCommand()); strings.Contains(got, moves) {
				t.Fatalf("[AC-075] the scenario does not hold shim-fix back in F:\n%s", got)
			}
			if got := w.plan(noPinsPlanCommand()); !strings.Contains(got, moves) {
				t.Errorf("[AC-075] the plan without pins did not move shim-fix:\n%s", got)
			}
		})
	}
}

func targetsOf(t *testing.T, s *Section, fp *FullPlan, names []string) (*Target, error) {
	t.Helper()
	return s.TargetSelected(context.Background(), fp, names)
}

// A pinned member of a family blocks Patch selected, and the refusal says "pinned".
func TestApt_PD_AC075_PinnedMemberSelected(t *testing.T) {
	// Control: without a pin the family moves together and ticking both works.
	w := newPlanWorld(t, false)
	s, fp := w.sectionPlan(t)
	if tg, err := targetsOf(t, s, fp, []string{"grub-fix", "shim-fix"}); err != nil || len(tg.Tokens()) != 2 {
		t.Fatalf("[AC-075] control: %v, %v", tg, err)
	}
	// The control section holds the apt locks; the next worlds install packages with dpkg.
	s.Close()
	for _, sc := range pinScenarios {
		t.Run(sc.name, func(t *testing.T) {
			w := newPlanWorld(t, false)
			sc.setup(t, w)
			s, fp := w.sectionPlan(t)
			_, err := targetsOf(t, s, fp, []string{"grub-fix"})
			r := wantRefusal(t, err, PlanRefuseIncompleteFamily)
			pinned := false
			for _, g := range r.Groups {
				if g.Reason == GroupPinned && hasString(g.Names, "shim-fix") {
					pinned = true
				}
			}
			if !pinned {
				t.Errorf("[AC-075] groups %+v, want shim-fix pinned", r.Groups)
			}
		})
	}
}

// Security only leaves the boot loader family out when a member is pinned.
func TestApt_PD_AC075_PinnedMemberSecurityOnly(t *testing.T) {
	for _, sc := range pinScenarios {
		t.Run(sc.name, func(t *testing.T) {
			w := newPlanWorld(t, false)
			sc.setup(t, w)
			// The security list also offers shim-fix 2, which the pin hides from apt.
			w.publish(planSecRepo, "Debian", "Debian-Security", "stable-security", w.codename()+"-security",
				[]offered{{"sec-a", "2", "all", nil, "sec"}, {"grub-fix", "2", "all", nil, "sec"}, {"shim-fix", "2", "all", nil, "sec"}})
			w.run("apt-get", "-o", "Acquire::Retries=0", "update")
			s, fp := w.sectionPlan(t)
			sl, err := s.ReadSecurityLists(context.Background(), fp)
			if err != nil {
				t.Fatalf("ReadSecurityLists: %v", err)
			}
			tg, err := s.TargetSecurity(context.Background(), sl)
			if err != nil {
				t.Fatalf("TargetSecurity: %v", err)
			}
			if !sameStrings(tg.Tokens(), []string{"sec-a"}) {
				t.Errorf("[AC-075] T = %v, want [sec-a]: shim-fix is pinned, so grub-fix waits", tg.Tokens())
			}
			left := false
			for _, it := range tg.LeftOut().Items {
				if it.Name == "grub-fix" && it.Reason == LeftOutFamily {
					left = true
				}
			}
			if !left {
				t.Errorf("[AC-075] left out %+v, want grub-fix named with the family reason", tg.LeftOut().Items)
			}
		})
	}
}

// A moved apt directory refuses; the usual configuration passes (C34).
func TestApt_PD_AC061_MovedAptDirectoriesRefuse(t *testing.T) {
	w := newPlanWorld(t, false)
	dump := func(opts ...string) PlanOutput {
		t.Helper()
		args := append(append([]string{}, opts...), "dump")
		out, err := exec.Command(aptConfigPath, args...).Output()
		var failed *exec.ExitError
		if errors.As(err, &failed) {
			// apt-config itself refuses some settings (RootDir=/chroot ends with exit 100
			// and no output); the library must refuse that result like any other.
			return PlanOutput{Stdout: string(out), ExitCode: failed.ExitCode()}
		}
		if err != nil {
			t.Fatalf("apt-config %v: %v", args, err)
		}
		return PlanOutput{Stdout: string(out)}
	}
	if _, err := checkAptConfig(dump()); err != nil {
		t.Fatalf("[AC-061] the stock configuration of this release was refused: %v", err)
	}
	for _, opt := range []string{
		"Dir::State::lists=/srv/lists", "Dir::State::status=/srv/status", "Dir::State::extended_states=/srv/ext",
		"Dir::Cache::archives=/srv/archives", "Dir::Etc::sourcelist=/srv/sources.list", "Dir::Etc::sourceparts=/srv/parts",
		"Dir::Etc::preferences=/srv/prefs", "Dir::Etc::preferencesparts=/srv/prefs.d", "Dir::Cache::pkgcache=/srv/pkgcache.bin",
		"Dir::State=srv/apt", "Dir::Etc=srv/etc", "Dir=/chroot", "RootDir=/chroot",
	} {
		if _, err := checkAptConfig(dump("-o", opt)); RefusalCode(err) != PlanRefusePlanUnverified {
			t.Errorf("[AC-061] %s: err = %v, want %s", opt, err, PlanRefusePlanUnverified)
		}
	}
	// The same through a section: a configuration file moves the lists.
	w.writeConf("Dir::State::lists \"/srv/lists\";\n")
	s := w.openSection(t)
	if _, err := s.ReadState(context.Background()); RefusalCode(err) != PlanRefusePlanUnverified {
		t.Errorf("[AC-061] ReadState with moved lists: %v, want %s", err, PlanRefusePlanUnverified)
	}
}

// The real section runs a whole Patch selected on real apt and dpkg.
func TestApt_PD_AC080_SectionRunsAgainstRealApt(t *testing.T) {
	w := newPlanWorld(t, false)
	ctx := context.Background()
	if err := EarlyCheck(ctx, NewLinuxHost(), w.config(t), []string{"plain-b"}); err != nil {
		t.Fatalf("EarlyCheck: %v", err)
	}
	s, fp := w.sectionPlan(t)
	tg, err := s.TargetSelected(ctx, fp, []string{"plain-b"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatalf("Prove: %v", err)
	}
	d, err := s.Download(ctx, c)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	a, err := s.Install(ctx, d)
	if err != nil || !a.Output.Succeeded() {
		t.Fatalf("Install: %v %+v", err, a)
	}
	if _, err := s.Verify(ctx, a); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if left, err := s.RestoreMarks(ctx, a); err != nil || len(left) != 0 {
		t.Fatalf("RestoreMarks: %v %v", left, err)
	}
	if got := strings.TrimSpace(w.run("dpkg-query", "-W", "-f=${Version}", "plain-b")); got != "2" {
		t.Errorf("plain-b is at %q, want 2", got)
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	// After Close the locks are free: a second section opens at once.
	s2, err := OpenSection(ctx, NewLinuxHost(), w.config(t))
	if err != nil {
		t.Fatalf("a second section after Close: %v", err)
	}
	_ = s2.Close()
}

// Security only on real lists through the section.
func TestApt_PD_AC033_SectionSecurityOnly(t *testing.T) {
	w := newPlanWorld(t, false)
	ctx := context.Background()
	s, fp := w.sectionPlan(t)
	sl, err := s.ReadSecurityLists(ctx, fp)
	if err != nil {
		t.Fatalf("ReadSecurityLists: %v", err)
	}
	tg, err := s.TargetSecurity(ctx, sl)
	if err != nil {
		t.Fatal(err)
	}
	if !sameStrings(tg.Tokens(), []string{"sec-a"}) {
		t.Errorf("[AC-033] T = %v, want [sec-a]", tg.Tokens())
	}
	c, err := s.Prove(ctx, tg)
	if err != nil {
		t.Fatalf("Prove: %v", err)
	}
	if !sameStrings(c.Tokens(), []string{"sec-a"}) {
		t.Errorf("[AC-033] confirmed %v", c.Tokens())
	}
	if _, err := s.Download(ctx, c); err != nil {
		t.Fatalf("Download: %v", err)
	}
	if !strings.Contains(sl.Sources(), "riot-plan-sec") && sl.Sources() == "" {
		t.Logf("sources: %q", sl.Sources())
	}
}

// A key that a source entry carries inside the entry is printed by apt as lines
// that continue the Signed-By field. Those lines, even when they look like
// fields, must stay inside the field; the entry must neither switch off Security
// only for the host nor count as security (C32, S8-05).
func TestApt_PD_AC033_EmbeddedKeyElsewhere(t *testing.T) {
	w := newPlanWorld(t, false)
	const emb = "/srv/riot-plan-emb"
	const embSources = "/etc/apt/sources.list.d/riot-plan-emb.sources"
	w.publish(emb, "Elsewhere", "Elsewhere", "elsewhere", "elsewhere", []offered{{"sec-a", "2", "all", nil, "embedded"}})
	// The repository says Elsewhere; the lines of the key look like fields of a security archive on purpose.
	source := "Types: deb\nURIs: file:" + emb + "\nSuites: ./\nTrusted: yes\nSigned-By:\n" +
		" -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n Label: Debian-Security\n Created-By: Packages\n Origin: Debian\n Filename: /etc/passwd\n =abcd\n -----END PGP PUBLIC KEY BLOCK-----\n"
	writeFileT(t, embSources, source)
	t.Cleanup(func() { _ = os.Remove(embSources); _ = os.RemoveAll(emb) })
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
	r := w.lock()
	defer r.locks.Close()
	osr, err := readOSRelease()
	if err != nil {
		t.Fatal(err)
	}
	targets, err := parseIndexTargets(r.exec(indexTargetsCommand(), false))
	if err != nil {
		t.Fatalf("[AC-033][C32] an embedded key made the target list unreadable: %v", err)
	}
	var embedded *indexTarget
	for i := range targets {
		if strings.Contains(targets[i].Filename, "riot-plan-emb") {
			embedded = &targets[i]
		}
	}
	if embedded == nil {
		t.Skip("this apt does not list the entry with an embedded key")
	}
	if !strings.Contains(embedded.SignedBy, "BEGIN PGP PUBLIC KEY BLOCK") {
		t.Skipf("this apt does not print an embedded key as Signed-By continuation lines: %q", embedded.SignedBy)
	}
	if embedded.Label != "Elsewhere" || embedded.Origin != "Elsewhere" || embedded.CreatedBy != "Packages" {
		t.Errorf("[AC-033][C32] a line of the key became a field: %+v", *embedded)
	}
	if strings.Contains(embedded.Filename, "passwd") || !validListFile(embedded.Filename) {
		t.Errorf("[AC-033][C32] the file name was taken from the key: %q", embedded.Filename)
	}
	sel, err := selectSecurityIndexes(osr, targets)
	if err != nil {
		t.Fatalf("[AC-033][C32] the host's Security only was switched off by the entry: %v", err)
	}
	for _, c := range sel.Counted {
		if strings.Contains(c.Filename, "riot-plan-emb") {
			t.Errorf("[AC-033][C32] the entry with an embedded key counts as security: %+v", c)
		}
	}
	if len(sel.Counted) != 1 || !strings.Contains(sel.Counted[0].Filename, "riot-plan-sec") {
		t.Errorf("[AC-033][C32] counted = %+v, want only the distribution's own security archive", sel.Counted)
	}
}

// The probe of the early check sees the lock of another holder and sees a free
// lock as free, and it leaves no lock behind (S8-15).
func TestApt_PD_AC080_PackageLockProbeSeesAnotherHolder(t *testing.T) {
	w := newPlanWorld(t, false)
	host := NewLinuxHost()
	if busy, err := host.PackageLockBusy(); err != nil || busy {
		t.Fatalf("[AC-080][S8-15] a free lock: busy %v, %v", busy, err)
	}
	r := w.lock()
	if busy, err := host.PackageLockBusy(); err != nil || !busy {
		t.Errorf("[AC-080][S8-15] a held lock: busy %v, %v", busy, err)
	}
	_ = r.locks.Close()
	if busy, err := host.PackageLockBusy(); err != nil || busy {
		t.Errorf("[AC-080][S8-15] the probe left the lock held, or the release was not seen: busy %v, %v", busy, err)
	}
}
