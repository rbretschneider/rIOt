//go:build linux && aptfixture

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// More real apt tests of the plan library: pins, second lines, families and the
// key rule. The world is the one of aptplan_fixture_linux_test.go.

// offersOf reads the offers of the wanted names from one lists file, through
// apt-helper under the locks, as the later worker will.
func (r *planRunner) offersOf(file string, wanted ...string) *maintenance.IndexOffers {
	r.w.t.Helper()
	set := map[string]bool{}
	for _, n := range wanted {
		set[n] = true
	}
	offers := maintenance.NewIndexOffers()
	reader := maintenance.NewIndexReader(set, offers, 0)
	r.argv.ListFiles = append(r.argv.ListFiles, file)
	cat := mustCommand(r.w.t)(maintenance.CatFileCommand(file))
	files, err := r.locks.ChildFiles()
	if err != nil {
		r.w.t.Fatal(err)
	}
	out, err := maintenance.RunPlanCommand(context.Background(), func(path string, args []string) bool {
		return maintenance.PlanCommandAllowed(r.argv, path, args)
	}, maintenance.PlanCommandSpec{Command: cat, Limits: maintenance.CommandLimits{Timeout: time.Minute, Grace: maintenance.PlanGraceQuick}, Files: files, Sink: reader})
	if err != nil || !out.Succeeded() {
		r.w.t.Fatalf("cat-file %s: %v %+v", file, err, out)
	}
	if err = reader.Finish(); err != nil {
		r.w.t.Fatal(err)
	}
	return offers
}

func (r *planRunner) installTarget(t *testing.T, tg *maintenance.Target) {
	t.Helper()
	if out := r.exec(mustCommand(t)(maintenance.InstallCommand(tg.Tokens())), true); !out.Succeeded() {
		t.Fatalf("install of %v failed (exit %d):\n%s\n%s", tg.Tokens(), out.ExitCode, out.Stdout, out.Stderr)
	}
}

func readOrigin(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("/usr/share/riot-plan/" + name + ".origin")
	if err != nil {
		t.Fatalf("which repository did %s come from: %v", name, err)
	}
	return strings.TrimSpace(string(data))
}

func TestApt_PD_AC060_PinnedOutRepoNeverInstalled(t *testing.T) {
	for _, label := range []string{"Evil", "Debian-Security"} {
		t.Run("third party with the label "+label, func(t *testing.T) {
			w := newPlanWorld(t, false)
			if err := os.WriteFile(planPrefFile, []byte("Package: *\nPin: release o=Evil\nPin-Priority: -1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			// Same name, same version as the security archive, a different payload,
			// and listed before it.
			w.addThirdParty("evil", "Evil", label, "stable", "evil", "", []offered{{"sec-a", "2", "all", nil, "third-party"}})
			r := w.lock()
			p, err := r.full()
			if err != nil {
				t.Fatal(err)
			}
			tg, err := r.target(p, []string{"sec-a"})
			if err != nil {
				t.Fatal(err)
			}
			r.installTarget(t, tg)
			if got := readOrigin(t, "sec-a"); got != "sec" {
				t.Errorf("[AC-060][C1] sec-a came from %q, want the security archive: apt's pin must decide, not a label", got)
			}
		})
	}
}

func TestApt_PD_AC062_AlreadyUpgradedAdmitsNoNewPackage(t *testing.T) {
	w := newPlanWorld(t, false)
	// The T5 setup: another program upgraded plain-b before the plan, and dep-user
	// needs a package that is new.
	w.run("apt-get", "-y", "--only-upgrade", "install", "plain-b")
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	// The plan is made under the locks, so plain-b is no longer an upgrade and dep-user
	// is refused for the package it would bring.
	_, err = r.target(p, []string{"dep-user", "plain-b"})
	refusalOf(t, err, maintenance.PlanRefuseNotUpgradable)
	_, err = r.target(p, []string{"dep-user"})
	ref := refusalOf(t, err, maintenance.PlanRefuseNeedsOthers)
	if !sameStrings(ref.Names, []string{"newdep"}) {
		t.Errorf("[AC-062][C5] R11 names %v, want [newdep]", ref.Names)
	}
	if r.state().Has("newdep") {
		t.Fatal("[AC-062][C5] a package that was not planned, newdep, is installed after the refusals")
	}
	// Evidence for the design, not a requirement: --trivial-only compares two
	// counts, and with one named package already current a new one fits. The
	// locks and the second simulation carry the guarantee (security review T5).
	r.argv.Tokens = []string{"dep-user", "plain-b"}
	out := r.exec(mustCommand(t)(maintenance.InstallCommand(r.argv.Tokens)), true)
	t.Logf("the install argv alone, without the plan: exit %d, newdep installed: %v", out.ExitCode, r.state().Has("newdep"))
}

func TestApt_PD_AC062_UnknownNameIsNotAPattern(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	r.argv.Tokens = []string{"sec.a"}
	// "sec.a" is a valid token and a regular expression that matches sec-a.
	proof, err := maintenance.ParseProofPlan(r.exec(mustCommand(t)(maintenance.ProofCommand(r.argv.Tokens)), false))
	if err == nil {
		t.Fatalf("[AC-062][C5] apt matched a name as a pattern: %+v", proof)
	}
	refusalOf(t, err, maintenance.PlanRefusePlanUnverified)
	out := r.exec(mustCommand(t)(maintenance.InstallCommand(r.argv.Tokens)), true)
	if out.Succeeded() {
		t.Error("[AC-062][C5] the install of an unknown name succeeded")
	}
	if v, _ := r.state().Version("sec-a"); v != "1" {
		t.Errorf("[AC-062][C5] sec-a changed to %q", v)
	}
}

func TestApt_PD_AC063_PartRefusedCompleteInstalled(t *testing.T) {
	w := newPlanWorld(t, false)
	// An unrelated held package must not stop a complete family.
	w.run("apt-mark", "hold", "held-e")
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.target(p, []string{"grub-fix"})
	ref := refusalOf(t, err, maintenance.PlanRefuseIncompleteFamily)
	if len(ref.Groups) == 0 || ref.Groups[0].Reason != maintenance.GroupMissing || !sameStrings(ref.Groups[0].Names, []string{"shim-fix"}) {
		t.Errorf("[AC-063][C6] groups = %+v, want shim-fix named as missing", ref.Groups)
	}
	tg, err := r.target(p, []string{"grub-fix", "shim-fix"})
	if err != nil {
		t.Fatalf("[AC-063][C6] the complete boot loader family must be selectable: %v", err)
	}
	r.installTarget(t, tg)
	after := r.state()
	if diff := maintenance.VerifyInstalled(p.state, after, tg); len(diff) != 0 {
		t.Errorf("[AC-063] verification names %v", diff)
	}
	if v, _ := after.Version("held-e"); v != "1" {
		t.Errorf("[AC-063] the held package changed to %q", v)
	}
}

func TestApt_PD_AC064_IncompleteFamilyLeftOut(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	osr, err := maintenance.ReadOSRelease()
	if err != nil {
		t.Fatal(err)
	}
	row, ok := maintenance.ArchiveRowFor(osr)
	if !ok {
		t.Skipf("no archive row for %+v", osr)
	}
	targets, err := maintenance.ParseIndexTargets(r.exec(maintenance.IndexTargetsCommand(), false))
	if err != nil {
		t.Fatal(err)
	}
	sel, err := maintenance.SelectSecurityIndexes(row, targets)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	counted := r.offersOf(sel.Counted[0].Filename, "sec-a", "grub-fix", "shim-fix")
	tg, err := maintenance.SecurityTarget(maintenance.SecurityInput{TargetInput: p.input(), Selection: sel, Counted: counted, Dropped: maintenance.NewIndexOffers()})
	if err != nil {
		t.Fatal(err)
	}
	if !sameStrings(tg.Tokens(), []string{"sec-a"}) {
		t.Fatalf("[AC-064] Security only T = %v, want [sec-a]: grub-fix is half of the boot loader family", tg.Tokens())
	}
	var found bool
	for _, it := range tg.LeftOut.Items {
		if it.Name == "grub-fix" && it.Reason == maintenance.LeftOutFamily && strings.Contains(it.Detail, "shim-fix") {
			found = true
		}
	}
	if !found {
		t.Errorf("[AC-064][C6] grub-fix must be left out for its family and name shim-fix: %+v", tg.LeftOut.Items)
	}
	if tg.LeftOut.NoneAvailableProven() {
		t.Error("[AC-064][C19] a left-out security update must not read as nothing to do")
	}
	if err = r.prove(p, tg); err != nil {
		t.Fatalf("[AC-064] P of the reduced set: %v", err)
	}
}

// signedByWorld sets up the sources of the C16 tests on a release whose apt
// reports Signed-By, and skips on one that does not.
func signedByWorld(t *testing.T, ownKey, copyKey string) maintenance.IndexSelection {
	t.Helper()
	w := newPlanWorld(t, false)
	const keyring = "/usr/share/keyrings/debian-archive-keyring.gpg"
	if err := os.MkdirAll("/etc/riot-plan", 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(keyring)
	if err != nil {
		t.Skipf("no archive keyring on this image: %v", err)
	}
	if err = os.WriteFile("/etc/riot-plan/foreign.gpg", data, 0o644); err != nil {
		t.Fatal(err)
	}
	w.writeSources(ownKey)
	w.addThirdParty("copy", "Debian", "Debian-Security", "stable-security", w.codename()+"-security", copyKey, []offered{{"sec-a", "2", "all", nil, "third-party"}})
	r := w.lock()
	defer r.locks.Close()
	osr, err := maintenance.ReadOSRelease()
	if err != nil {
		t.Fatal(err)
	}
	row, _ := maintenance.ArchiveRowFor(osr)
	targets, err := maintenance.ParseIndexTargets(r.exec(maintenance.IndexTargetsCommand(), false))
	if err != nil {
		t.Fatal(err)
	}
	sel, err := maintenance.SelectSecurityIndexes(row, targets)
	if err != nil {
		t.Fatalf("[AC-033] %v", err)
	}
	if !sel.AnyKeyReported {
		t.Skip("this apt does not report Signed-By in apt-get indextargets; C23 covers it")
	}
	return sel
}

func TestApt_PD_AC033_ForeignSignedByIsNotSecurity(t *testing.T) {
	sel := signedByWorld(t, "signed-by=/usr/share/keyrings/debian-archive-keyring.gpg", "signed-by=/etc/riot-plan/foreign.gpg")
	if len(sel.Counted) != 1 || !strings.Contains(sel.Counted[0].Filename, "riot-plan-sec") {
		t.Errorf("[AC-033][C16] counted = %+v, want only the archive that names the distribution's keyring", sel.Counted)
	}
	if len(sel.Dropped) != 1 || !strings.Contains(sel.Dropped[0].Filename, "riot-plan-copy") {
		t.Errorf("[AC-033][C16] dropped = %+v, want the copy with a foreign key", sel.Dropped)
	}
}

func TestApt_PD_AC033_MissingSignedByLosesToProvenIndex(t *testing.T) {
	sel := signedByWorld(t, "signed-by=/usr/share/keyrings/debian-archive-keyring.gpg", "")
	if len(sel.Counted) != 1 || !strings.Contains(sel.Counted[0].Filename, "riot-plan-sec") {
		t.Errorf("[AC-033][C16] counted = %+v, want only the proven archive", sel.Counted)
	}
	if len(sel.Dropped) != 1 || !strings.Contains(sel.Dropped[0].Filename, "riot-plan-copy") {
		t.Errorf("[AC-033][C16] dropped = %+v, want the copy without a key", sel.Dropped)
	}
}
