package planrun

// Added by QA Engineer (PATCH-DASH-001 slice 9). Tests of the worker over a scripted
// host whose world is generated, so the boundaries of the design (110 and 111
// packages, 100 and 101 left-out names), the early refusals of C18, C31 and C34, a
// held family member (C17) and the texts of a result can be driven exactly.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

type pkg struct {
	name, before, after string
	held                bool
	security            bool // the security list offers "after"
	inP                 bool // the proof (second simulation) installs it
	upgradable          bool // apt's plan F upgrades it
}

// qaWorld is a scripted host built from a list of packages.
type qaWorld struct {
	*world
	pkgs       []pkg
	aptConfig  string                  // replaces the recorded apt-config dump when set
	extraP     string                  // extra "Inst" lines in the proof, to make it differ from T
	extraNew   int                     // how many of them are new packages (for the summary line)
	list       string                  // replaces the generated security list when set
	osRelease  string                  // replaces the os-release text when set
	aptVer     string                  // the installed version of apt, 3.0.4 when empty
	lockErr    error                   // TakeLocks fails with it when set
	jump       time.Duration           // added to the clock once the install ran
	refresh2   *maintenance.PlanOutput // the answer of a refresh after the install, when set
	installErr error                   // the install command cannot be started when set
	checkErr   error                   // the apt-get check after the install cannot be run when set
}

func (q *qaWorld) Now() time.Time {
	if q.installed {
		return q.world.now.Add(q.jump)
	}
	return q.world.now
}

func (q *qaWorld) TakeLocks(ctx context.Context) (maintenance.HostLocks, error) {
	if q.lockErr != nil {
		return nil, q.lockErr
	}
	return q.world.TakeLocks(ctx)
}

func (q *qaWorld) ReadText(f maintenance.HostFile) (string, error) {
	if f == maintenance.HostOSRelease && q.osRelease != "" {
		return q.osRelease, nil
	}
	return q.world.ReadText(f)
}

func newQAWorld(t *testing.T, pkgs []pkg) *qaWorld {
	return &qaWorld{world: newWorld(t), pkgs: pkgs}
}

func (q *qaWorld) rows(after bool) string {
	var b strings.Builder
	apt := q.aptVer
	if apt == "" {
		apt = "3.0.4"
	}
	b.WriteString("apt\tamd64\t" + apt + "\tinstall\tinstalled\ndpkg\tamd64\t1.22.22\tinstall\tinstalled\n")
	for _, p := range q.pkgs {
		v, want := p.before, "install"
		if p.held {
			want = "hold"
		}
		if after && p.inP {
			v = p.after
		}
		fmt.Fprintf(&b, "%s\tall\t%s\t%s\tinstalled\n", p.name, v, want)
	}
	return b.String()
}

const plainHead = "Reading package lists...\nBuilding dependency tree...\nReading state information...\n"

func (q *qaWorld) plan(only func(pkg) bool, extra string, newPkgs int) string {
	var names, inst, conf strings.Builder
	n := 0
	line := "  "
	for _, p := range q.pkgs {
		if !p.upgradable || (only != nil && !only(p)) {
			continue
		}
		n++
		if len(line)+len(p.name)+1 > 76 {
			names.WriteString(line + "\n")
			line = "  "
		}
		line += p.name + " "
		src := "Debian:13.8/stable"
		if p.security {
			src = "Debian-Security:13/stable-security"
		}
		fmt.Fprintf(&inst, "Inst %s [%s] (%s %s [all])\n", p.name, p.before, p.after, src)
		fmt.Fprintf(&conf, "Conf %s (%s %s [all])\n", p.name, p.after, src)
	}
	names.WriteString(line + "\n")
	newBlock := ""
	if newPkgs > 0 {
		newBlock = "The following NEW packages will be installed:\n  helper-lib\n"
	}
	return plainHead + newBlock + "The following packages will be upgraded:\n" + names.String() +
		fmt.Sprintf("%d upgraded, %d newly installed, 0 to remove and 0 not upgraded.\n", n, newPkgs) + inst.String() + extra + conf.String()
}

func (q *qaWorld) secList() string {
	if q.list != "" {
		return q.list
	}
	var b strings.Builder
	for _, p := range q.pkgs {
		if p.security {
			fmt.Fprintf(&b, "Package: %s\nVersion: %s\nArchitecture: all\nFilename: ./%s_%s_all.deb\nSize: 652\n\n", p.name, p.after, p.name, p.after)
		}
	}
	if b.Len() == 0 {
		return noneList
	}
	return b.String()
}

func (q *qaWorld) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	for _, f := range cmd.Files() {
		_ = f.Close()
	}
	w := q.world
	if !cmd.Sealed() {
		w.t.Errorf("a command that no section built reached the host")
	}
	w.now = w.now.Add(time.Second)
	key := cmd.Path() + " " + strings.Join(cmd.Args(), " ")
	w.ran = append(w.ran, key)
	if w.cancel != nil && ctx.Err() != nil {
		w.late = append(w.late, key)
		return maintenance.PlanOutput{Interrupted: true}, ctx.Err()
	}
	if w.cancelAt > 0 && len(w.ran) == w.cancelAt {
		w.cancel()
		return maintenance.PlanOutput{Interrupted: true}, nil
	}
	args, path := strings.Join(cmd.Args(), " "), cmd.Path()
	reply := func(o maintenance.PlanOutput) (maintenance.PlanOutput, error) {
		if sink := cmd.Sink(); sink != nil {
			_, _ = io.WriteString(sink, o.Stdout)
			o.Stdout = ""
		}
		return o, nil
	}
	switch {
	case strings.HasSuffix(path, "apt-config"):
		if q.aptConfig != "" {
			return reply(maintenance.PlanOutput{Stdout: q.aptConfig})
		}
		return reply(maintenance.PlanOutput{Stdout: recording(w.t, "aptconfig_image.stdout")})
	case strings.HasSuffix(path, "/dpkg") && strings.Contains(args, "--print-architecture"):
		return reply(maintenance.PlanOutput{Stdout: "amd64\n"})
	case strings.HasSuffix(path, "/dpkg"):
		return reply(maintenance.PlanOutput{})
	case strings.HasSuffix(path, "dpkg-query"):
		return reply(maintenance.PlanOutput{Stdout: q.rows(w.installed)})
	case strings.HasSuffix(path, "apt-helper"):
		return reply(maintenance.PlanOutput{Stdout: q.secList()})
	case strings.HasSuffix(path, "apt-mark"):
		return reply(maintenance.PlanOutput{})
	case strings.HasSuffix(path, "apt-get"):
		switch {
		case strings.HasSuffix(args, " update"):
			if w.installed && q.refresh2 != nil {
				return reply(*q.refresh2)
			}
			return reply(w.refresh)
		case strings.HasSuffix(args, "dist-upgrade"):
			return reply(maintenance.PlanOutput{Stdout: q.plan(nil, "", 0)})
		case strings.Contains(args, "indextargets"):
			return reply(maintenance.PlanOutput{Stdout: recording(w.t, "indextargets.stdout")})
		case strings.Contains(args, "--download-only"):
			return reply(w.downloadOut)
		case strings.HasPrefix(args, "-s ") && strings.Contains(args, " install "):
			return reply(maintenance.PlanOutput{Stdout: q.plan(func(p pkg) bool { return p.inP }, q.extraP, q.extraNew)})
		case strings.Contains(args, "--trivial-only") && strings.Contains(args, " install "):
			if q.installErr != nil {
				return maintenance.PlanOutput{}, q.installErr
			}
			w.installed = true
			return reply(w.installOut)
		case strings.HasSuffix(args, " check"):
			if q.checkErr != nil && w.installed {
				return maintenance.PlanOutput{}, q.checkErr
			}
			return reply(w.checkOut)
		}
	}
	w.t.Errorf("no scripted reply for %s", key)
	return maintenance.PlanOutput{}, fmt.Errorf("unscripted command")
}

func (q *qaWorld) run(t *testing.T) (maintenance.PlanRecord, error, *memStore) {
	t.Helper()
	worker, store, _ := newWorker(t, q.world)
	worker.Host = q
	rec, err := worker.Run(context.Background(), request())
	return rec, err, store
}

func secPkgs(n int) []pkg {
	out := make([]pkg, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, pkg{name: fmt.Sprintf("sec-%03d", i), before: "1", after: "2", security: true, inP: true, upgradable: true})
	}
	return out
}

func kernelPkgs(n int) []pkg {
	out := make([]pkg, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, pkg{name: fmt.Sprintf("linux-image-6.1.%d-1-amd64", i), before: "1", after: "2", security: true, upgradable: true})
	}
	return out
}

func (w *world) changed() bool { return w.did("--trivial-only") || w.did("--download-only") }

// Covers AC-070 (C27): 110 packages are installed, 111 are refused with R16 before
// any download, and the text names the number and the limit.
func TestRun_PD_AC070_QA_TheLimitOf110PackagesHoldsThroughTheWorker(t *testing.T) {
	t.Run("110 packages are installed", func(t *testing.T) {
		q := newQAWorld(t, secPkgs(110))
		rec, err, _ := q.run(t)
		if err != nil || rec.Result != maintenance.PlanResultInstalled || len(rec.Plan) != 110 {
			t.Fatalf("[AC-070] result %q refusal %q err %v plan %d\n%s", rec.Result, rec.Refusal, err, len(rec.Plan), rec.Summary)
		}
	})
	t.Run("111 packages are refused before the download", func(t *testing.T) {
		q := newQAWorld(t, secPkgs(111))
		rec, err, _ := q.run(t)
		if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPlanUnverified {
			t.Fatalf("[AC-070] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
		}
		if q.changed() {
			t.Errorf("[AC-070] a download or install started for 111 packages: %v", q.ran)
		}
		if !strings.Contains(rec.Summary, "111") || !strings.Contains(rec.Summary, "110") {
			t.Errorf("[AC-070] the text must name the number and the limit: %q", rec.Summary)
		}
		if q.locks.opened != q.locks.closed {
			t.Errorf("[AC-070] locks opened %d closed %d", q.locks.opened, q.locks.closed)
		}
	})
}

// Covers AC-057 and the duty "at most 100 left-out names in the record": the count
// is exact, the names stop at 100, the record is valid and the result is a notice.
func TestRun_PD_AC057_QA_LeftOutNamesStopAtOneHundredAndTheCountIsExact(t *testing.T) {
	for _, n := range []int{100, 101} {
		t.Run(fmt.Sprintf("%d left out", n), func(t *testing.T) {
			q := newQAWorld(t, kernelPkgs(n))
			rec, err, store := q.run(t)
			if err != nil || rec.Result != maintenance.PlanResultNothing {
				t.Fatalf("[AC-057] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
			}
			if rec.LeftOutCount != n {
				t.Errorf("[AC-057] count %d, want %d", rec.LeftOutCount, n)
			}
			if want := min(n, maintenance.MaxLeftOutNames); len(rec.LeftOutNames) != want {
				t.Errorf("[AC-057] %d names kept, want %d", len(rec.LeftOutNames), want)
			}
			if store.final == nil {
				t.Error("[AC-057] the record was not accepted by the store")
			}
			if got := strings.Count(rec.Summary, "linux-image-"); got != models.MaxRefusalNames || !strings.Contains(rec.Summary, fmt.Sprintf("and %d more", n-models.MaxRefusalNames)) {
				t.Errorf("[AC-057] a message lists at most %d names, then \"and N more\": %d names in %q", models.MaxRefusalNames, got, rec.Summary)
			}
			if strings.Contains(rec.Summary, "No security updates are available") {
				t.Errorf("[AC-077] %d left out must never read as none available: %q", n, rec.Summary)
			}
		})
	}
}

// Covers AC-033 and AC-077 (C19): a proven "none" says so, a left-out update is named.
func TestRun_PD_AC033_QA_ProvenNoneIsStatedAndNeverBesideALeftOutUpdate(t *testing.T) {
	q := newQAWorld(t, []pkg{{name: "plain-b", before: "1", after: "2", upgradable: true}})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultNothing || rec.LeftOutCount != 0 || rec.ListsDropped != 0 {
		t.Fatalf("[AC-033] result %q left %d dropped %d err %v", rec.Result, rec.LeftOutCount, rec.ListsDropped, err)
	}
	if !strings.HasPrefix(rec.Summary, "Nothing to do. No security updates are available.") {
		t.Errorf("[AC-033] a proven none must say so: %q", rec.Summary)
	}
	if q.changed() {
		t.Errorf("[AC-033] nothing to do must run no download or install: %v", q.ran)
	}

	k := newQAWorld(t, kernelPkgs(1))
	rec, err, _ = k.run(t)
	if err != nil || rec.Result != maintenance.PlanResultNothing || rec.LeftOutCount != 1 {
		t.Fatalf("[AC-077] result %q left %d err %v", rec.Result, rec.LeftOutCount, err)
	}
	if strings.Contains(rec.Summary, "No security updates are available") || !strings.Contains(rec.Summary, "linux-image-6.1.1-1-amd64") || !strings.HasPrefix(rec.Summary, "1 security update was not installed. Use Patch everything.") {
		t.Errorf("[AC-077] a left-out update must be named and nothing may be called none: %q", rec.Summary)
	}
}

// Covers AC-076 (C18): a dpkg journal that is not empty refuses before the refresh.
func TestRun_PD_AC076_QA_AJournalBeforeTheRunRefusesBeforeAnyCommandThatChanges(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.journal = true
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPackageStateBroke {
		t.Fatalf("[AC-076] result %q refusal %q err %v", rec.Result, rec.Refusal, err)
	}
	for _, k := range q.ran {
		if strings.HasSuffix(k, " update") || strings.Contains(k, "--trivial-only") || strings.Contains(k, "--download-only") {
			t.Errorf("[AC-076] a command that changes something ran: %s", k)
		}
	}
	if q.locks.opened != 0 {
		t.Errorf("[AC-076] no lock may be taken")
	}
}

// Covers AC-033 (C31): a security list that is cut inside a stanza is R13.
func TestRun_PD_AC033_QA_AnUnfinishedListRefusesWithR13AndInstallsNothing(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.list = "Package: sec-001\nVersion: 2\nArchitecture: all\nFilename: ./sec-001_2_all.deb\nSize: 65"
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedSecurityUnknown {
		t.Fatalf("[AC-033] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if q.changed() {
		t.Errorf("[AC-033] an unfinished list must install nothing: %v", q.ran)
	}
	if !strings.HasPrefix(rec.Summary, models.RefusalMessage(models.RefusedSecurityUnknown, 0, nil)+"\nReason: ") {
		t.Errorf("[AC-033] the text of R13 is the FRD text: %q", rec.Summary)
	}
}

// Covers AC-061 (C34): a moved apt directory refuses with R16 and installs nothing.
func TestRun_PD_AC061_QA_AMovedListsDirectoryRefusesWithR16(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	dump := recording(t, "aptconfig_image.stdout")
	q.aptConfig = strings.Replace(dump, `Dir::State::lists "lists/";`, `Dir::State::lists "elsewhere/";`, 1)
	if q.aptConfig == dump {
		t.Fatal("the recording has no Dir::State::lists line")
	}
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPlanUnverified {
		t.Fatalf("[AC-061] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if q.changed() {
		t.Errorf("[AC-061] a moved directory must install nothing: %v", q.ran)
	}
}

// Covers AC-075 (C17): a held member keeps its whole family out and both are named.
func TestRun_PD_AC075_QA_AHeldFamilyMemberLeavesTheFamilyOutThroughTheWholeRun(t *testing.T) {
	q := newQAWorld(t, []pkg{
		{name: "sec-a", before: "1", after: "2", security: true, inP: true, upgradable: true},
		{name: "zfsutils-linux", before: "1", after: "2", security: true, upgradable: true},
		{name: "zfs-dkms", before: "1", after: "2", security: true, held: true},
	})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-075] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if len(rec.Plan) != 1 || rec.Plan[0].Token != "sec-a" {
		t.Errorf("[AC-075] only sec-a may be installed: %+v", rec.Plan)
	}
	left := strings.Join(rec.LeftOutNames, " ")
	if !strings.Contains(left, "zfsutils-linux") || !strings.Contains(left, "zfs-dkms") {
		t.Errorf("[AC-075] the held member and the family must be named: %v", rec.LeftOutNames)
	}
	if !strings.Contains(rec.Summary, "zfs-dkms") {
		t.Errorf("[AC-075] the result text must name the held member: %q", rec.Summary)
	}
}

// Covers AC-045 (R11): a proof that needs another package is refused, names it, and
// installs nothing.
func TestRun_PD_AC045_QA_AProofThatNeedsAnotherPackageIsRefusedAndNamesIt(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.extraP, q.extraNew = "Inst helper-lib (3 Debian:13.8/stable [all])\n", 1
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedNeedsOthers {
		t.Fatalf("[AC-045] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "helper-lib") {
		t.Errorf("[AC-045] the refusal must name the package: %q", rec.Summary)
	}
	if q.did("--download-only") || q.did("--trivial-only") {
		t.Errorf("[AC-045] nothing may be downloaded or installed: %v", q.ran)
	}
}

// Covers AC-060 (SEC-001, C2): the three package commands carry names only. No version,
// suite, path, option or removal sign follows the verb, and the options of the host's
// own apt are never overridden by -y or -qq.
func TestRun_PD_AC060_QA_OnlyPlainNamesReachAptAfterTheVerb(t *testing.T) {
	q := newQAWorld(t, append(secPkgs(3), kernelPkgs(2)...))
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	seen := 0
	for _, k := range q.ran {
		if !strings.Contains(k, "apt-get") || !strings.Contains(k, " install ") {
			continue
		}
		seen++
		for _, bad := range []string{" -y", " -qq", "--yes", "--allow-downgrades", "--force-yes"} {
			if strings.Contains(k, bad) {
				t.Errorf("[AC-060] %q in %s", bad, k)
			}
		}
		verb := strings.LastIndex(k, " install ")
		names := strings.Fields(k[verb+len(" install "):])
		if len(names) > 0 && names[0] == "--" {
			names = names[1:]
		}
		if len(names) != 3 {
			t.Errorf("[AC-060] %d operands after install, want the 3 planned names: %v", len(names), names)
		}
		for _, n := range names {
			if !maintenance.ValidToken(n) || strings.ContainsAny(n, "=/") || strings.HasPrefix(n, "-") || strings.HasSuffix(n, "+") {
				t.Errorf("[AC-060] operand %q is not a plain package token in %s", n, k)
			}
			if !strings.HasPrefix(n, "sec-") {
				t.Errorf("[AC-031] operand %q is not a security package", n)
			}
		}
	}
	if seen != 3 {
		t.Errorf("[AC-060] %d commands carry an install verb, want 3 (proof, download, install)", seen)
	}
}

// Covers AC-033 (R13, "no archive row"): a host without a recognised security archive
// is refused with R13 after its lists are refreshed, and nothing is installed.
func TestRun_PD_AC033_QA_ARaspbianHostHasNoSecurityArchiveAndIsRefusedWithR13(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.osRelease = "ID=raspbian\nVERSION_CODENAME=trixie\n"
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedSecurityUnknown {
		t.Fatalf("[AC-033] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if q.changed() {
		t.Errorf("[AC-033] nothing may be downloaded or installed: %v", q.ran)
	}
}

// Covers AC-033 (C23, SEC-021): on apt 2.x the result says that this apt does not
// report signing keys, and does not blame the source.
func TestRun_PD_AC033_QA_OldAptSaysItDoesNotReportKeysAndDoesNotBlameTheSource(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.aptVer = "2.6.1"
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-033] result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "this apt version does not report signing keys") || strings.Contains(rec.Summary, "not named in the apt source") {
		t.Errorf("[AC-033] apt 2.6 must say it reports no keys and not blame the source: %q", rec.Summary)
	}
	q3 := newQAWorld(t, secPkgs(1))
	rec, _, _ = q3.run(t)
	if !strings.Contains(rec.Summary, "signing key not named in the apt source") {
		t.Errorf("[AC-033] apt 3 without a key says so: %q", rec.Summary)
	}
}

// Covers AC-077 (rebuilt packages): an installed package rebuilt by the Raspberry Pi
// repository cannot be compared, so "none" reads "for the packages that could be compared".
func TestRun_PD_AC077_QA_RebuiltPackagesAreCountedAndChangeTheNoneSentence(t *testing.T) {
	q := newQAWorld(t, []pkg{{name: "sec-r", before: "2+rpt1", after: "1", security: true}})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultNothing {
		t.Fatalf("[AC-077] result %q err %v\n%s", rec.Result, err, rec.Summary)
	}
	if rec.NotCompared != 1 {
		t.Errorf("[AC-077] not compared %d, want 1", rec.NotCompared)
	}
	if !strings.Contains(rec.Summary, "Nothing to do. No security updates are available for the packages that could be compared.") {
		t.Errorf("[AC-077] the none sentence must carry the limit: %q", rec.Summary)
	}
}

// Covers AC-079 (S8-01): the proof of an install confirms only while the section that
// made it is open. After Close, and for another section, it confirms nothing.
func TestRun_PD_AC079_QA_AProofConfirmsOnlyWhileItsSectionIsOpen(t *testing.T) {
	drive := func(t *testing.T) (*maintenance.Section, *maintenance.VerifiedInstall) {
		t.Helper()
		q := newQAWorld(t, secPkgs(2))
		ctx := context.Background()
		cfg := maintenance.SectionConfig{PackageLimit: maintenance.PlanPackageLimit, End: q.now.Add(maintenance.PlanRunBudget),
			SavePlan: func(maintenance.PlanView) error { return nil }, Classify: collectors.ClassifyPackage, Compare: collectors.CompareDebVersion}
		sec, err := maintenance.OpenSection(ctx, q, cfg)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := sec.ReadState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		fp, err := sec.PlanFull(ctx, cs)
		if err != nil {
			t.Fatal(err)
		}
		lists, err := sec.ReadSecurityLists(ctx, fp)
		if err != nil {
			t.Fatal(err)
		}
		target, err := sec.TargetSecurity(ctx, lists)
		if err != nil {
			t.Fatal(err)
		}
		confirmed, err := sec.Prove(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		downloaded, err := sec.Download(ctx, confirmed)
		if err != nil {
			t.Fatal(err)
		}
		attempt, err := sec.Install(ctx, downloaded)
		if err != nil {
			t.Fatal(err)
		}
		verified, err := sec.Verify(ctx, attempt)
		if err != nil || verified == nil {
			t.Fatalf("verify: %v", err)
		}
		return sec, verified
	}
	sec, verified := drive(t)
	if !sec.ConfirmsInstall(verified) {
		t.Fatal("[AC-079] an open section must confirm its own proof")
	}
	other, _ := drive(t)
	if other.ConfirmsInstall(verified) {
		t.Error("[AC-079] a section confirmed the proof of another section")
	}
	if err := sec.Close(); err != nil {
		t.Fatal(err)
	}
	if sec.ConfirmsInstall(verified) {
		t.Error("[AC-079] a closed section confirmed a proof: \"installed\" could be written after the locks are gone")
	}
	_ = other.Close()
}

// Covers AC-061 (R6 from root): another program that holds the package manager refuses
// the run with the root text of R6, after the refresh and before any package command.
func TestRun_PD_AC061_QA_ABusyPackageManagerIsR6WithTheRootText(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.lockErr = &maintenance.Refusal{Code: maintenance.PlanRefuseBusy, Detail: "another package program holds /var/lib/dpkg/lock-frontend"}
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedBusy {
		t.Fatalf("[AC-061] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if rec.Summary != "Nothing was installed. Another package operation is running on this host." {
		t.Errorf("[AC-061] R6 from root has its own FRD text: %q", rec.Summary)
	}
	if q.changed() {
		t.Errorf("[AC-061] nothing may be downloaded or installed: %v", q.ran)
	}
}

func (q *qaWorld) indexOf(substr string, not string) int {
	for i, k := range q.ran {
		if strings.Contains(k, substr) && (not == "" || !strings.Contains(k, not)) {
			return i + 1
		}
	}
	return 0
}

// Covers AC-077 and AC-063: a stop while the install runs is an interruption whose text
// says that packages may have changed. It is never a refusal and never "installed".
func TestRun_PD_AC077_QA_AStopDuringTheInstallSaysPackagesMayHaveChanged(t *testing.T) {
	probe := newQAWorld(t, secPkgs(1))
	probe.run(t)
	at := probe.indexOf("--trivial-only", "--download-only")
	if at == 0 {
		t.Fatal("the probe run has no install command")
	}
	q := newQAWorld(t, secPkgs(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q.cancelAt, q.cancel = at, cancel
	worker, store, _ := newWorker(t, q.world)
	worker.Host = q
	rec, err := worker.Run(ctx, request())
	if err == nil || store.final == nil {
		t.Fatalf("[AC-077] a stopped install ends the unit with an error and a final record: %v", err)
	}
	if rec.Outcome != "interrupted" || rec.Result != "" || rec.Refusal != "" {
		t.Errorf("[AC-077] outcome %q result %q refusal %q, want interrupted and nothing else", rec.Outcome, rec.Result, rec.Refusal)
	}
	if !strings.Contains(rec.Summary, "Packages may have changed") || strings.Contains(rec.Summary, "Nothing was installed") || !strings.Contains(rec.Summary, "marked as manually installed") || strings.Contains(rec.Summary, "Use Check now to see") {
		t.Errorf("[AC-077] after the install started the text must not say that nothing was installed: %q", rec.Summary)
	}
}

// Covers AC-077: a stop before the install is an interruption, not a refusal, and the
// text says that nothing was installed.
func TestRun_PD_AC077_QA_AStopBeforeTheInstallIsAnInterruptionNotARefusal(t *testing.T) {
	for _, at := range []int{2, 4, 6} {
		q := newQAWorld(t, secPkgs(1))
		ctx, cancel := context.WithCancel(context.Background())
		q.cancelAt, q.cancel = at, cancel
		worker, store, _ := newWorker(t, q.world)
		worker.Host = q
		rec, err := worker.Run(ctx, request())
		cancel()
		if err == nil || store.final == nil {
			t.Fatalf("[AC-077] stop at %d: error %v, final %v", at, err, store.final != nil)
		}
		if rec.Outcome != "interrupted" || rec.Refusal != "" || rec.Result != "" {
			t.Errorf("[AC-077] stop at %d (%s): outcome %q result %q refusal %q", at, q.ran[at-1], rec.Outcome, rec.Result, rec.Refusal)
		}
		if !strings.Contains(rec.Summary, "Nothing was installed") {
			t.Errorf("[AC-077] stop at %d: %q", at, rec.Summary)
		}
	}
}

// Covers AC-070: the one refresh after the run needs at least 7 of the 30 minutes. With
// less left it is skipped, the run is still installed, and the record says why.
func TestRun_PD_AC070_QA_NoSecondRefreshWithLessThanSevenMinutesLeft(t *testing.T) {
	updates := func(q *qaWorld) int {
		n := 0
		for _, k := range q.ran {
			if strings.HasSuffix(k, " update") {
				n++
			}
		}
		return n
	}
	late := newQAWorld(t, secPkgs(1))
	late.fpAfterInstall, late.jump = "fp2", 25*time.Minute
	rec, err, _ := late.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-070] result %q err %v", rec.Result, err)
	}
	if updates(late) != 1 || !strings.Contains(rec.Output, "too little time") {
		t.Errorf("[AC-070] 5 minutes left: %d refreshes, output %q", updates(late), rec.Output)
	}
	early := newQAWorld(t, secPkgs(1))
	early.fpAfterInstall, early.jump = "fp2", 20*time.Minute
	rec, err, _ = early.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled || updates(early) != 2 {
		t.Errorf("[AC-070] 10 minutes left: result %q err %v, %d refreshes, want 2", rec.Result, err, updates(early))
	}
}

// Covers AC-032: of a normal, a held and a kernel security update only the normal one is
// installed; the other two are counted and named with their reason.
func TestRun_PD_AC032_QA_OnlyTheNormalPackageIsInstalledTheHeldAndTheKernelAreNamed(t *testing.T) {
	q := newQAWorld(t, []pkg{
		{name: "sec-a", before: "1", after: "2", security: true, inP: true, upgradable: true},
		{name: "held-b", before: "1", after: "2", security: true, held: true},
		{name: "linux-image-6.1.0-1-amd64", before: "1", after: "2", security: true, upgradable: true},
	})
	rec, err, _ := q.run(t)
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("[AC-032] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if len(rec.Plan) != 1 || rec.Plan[0].Token != "sec-a" {
		t.Errorf("[AC-032] only sec-a may be installed: %+v", rec.Plan)
	}
	if rec.LeftOutCount != 2 || strings.Join(rec.LeftOutNames, " ") != "held-b linux-image-6.1.0-1-amd64" {
		t.Errorf("[AC-032] left out %d %v", rec.LeftOutCount, rec.LeftOutNames)
	}
	if !strings.Contains(rec.Summary, "held: held-b") || !strings.Contains(rec.Summary, "kernel/GPU: linux-image-6.1.0-1-amd64") {
		t.Errorf("[AC-032] each reason must be named with its package: %q", rec.Summary)
	}
}

// Covers AC-040 and AC-052 (refresh fails halfway, after the run): the second refresh is
// strict too. A failure puts the list times back and the run stays installed.
func TestRun_PD_AC040_QA_AFailedPostRunRefreshPutsTheListTimesBackAndKeepsTheResult(t *testing.T) {
	for name, out := range map[string]maintenance.PlanOutput{
		"exit 100":                  {ExitCode: 100, Stderr: "E: failed"},
		"exit 0 with Err on stdout": {Stdout: "Err:1 file:/srv/main ./ InRelease\n  failed\n"},
		"exit 0 with a warning":     {Stderr: "W: Failed to fetch file:/srv/main\n"},
	} {
		t.Run(name, func(t *testing.T) {
			q := newQAWorld(t, secPkgs(1))
			q.fpAfterInstall = "fp2"
			bad := out
			q.refresh2 = &bad
			worker, _, ages := newWorker(t, q.world)
			worker.Host = q
			rec, err := worker.Run(context.Background(), request())
			if err != nil || rec.Result != maintenance.PlanResultInstalled {
				t.Fatalf("[AC-040] result %q err %v\n%s", rec.Result, err, rec.Summary)
			}
			if ages.restored != 1 || ages.touched != 1 {
				t.Errorf("[AC-040] the failed second refresh must put the list times back and not touch the stamp: restored %d touched %d", ages.restored, ages.touched)
			}
		})
	}
}

// slowReads makes the commands of one step slow: the clock moves on by extra for each
// command whose path or arguments match.
type slowReads struct {
	*qaWorld
	match func(path, args string) bool
	extra time.Duration
}

func (h *slowReads) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	if h.match(cmd.Path(), strings.Join(cmd.Args(), " ")) {
		h.world.now = h.world.now.Add(h.extra)
	}
	return h.qaWorld.Run(ctx, cmd)
}

// Covers AC-070 and S9-11 (the step after the refresh): the reads of the state under
// the locks share one deadline of 15 seconds. Three reads of 7 seconds each end in
// R16 before anything is planned, downloaded or installed.
func TestRun_PD_AC070_QA_TheReadsUnderTheLocksShareOneDeadline(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	h := &slowReads{qaWorld: q, extra: 7 * time.Second, match: func(path, args string) bool {
		return q.did(" update") && !q.world.installed && (strings.HasSuffix(path, "apt-config") || strings.HasSuffix(path, "dpkg-query") || strings.HasSuffix(path, "/dpkg"))
	}}
	worker, store, _ := newWorker(t, q.world)
	worker.Host = h
	rec, err := worker.Run(context.Background(), request())
	if err != nil || rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPlanUnverified {
		t.Fatalf("[AC-070] result %q refusal %q err %v\n%s", rec.Result, rec.Refusal, err, rec.Summary)
	}
	if q.changed() || store.final == nil {
		t.Errorf("[AC-070] a slow state read must stop before the download: %v", q.ran)
	}
}

// Covers AC-029 and S9-12: an install that cannot be started is failed, never installed
// and never "nothing was installed": the text says that the install could not be run.
func TestRun_PD_AC029_QA_AnInstallThatCannotBeStartedIsFailedAndSaysSo(t *testing.T) {
	q := newQAWorld(t, secPkgs(1))
	q.installErr = fmt.Errorf("fork failed")
	rec, err, _ := q.run(t)
	if err == nil || rec.Result != maintenance.PlanResultFailed || rec.Step != models.PatchStepInstallFailed {
		t.Fatalf("[AC-029] result %q step %q err %v\n%s", rec.Result, rec.Step, err, rec.Summary)
	}
	if !strings.Contains(rec.Summary, "the install could not be run") || strings.Contains(rec.Summary, "did not finish in time") {
		t.Errorf("[AC-029] %q", rec.Summary)
	}
}

// Covers AC-049 (round 3): the text of a failed proof tells a check that did not finish
// (timed out, was stopped, could not be run) from a check that ran and failed. Only the
// first says that the packages were installed and lists them; the second never claims
// that the check did not finish.
func TestRun_PD_AC049_QA_AnUnfinishedCheckIsToldFromAFailedCheckThroughTheWorker(t *testing.T) {
	cases := []struct {
		name       string
		out        maintenance.PlanOutput
		err        error
		unfinished bool
	}{
		{"timed out", maintenance.PlanOutput{TimedOut: true}, nil, true},
		{"stopped", maintenance.PlanOutput{Interrupted: true}, nil, true},
		{"could not be run", maintenance.PlanOutput{}, fmt.Errorf("fork failed"), true},
		{"ran and failed", maintenance.PlanOutput{ExitCode: 100, Stderr: "E: Unmet dependencies"}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := newQAWorld(t, secPkgs(1))
			q.checkOut, q.checkErr = c.out, c.err
			rec, err, _ := q.run(t)
			if err == nil || rec.Step != models.PatchStepVerifyFailed || rec.Result == maintenance.PlanResultInstalled {
				t.Fatalf("[AC-049] result %q step %q err %v\n%s", rec.Result, rec.Step, err, rec.Summary)
			}
			said := strings.Contains(rec.Summary, "the check afterwards did not finish")
			if said != c.unfinished {
				t.Errorf("[AC-049] a check that %s: \"did not finish\" is %v, want %v: %q", c.name, said, c.unfinished, rec.Summary)
			}
			if c.unfinished && !strings.Contains(rec.Summary, "sec-001 1 -> 2") {
				t.Errorf("[AC-049] the installed packages must be listed: %q", rec.Summary)
			}
		})
	}
}
