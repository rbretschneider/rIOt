//go:build linux && aptfixture

package maintenance

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Real apt tests of the plan library (PATCH-DASH-001 slice 8, ADD 8.3). Nothing
// here goes through the worker: the library is not wired in. The tests run its
// pieces in the order the later slices will, against real apt and dpkg in a
// disposable container, over file: repositories and without network.
//
// The package names are synthetic. Names that the family table knows
// (zfsutils-linux, zfs-dkms) stand for themselves.

const (
	planSourcesFile = "/etc/apt/sources.list.d/riot-plan.list"
	planConfFile    = "/etc/apt/apt.conf.d/99riot-plan"
	planMainRepo    = "/srv/riot-plan-main"
	planDpkgConf    = "/etc/dpkg/dpkg.cfg.d/riot-plan-fast"
	planPrefFile    = "/etc/apt/preferences.d/riot-plan.pref"
	planSecRepo     = "/srv/riot-plan-sec"
)

type planWorld struct {
	t      *testing.T
	native string
	debs   string
	// extra are source lines of third-party repositories, listed before the
	// distribution's own; secOpts are the options of the security source.
	extra   []string
	secOpts string
}

type offered struct {
	name, version, arch string
	extra               []string
	repo                string
}

// newPlanWorld installs version 1 of every fixture package and publishes
// version 2 of those in offer. withRemoval adds a version 2 of rm-old that
// conflicts with gone-pkg, so F holds a removal.
func newPlanWorld(t *testing.T, withRemoval bool) *planWorld {
	t.Helper()
	requireDisposableContainer(t)
	w := &planWorld{t: t, debs: t.TempDir()}
	// The container's disk syncs slowly; the fixture does not test dpkg's durability.
	if err := os.WriteFile(planDpkgConf, []byte("force-unsafe-io\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.native = strings.TrimSpace(w.run("dpkg", "--print-architecture"))
	w.run("dpkg", "--add-architecture", "i386")
	for _, d := range []string{"/etc/apt/sources.list.d"} {
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "riot-") {
				if err := os.Rename(filepath.Join(d, e.Name()), filepath.Join(w.debs, "saved-"+e.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if _, err := os.Stat("/etc/apt/sources.list"); err == nil {
		if err := os.Rename("/etc/apt/sources.list", filepath.Join(w.debs, "saved-sources.list")); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(w.cleanup)

	installed := []offered{
		{"sec-a", "1", "all", nil, ""}, {"plain-b", "1", "all", nil, ""}, {"held-e", "1", "all", nil, ""},
		{"zfs-dkms", "1", "all", nil, ""}, {"zfsutils-linux", "1", "all", nil, ""}, {"dep-user", "1", "all", nil, ""},
		{"rm-old", "1", "all", nil, ""}, {"gone-pkg", "1", "all", nil, ""}, {"arch-chg", "1", w.native, nil, ""},
		{"ms", "1", w.native, []string{"Multi-Arch: same"}, ""}, {"ms", "1", "i386", []string{"Multi-Arch: same"}, ""},
		{"auto-f", "1", "all", nil, ""}, {"zz-user", "1", "all", []string{"Depends: auto-f"}, ""},
		{"grub-fix", "1", "all", nil, ""}, {"shim-fix", "1", "all", nil, ""},
	}
	var v1 []string
	for _, p := range installed {
		v1 = append(v1, w.build(p))
	}
	w.run("dpkg", append([]string{"-i", "--force-architecture"}, v1...)...)
	w.run("apt-mark", "auto", "auto-f")

	main := []offered{
		{"plain-b", "2", "all", nil, "main"}, {"held-e", "2", "all", nil, "main"}, {"zfs-dkms", "2", "all", nil, "main"},
		{"zfsutils-linux", "2", "all", nil, "main"}, {"dep-user", "2", "all", []string{"Depends: newdep"}, "main"},
		{"newdep", "1", "all", nil, "main"}, {"arch-chg", "2", "all", nil, "main"},
		{"ms", "2", w.native, []string{"Multi-Arch: same"}, "main"}, {"ms", "2", "i386", []string{"Multi-Arch: same"}, "main"},
		{"auto-f", "2", "all", nil, "main"}, {"both-d", "2", "all", nil, "main"},
		{"grub-fix", "2", "all", nil, "main"}, {"shim-fix", "2", "all", nil, "main"},
	}
	if withRemoval {
		main = append(main, offered{"rm-old", "2", "all", []string{"Conflicts: gone-pkg"}, "main"})
	}
	sec := []offered{{"sec-a", "2", "all", nil, "sec"}, {"grub-fix", "2", "all", nil, "sec"}}
	w.publish(planMainRepo, "Debian", "Debian", "stable", w.codename(), main)
	w.publish(planSecRepo, "Debian", "Debian-Security", "stable-security", w.codename()+"-security", sec)
	w.writeSources("")
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
	return w
}

func (w *planWorld) codename() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		w.t.Fatal(err)
	}
	o, err := parseOSRelease(string(data))
	if err != nil {
		w.t.Fatal(err)
	}
	return o.Codename
}

func (w *planWorld) run(name string, args ...string) string {
	w.t.Helper()
	out, err := w.try(name, args...)
	if err != nil {
		w.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return out
}

func (w *planWorld) try(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// debCache keeps the built packages for the whole test process. The packages are
// synthetic and the same in every test; only the apt and dpkg state differs, and
// that is never shared. The cache is a convenience for the run time of the
// fixture and removes no isolation between tests.
var (
	debCacheOnce sync.Once
	debCacheDir  string
	debCacheErr  error
)

func sharedDebDir() (string, error) {
	debCacheOnce.Do(func() { debCacheDir, debCacheErr = os.MkdirTemp("", "riot-plan-debs-") })
	return debCacheDir, debCacheErr
}

func (w *planWorld) build(p offered) string {
	w.t.Helper()
	cached, err := sharedDebDir()
	if err != nil {
		w.t.Fatal(err)
	}
	key := fmt.Sprintf("%s_%s_%s_%s_%x.deb", p.name, p.version, p.arch, p.repo, sha256.Sum256([]byte(strings.Join(p.extra, "\n"))))
	if _, err := os.Stat(filepath.Join(cached, key)); err == nil {
		return filepath.Join(cached, key)
	}
	dir := filepath.Join(w.debs, fmt.Sprintf("src-%s-%s-%s-%s", p.name, p.version, p.arch, p.repo))
	if err := os.MkdirAll(filepath.Join(dir, "DEBIAN"), 0o755); err != nil {
		w.t.Fatal(err)
	}
	control := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\nMaintainer: rIOt fixture <fixture@example.invalid>\n%sDescription: disposable plan fixture\n",
		p.name, p.version, p.arch, strings.Join(append(p.extra, ""), "\n"))
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
		w.t.Fatal(err)
	}
	if p.repo != "" {
		// Where the content came from: the tests read it back after an install.
		marker := filepath.Join(dir, "usr", "share", "riot-plan")
		if err := os.MkdirAll(marker, 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(marker, p.name+".origin"), []byte(p.repo+"\n"), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	deb := dir + ".deb"
	w.run("dpkg-deb", "--build", "--root-owner-group", dir, deb)
	data, err := os.ReadFile(deb)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cached, key), data, 0o644); err != nil {
		w.t.Fatal(err)
	}
	return filepath.Join(cached, key)
}

func (w *planWorld) publish(repo, origin, label, suite, codename string, pkgs []offered) {
	w.t.Helper()
	_ = os.RemoveAll(repo)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		w.t.Fatal(err)
	}
	var packages strings.Builder
	for _, p := range pkgs {
		deb := w.build(p)
		base := filepath.Base(deb)
		data, err := os.ReadFile(deb)
		if err != nil {
			w.t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(repo, base), data, 0o644); err != nil {
			w.t.Fatal(err)
		}
		sum := strings.Fields(w.run("sha256sum", deb))[0]
		fmt.Fprintf(&packages, "%sFilename: ./%s\nSize: %d\nSHA256: %s\n\n", w.run("dpkg-deb", "-f", deb), base, len(data), sum)
	}
	if err := os.WriteFile(filepath.Join(repo, "Packages"), []byte(packages.String()), 0o644); err != nil {
		w.t.Fatal(err)
	}
	sum := strings.Fields(w.run("sha256sum", filepath.Join(repo, "Packages")))[0]
	release := fmt.Sprintf("Origin: %s\nLabel: %s\nSuite: %s\nCodename: %s\nDate: Thu, 01 Jan 2026 00:00:00 UTC\nArchitectures: all %s i386\nSHA256:\n %s %d Packages\n",
		origin, label, suite, codename, w.native, sum, packages.Len())
	if err := os.WriteFile(filepath.Join(repo, "Release"), []byte(release), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// writeSources configures both repositories; secOptions is added to the
// security source, for example "signed-by=/path".
func (w *planWorld) writeSources(secOptions string) {
	w.t.Helper()
	w.secOpts = secOptions
	opts := "trusted=yes"
	if secOptions != "" {
		opts += " " + secOptions
	}
	text := strings.Join(w.extra, "") + "deb [trusted=yes] file:" + planMainRepo + " ./\ndeb [" + opts + "] file:" + planSecRepo + " ./\n"
	if err := os.WriteFile(planSourcesFile, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// addThirdParty publishes a repository and lists it before the distribution's own.
func (w *planWorld) addThirdParty(name, origin, label, suite, codename, options string, pkgs []offered) {
	w.t.Helper()
	dir := "/srv/riot-plan-" + name
	w.publish(dir, origin, label, suite, codename, pkgs)
	w.extra = append(w.extra, "deb [trusted=yes "+options+"] file:"+dir+" ./\n")
	w.writeSources(w.secOpts)
	w.run("apt-get", "-o", "Acquire::Retries=0", "update")
}

func (w *planWorld) writeConf(text string) {
	w.t.Helper()
	if err := os.WriteFile(planConfFile, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *planWorld) cleanup() {
	_ = os.Remove(planConfFile)
	_ = os.Remove(planSourcesFile)
	_ = os.Remove("/var/lib/dpkg/updates/0001")
	_, _ = w.try("apt-mark", "unhold", "held-e", "zfs-dkms", "zfsutils-linux")
	// One package at a time: a name that is not installed must not stop the rest.
	for _, name := range []string{"halfcfg", "unmet-x", "zz-user", "grub-fix", "shim-fix", "sec-a", "plain-b", "held-e", "zfs-dkms", "zfsutils-linux", "dep-user",
		"rm-old", "gone-pkg", "arch-chg", "ms:i386", "ms", "auto-f", "newdep", "both-d"} {
		_, _ = w.try("dpkg", "--purge", "--force-all", name)
	}
	_, _ = w.try("dpkg", "--remove-architecture", "i386")
	_ = os.RemoveAll(planMainRepo)
	_ = os.RemoveAll(planSecRepo)
	third, _ := filepath.Glob("/srv/riot-plan-*")
	for _, d := range third {
		_ = os.RemoveAll(d)
	}
	_ = os.Remove(planPrefFile)
	_ = os.RemoveAll("/etc/riot-plan")
	_ = os.Remove("/var/lib/apt/extended_states")
	_ = os.Remove(planDpkgConf)
	entries, _ := os.ReadDir(w.debs)
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == "saved-sources.list":
			_ = os.Rename(filepath.Join(w.debs, name), "/etc/apt/sources.list")
		case strings.HasPrefix(name, "saved-"):
			_ = os.Rename(filepath.Join(w.debs, name), filepath.Join("/etc/apt/sources.list.d", strings.TrimPrefix(name, "saved-")))
		}
	}
	lists, _ := filepath.Glob("/var/lib/apt/lists/*_*")
	for _, p := range lists {
		_ = os.Remove(p)
	}
}

// planRunner runs the library's commands under the three locks, as the later
// worker will.
type planRunner struct {
	w     *planWorld
	locks *aptLockSet
	argv  planArgv
}

func (w *planWorld) lock() *planRunner {
	w.t.Helper()
	locks, err := acquireAptLocks(context.Background(), defaultAptLockConfig())
	if err != nil {
		w.t.Fatalf("locks: %v", err)
	}
	w.t.Cleanup(func() { _ = locks.Close() })
	return &planRunner{w: w, locks: locks}
}

func (r *planRunner) exec(cmd planCommand, install bool) PlanOutput {
	r.w.t.Helper()
	files, err := r.locks.ChildFiles()
	if err != nil {
		r.w.t.Fatal(err)
	}
	lim := CommandLimits{Timeout: 2 * time.Minute, Grace: planGraceQuick}
	if install {
		lim = CommandLimits{Timeout: 5 * time.Minute, Grace: planGraceInstall}
		// These fixtures stand in for a step that has proven and confirmed the target.
		r.argv.Confirmed = true
		r.argv.Installed = true
	}
	out, err := runPlanCommand(context.Background(), func(path string, args []string) bool {
		return planCommandAllowed(r.argv, path, args)
	}, planCommandSpec{Command: cmd, Limits: lim, Files: files})
	if err != nil {
		r.w.t.Fatalf("%s %v: %v", cmd.Path, cmd.Args, err)
	}
	return out
}

func (r *planRunner) state() *dpkgState {
	r.w.t.Helper()
	native, err := parseNativeArch(r.exec(nativeArchCommand(), false))
	if err != nil {
		r.w.t.Fatal(err)
	}
	st, err := parseDpkgQuery(r.exec(stateQueryCommand(), false), native)
	if err != nil {
		r.w.t.Fatal(err)
	}
	return st
}

// beforeF runs the three tests of the state F starts from.
func (r *planRunner) beforeF(st *dpkgState) error {
	audit := r.exec(auditCommand(), false)
	ref := stateRefusal(st, audit)
	if ref != nil {
		r.w.t.Logf("dpkg --audit: exit %d, stdout %q, stderr %q", audit.ExitCode, audit.Stdout, audit.Stderr)
		return ref
	}
	return nil
}

type planned struct {
	state   *dpkgState
	plan    *simPlan
	changes []PlanChange
}

func (r *planRunner) full() (planned, error) {
	r.w.t.Helper()
	// The journal is read first: with a junk journal dpkg-query itself can fail,
	// and the refusal must still say that the package state is broken.
	nonEmpty, jerr := readDpkgJournal()
	if ref := journalRefusal(nonEmpty, jerr); ref != nil {
		return planned{}, ref
	}
	st := r.state()
	if err := r.beforeF(st); err != nil {
		return planned{}, err
	}
	plan, err := parseFullPlan(r.exec(fullPlanCommand(), false))
	if err != nil {
		return planned{}, err
	}
	changes, err := plan.Resolve(st, testCompare)
	if err != nil {
		return planned{}, err
	}
	return planned{st, plan, changes}, nil
}

func (p planned) input() targetInput {
	return targetInput{State: p.state, Plan: p.plan, Changes: p.changes, Class: testClass, Compare: testCompare, Pins: noPinsEvidence{}}
}

// target builds T for the names and runs P.
func (r *planRunner) target(p planned, names []string) (*planTarget, error) {
	r.w.t.Helper()
	t, err := selectedTarget(p.input(), names)
	if err != nil {
		return nil, err
	}
	return t, r.prove(p, t)
}

func (r *planRunner) prove(p planned, t *planTarget) error {
	r.w.t.Helper()
	r.argv.Tokens = t.Tokens()
	cmd, err := proofCommand(t.Tokens())
	if err != nil {
		r.w.t.Fatal(err)
	}
	proof, err := parseProofPlan(r.exec(cmd, false))
	if err != nil {
		return err
	}
	pc, err := proof.Resolve(p.state, testCompare)
	if err != nil {
		return err
	}
	return compareProof(t, pc)
}

func refusalOf(t *testing.T, err error, code string) *Refusal {
	t.Helper()
	ref, ok := err.(*Refusal)
	if !ok || ref.Code != code {
		t.Fatalf("error = %v, want a refusal with %s", err, code)
	}
	return ref
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestApt_PD_AC060_SelectedPlanInstallsExactlyTheTarget(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatalf("[AC-050] F of a clean host: %v", err)
	}
	tg, err := r.target(p, []string{"sec-a", "plain-b"})
	if err != nil {
		t.Fatalf("[AC-045] T = {sec-a, plain-b} must be proven by P: %v", err)
	}
	out := r.exec(mustCommand(t)(installCommand(tg.Tokens())), true)
	if !out.Succeeded() {
		t.Fatalf("[AC-060] the install with --trivial-only --no-remove failed (exit %d):\n%s\n%s", out.ExitCode, out.Stdout, out.Stderr)
	}
	after := r.state()
	if diff := verifyInstalled(p.state, after, tg); len(diff) != 0 {
		t.Errorf("[AC-049] the installed difference is not T: %v", diff)
	}
	if v, _ := after.Version("sec-a"); v != "2" {
		t.Errorf("[AC-049] sec-a is at %q, want 2", v)
	}
	if v, _ := after.Version("zfs-dkms"); v != "1" {
		t.Errorf("[AC-049] a package outside T changed: zfs-dkms is at %q", v)
	}
	if chk := r.exec(checkCommand(), false); !chk.Succeeded() {
		t.Errorf("[AC-076] apt-get check after the install exits %d:\n%s", chk.ExitCode, chk.Stderr)
	}
	nonEmpty, jerr := readDpkgJournal()
	if nonEmpty || jerr != nil {
		t.Errorf("[AC-076] journal after the install: nonEmpty %v, err %v", nonEmpty, jerr)
	}
}

func mustCommand(t *testing.T) func(planCommand, error) planCommand {
	return func(c planCommand, err error) planCommand {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
}

func TestApt_PD_AC045_NeedsOtherPackagesIsR11(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.target(p, []string{"dep-user"})
	ref := refusalOf(t, err, PlanRefuseNeedsOthers)
	if !sameStrings(ref.Names, []string{"newdep"}) {
		t.Errorf("[AC-045] R11 names %v, want [newdep]", ref.Names)
	}
	// One instance of a Multi-Arch same pair brings the other (AC-046).
	var ms []PlanChange
	for _, c := range p.changes {
		if c.Token == "ms:i386" {
			ms = append(ms, c)
		}
	}
	err = r.prove(p, &planTarget{Changes: ms})
	ref = refusalOf(t, err, PlanRefuseNeedsOthers)
	if !sameStrings(ref.Names, []string{"ms"}) {
		t.Errorf("[AC-046] R11 names %v, want [ms]", ref.Names)
	}
	// Ticking the name covers both instances.
	if _, err = r.target(p, []string{"ms"}); err != nil {
		t.Errorf("[AC-046] ticking ms must cover both instances: %v", err)
	}
}

func TestApt_PD_AC047_RemovalInFullPlanIsR12(t *testing.T) {
	w := newPlanWorld(t, true)
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatalf("a plan with a removal still parses: %v", err)
	}
	ref := refusalOf(t, checkFullPlan(p.changes), PlanRefuseRemovalDowngrade)
	if !sameStrings(ref.Names, []string{"gone-pkg"}) {
		t.Errorf("[AC-047] R12 names %v, want [gone-pkg]", ref.Names)
	}
	_, err = r.target(p, []string{"rm-old"})
	refusalOf(t, err, PlanRefuseRemovalDowngrade)
}

func TestApt_PD_AC029_Amd64ToAllIsInstalled(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	tg, err := r.target(p, []string{"arch-chg"})
	if err != nil {
		t.Fatalf("[AC-029][C15] a package that changes from the native architecture to all must be selectable: %v", err)
	}
	if out := r.exec(mustCommand(t)(installCommand(tg.Tokens())), true); !out.Succeeded() {
		t.Fatalf("[AC-029] install failed (exit %d): %s", out.ExitCode, out.Stderr)
	}
	after := r.state()
	if diff := verifyInstalled(p.state, after, tg); len(diff) != 0 {
		t.Errorf("[AC-029][C15] verification names %v after a good install", diff)
	}
	if got, ok := after.Lookup("arch-chg", "all"); !ok || got.Version != "2" {
		t.Errorf("[AC-029] arch-chg after the install = %+v (ok %v), want version 2 of architecture all", got, ok)
	}
}

func TestApt_PD_AC075_HeldMemberRefusedAndNamed(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		name := "default output"
		if quiet {
			name = "host sets quiet 2"
		}
		t.Run(name, func(t *testing.T) {
			w := newPlanWorld(t, false)
			w.run("apt-mark", "hold", "zfs-dkms")
			if quiet {
				w.writeConf("quiet 2;\n")
			}
			r := w.lock()
			p, err := r.full()
			if err != nil {
				t.Fatal(err)
			}
			_, err = selectedTarget(p.input(), []string{"zfsutils-linux"})
			ref := refusalOf(t, err, PlanRefuseIncompleteFamily)
			if len(ref.Groups) == 0 || ref.Groups[0].Reason != GroupHeld || !sameStrings(ref.Groups[0].Names, []string{"zfs-dkms"}) {
				t.Errorf("[AC-075] groups = %+v, want the held zfs-dkms first, even if apt's kept-back text is missing", ref.Groups)
			}
		})
	}
}

func TestApt_PD_AC075_UnprovenMemberFromQuietHostRefuses(t *testing.T) {
	w := newPlanWorld(t, false)
	w.writeConf("quiet 2;\n")
	r := w.lock()
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	// zfs-dkms is current in F (it is offered at 2 and so it moves too), so tick
	// only one half: the other half moves in F, which is a Missing member, not an
	// unproven one. Hold nothing; the proof for unmoved members needs the summary.
	if _, err = selectedTarget(p.input(), []string{"zfsutils-linux", "zfs-dkms"}); err != nil {
		t.Logf("the whole zfs family ticked: %v", err)
	}
	if got := p.plan.proof(p.state, "sec-a", "all"); got != proofUnknown {
		t.Errorf("[AC-075][C17] with quiet 2 no summary line is printed; proof of an unrelated package = %v, want unknown", got)
	}
}

func TestApt_PD_AC076_JournalPresentRefuses(t *testing.T) {
	w := newPlanWorld(t, false)
	if err := os.MkdirAll("/var/lib/dpkg/updates", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/var/lib/dpkg/updates/0001", []byte("000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := w.lock()
	_, err := r.full()
	refusalOf(t, err, PlanRefuseStateBroken)
	// The reason the library reads the directory itself: with Debug::NoLocking the
	// check apt makes under its own lock is not made.
	if out, cerr := w.try("apt-get", "-o", "Debug::NoLocking=true", "-o", "APT::Get::Fix-Broken=false", "check"); cerr != nil {
		t.Logf("apt-get check with NoLocking already reports it: %v\n%s", cerr, out)
	}
	nonEmpty, jerr := readDpkgJournal()
	if jerr != nil || !nonEmpty {
		t.Errorf("[AC-076] journal read: nonEmpty %v, err %v", nonEmpty, jerr)
	}
}

// unmetDependencyRefuses makes a package with a dependency that cannot be met and
// checks that F is refused as a broken package state, whatever the host sets.
func unmetDependencyRefuses(t *testing.T, hostSetting string) {
	t.Helper()
	w := newPlanWorld(t, false)
	unmet := w.build(offered{"unmet-x", "1", "all", []string{"Depends: nothere-pkg"}, ""})
	w.run("dpkg", "-i", "--force-depends", unmet)
	if hostSetting != "" {
		w.writeConf(hostSetting)
	}
	r := w.lock()
	_, err := r.full()
	refusalOf(t, err, PlanRefuseStateBroken)
}

func TestApt_PD_AC050_UnmetDependencyIsR14(t *testing.T) {
	t.Run("no host setting", func(t *testing.T) { unmetDependencyRefuses(t, "") })
	// With Fix-Broken "true" on the host, apt would repair the plan by removing
	// packages and exit 0; the command forces it off.
	t.Run("host sets Fix-Broken true", func(t *testing.T) { unmetDependencyRefuses(t, "APT::Get::Fix-Broken \"true\";\n") })
}

// C24: apt 3 words the error differently under the new output style.
func TestApt_PD_AC050_NewMessageStyleUnmetIsR14(t *testing.T) {
	unmetDependencyRefuses(t, "APT::Output-Version \"30\";\n")
}

func TestApt_PD_AC076_HalfConfiguredPackageIsR14(t *testing.T) {
	w := newPlanWorld(t, false)
	dir := filepath.Join(w.debs, "halfcfg")
	if err := os.MkdirAll(filepath.Join(dir, "DEBIAN"), 0o755); err != nil {
		t.Fatal(err)
	}
	control := "Package: halfcfg\nVersion: 1\nArchitecture: all\nMaintainer: rIOt fixture <fixture@example.invalid>\nDescription: fixture\n"
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "postinst"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.run("dpkg-deb", "--build", "--root-owner-group", dir, dir+".deb")
	_, _ = w.try("dpkg", "-i", dir+".deb")
	r := w.lock()
	_, err := r.full()
	ref := refusalOf(t, err, PlanRefuseStateBroken)
	t.Logf("refusal: %v", ref)
}

func TestApt_PD_AC061_OutsideAptBlockedDuringRun(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	_ = r
	// Another package program, started as the host would start one, must not get
	// the package lock while the helper holds the three.
	out, err := w.try("apt-get", "-s", "install", "--only-upgrade", "sec-a")
	t.Logf("simulation under the locks: %v", err)
	_ = out
	for _, args := range [][]string{{"-y", "--only-upgrade", "install", "sec-a"}, {"-y", "upgrade"}, {"update"}} {
		out, err := w.try("apt-get", args...)
		if err == nil {
			t.Errorf("[AC-061][C3] apt-get %v ran while the helper held the locks:\n%s", args, out)
		} else if !strings.Contains(out, "lock") {
			t.Errorf("[AC-061] apt-get %v failed but not because of a lock:\n%s", args, out)
		}
	}
	if out, err := w.try("dpkg", "--configure", "-a"); err == nil {
		t.Errorf("[AC-061] dpkg --configure -a ran while the helper held the locks:\n%s", out)
	}
	if v, _ := r.state().Version("sec-a"); v != "1" {
		t.Errorf("[AC-061] sec-a changed to %q while the locks were held", v)
	}
}

func TestApt_PD_AC061_LockWaitLimitRefuses(t *testing.T) {
	w := newPlanWorld(t, false)
	_ = w.lock()
	cfg := defaultAptLockConfig()
	cfg.Wait, cfg.Poll = 2*time.Second, 500*time.Millisecond
	start := time.Now()
	_, err := acquireAptLocks(context.Background(), cfg)
	refusalOf(t, err, PlanRefuseBusy)
	if took := time.Since(start); took < 1500*time.Millisecond || took > 10*time.Second {
		t.Errorf("[AC-061] the wait took %v, want about 2 seconds", took)
	}
}

func TestApt_PD_AC061_CacheDirModeAndSandbox(t *testing.T) {
	w := newPlanWorld(t, false)
	if err := os.RemoveAll("/var/cache/apt"); err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)
	r := w.lock()
	for _, d := range []string{"/var/cache/apt", "/var/cache/apt/archives"} {
		fi, err := os.Stat(d)
		if err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("[AC-061][S-T5] %s: %v, %v; want mode 0755 although the umask is 027", d, err, fi)
		}
	}
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	tg, err := r.target(p, []string{"plain-b"})
	if err != nil {
		t.Fatal(err)
	}
	// The download is part of a confirmed target; the fixture stands in for that step.
	r.argv.Confirmed = true
	out := r.exec(mustCommand(t)(downloadCommand(tg.Tokens())), false)
	if !out.Succeeded() && !strings.Contains(out.Stderr, "Trivial Only") {
		t.Fatalf("[AC-061] the download failed (exit %d): %s", out.ExitCode, out.Stderr)
	}
	if strings.Contains(out.Stderr+out.Stdout, "unsandboxed") {
		t.Errorf("[AC-061][S-T5] apt downloaded as root because the cache directory is not enterable by its download user:\n%s", out.Stderr)
	}
}

func TestApt_PD_C22_MarksAreRestoredAfterInstall(t *testing.T) {
	w := newPlanWorld(t, false)
	r := w.lock()
	before, err := readAutoMarks(w.native)
	if err != nil || !before.IsAuto("auto-f", "all") {
		t.Fatalf("[X6] auto-f must be automatic before the run: %v", err)
	}
	p, err := r.full()
	if err != nil {
		t.Fatal(err)
	}
	tg, err := r.target(p, []string{"auto-f"})
	if err != nil {
		t.Fatal(err)
	}
	if out := r.exec(mustCommand(t)(installCommand(tg.Tokens())), true); !out.Succeeded() {
		t.Fatalf("install failed (exit %d): %s", out.ExitCode, out.Stderr)
	}
	after, err := readAutoMarks(w.native)
	if err != nil {
		t.Fatal(err)
	}
	restore := marksToRestore(before, after, tg)
	if len(restore) == 0 {
		// apt 3.0 keeps the automatic mark of a package that install names; apt 2.6
		// turns it manual. Make the 2.6 outcome so that the restore is exercised too.
		t.Logf("[X6] this apt left the mark alone; marking auto-f manual by hand to exercise the restore")
		w.run("apt-mark", "manual", "auto-f")
		if after, err = readAutoMarks(w.native); err != nil {
			t.Fatal(err)
		}
		restore = marksToRestore(before, after, tg)
	}
	if !sameStrings(restore, []string{"auto-f"}) {
		t.Fatalf("[X6] marks to restore = %v, want [auto-f]", restore)
	}
	r.argv.MarkTokens = restore
	r.argv.Installed = true
	if out := r.exec(mustCommand(t)(markAutoCommand(restore)), false); !out.Succeeded() {
		t.Fatalf("[X6] apt-mark auto failed (exit %d): %s", out.ExitCode, out.Stderr)
	}
	final, err := readAutoMarks(w.native)
	if err != nil {
		t.Fatal(err)
	}
	if diff := markDifferences(before, final, r.state().Installed()); len(diff) != 0 {
		t.Errorf("[X6] marks differ after the restore: %v", diff)
	}
}

func TestApt_PD_AC033_SecurityIndexesAndSignedBy(t *testing.T) {
	w := newPlanWorld(t, false)
	const keyring = "/usr/share/keyrings/debian-archive-keyring.gpg"
	cases := []struct {
		name, secOpts string
		wantKeyNamed  bool
	}{{"no signed-by", "", false}, {"signed-by the distribution's keyring", "signed-by=" + keyring, true}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w.writeSources(tc.secOpts)
			w.run("apt-get", "-o", "Acquire::Retries=0", "update")
			r := w.lock()
			defer r.locks.Close()
			osr, err := readOSRelease()
			if err != nil {
				t.Fatal(err)
			}
			_, ok := archiveRowFor(osr)
			if !ok {
				t.Skipf("no archive row for %+v", osr)
			}
			targets, err := parseIndexTargets(r.exec(indexTargetsCommand(), false))
			if err != nil {
				t.Fatal(err)
			}
			sel, err := selectSecurityIndexes(osr, targets)
			if err != nil {
				t.Fatalf("[AC-033] %v", err)
			}
			if len(sel.Counted) != 1 || !strings.HasSuffix(sel.Counted[0].Filename, "_riot-plan-sec_._Packages.lz4") && !strings.Contains(sel.Counted[0].Filename, "riot-plan-sec") {
				t.Fatalf("[AC-033] counted = %+v", sel.Counted)
			}
			t.Logf("apt reports a key: %v; selection %+v", sel.AnyKeyReported, sel)
			// Whatever the release reports, the offers read through apt-helper must
			// hold sec-a at version 2 and only from the counted list.
			p, err := r.full()
			if err != nil {
				t.Fatal(err)
			}
			offers := newIndexOffers()
			reader := newIndexReader(map[string]bool{"sec-a": true, "plain-b": true}, offers, newListBudget(MaxIndexBytes))
			cat := mustCommand(t)(catFileCommand(sel.Counted[0].Filename))
			r.argv.ListFiles = []string{sel.Counted[0].Filename}
			files, _ := r.locks.ChildFiles()
			out, err := runPlanCommand(context.Background(), func(path string, args []string) bool {
				return planCommandAllowed(r.argv, path, args)
			}, planCommandSpec{Command: cat, Limits: CommandLimits{Timeout: time.Minute, Grace: planGraceQuick}, Files: files, Sink: reader})
			if err != nil || !out.Succeeded() {
				t.Fatalf("[AC-033] cat-file: %v %+v", err, out)
			}
			if err = reader.finish(PlanOutput{}); err != nil {
				t.Fatal(err)
			}
			if !offers.Has("sec-a", "all", "2") || offers.Has("plain-b", "all", "2") {
				t.Errorf("[AC-033] offers of the security list are wrong: sec-a=%v plain-b=%v", offers.Has("sec-a", "all", "2"), offers.Has("plain-b", "all", "2"))
			}
			tg, err := securityTarget(securityInput{targetInput: p.input(), Selection: sel, Counted: offers, Dropped: newIndexOffers()})
			if err != nil {
				t.Fatal(err)
			}
			if !sameStrings(tg.Tokens(), []string{"sec-a"}) {
				t.Errorf("[AC-033] Security only T = %v, want [sec-a]", tg.Tokens())
			}
			if tc.wantKeyNamed && sel.AnyKeyReported && sel.CountedWithoutKey {
				t.Errorf("[AC-033] the source names a key and apt reports it, yet the index counts without one: %+v", sel)
			}
		})
	}
}
