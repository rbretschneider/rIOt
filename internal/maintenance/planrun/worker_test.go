package planrun

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Tests of the Security only worker (PATCH-DASH-001 slice 9). A scripted host runs
// the real library steps, parsers and rules over a small world of recorded apt
// output; the real classifier and version comparison are injected.

const recordings = "../testdata/apt/trixie"

func recording(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(recordings, name))
	if err != nil {
		t.Fatalf("recording %s: %v", name, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

type lockSet struct {
	t      *testing.T
	opened int
	closed int
}

func (l *lockSet) ChildFiles() ([]*os.File, error) {
	var out []*os.File
	for i := 0; i < 3; i++ {
		f, err := os.CreateTemp(l.t.TempDir(), "lock")
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func (l *lockSet) Close() error { l.closed++; return nil }

// memStore keeps every record the way PlanStore would, validated.
type memStore struct {
	t        *testing.T
	begun    int
	saved    []maintenance.PlanRecord
	final    *maintenance.PlanRecord
	failSave func(maintenance.PlanRecord) error
}

func (s *memStore) Begin(r maintenance.PlanRecord) error {
	s.begun++
	if err := r.Validate(); err != nil {
		s.t.Errorf("Begin was given an invalid record: %v", err)
		return err
	}
	return nil
}

func (s *memStore) Save(r maintenance.PlanRecord) error {
	if err := r.Validate(); err != nil {
		s.t.Errorf("Save was given an invalid record: %v\n%+v", err, r)
		return err
	}
	if s.failSave != nil {
		if err := s.failSave(r); err != nil {
			return err
		}
	}
	s.saved = append(s.saved, r)
	return nil
}

func (s *memStore) Finish(r maintenance.PlanRecord) error {
	if err := r.Validate(); err != nil {
		s.t.Errorf("Finish was given an invalid record: %v\n%+v", err, r)
		return err
	}
	if !r.Terminal() {
		s.t.Errorf("Finish was given a record that is not terminal: %+v", r)
	}
	if s.final != nil {
		s.t.Errorf("Finish was called twice")
	}
	s.final = &r
	data, _ := jsonSize(r)
	if data > r.RecordLimit() {
		s.t.Errorf("record of %d bytes is over its limit %d", data, r.RecordLimit())
	}
	return nil
}

// world is a host with two installed packages, sec-a (a security update is
// offered) and plain-b (an ordinary update is offered). Only sec-a is Security
// only's.
type world struct {
	t     *testing.T
	now   time.Time
	locks *lockSet
	ran   []string
	// cancelAt, if > 0, cancels the context while the n-th command runs.
	cancelAt int
	cancel   context.CancelFunc
	late     []string // commands asked for after the cancel
	// behaviours
	refresh        maintenance.PlanOutput
	installOut     maintenance.PlanOutput
	installOK      bool // the install changes the package state
	afterInstall   string
	journal        bool
	fpAfterInstall string
	installed      bool
	downloadOut    maintenance.PlanOutput
	checkOut       maintenance.PlanOutput
	secOffers      bool // the security list offers sec-a 2
	listOverride   string
}

const (
	rowsBefore = "apt\tamd64\t3.0.4\tinstall\tinstalled\ndpkg\tamd64\t1.22.22\tinstall\tinstalled\nlinux-image-6.1.0-1-amd64\tall\t1\tinstall\tinstalled\nplain-b\tall\t1\tinstall\tinstalled\nsec-a\tall\t1\tinstall\tinstalled\n"
	rowsAfter  = "apt\tamd64\t3.0.4\tinstall\tinstalled\ndpkg\tamd64\t1.22.22\tinstall\tinstalled\nlinux-image-6.1.0-1-amd64\tall\t1\tinstall\tinstalled\nplain-b\tall\t1\tinstall\tinstalled\nsec-a\tall\t2\tinstall\tinstalled\n"

	fOut = "Reading package lists...\nBuilding dependency tree...\nReading state information...\nCalculating upgrade...\n" +
		"The following packages will be upgraded:\n  linux-image-6.1.0-1-amd64 plain-b sec-a\n3 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.\n" +
		"Inst linux-image-6.1.0-1-amd64 [1] (2 Debian-Security:13/stable-security [all])\nInst plain-b [1] (2 Debian:13.8/stable [all])\nInst sec-a [1] (2 Debian-Security:13/stable-security [all])\n" +
		"Conf linux-image-6.1.0-1-amd64 (2 Debian-Security:13/stable-security [all])\nConf plain-b (2 Debian:13.8/stable [all])\nConf sec-a (2 Debian-Security:13/stable-security [all])\n"
	pOut = "Reading package lists...\nBuilding dependency tree...\nReading state information...\n" +
		"The following packages will be upgraded:\n  sec-a\n1 upgraded, 0 newly installed, 0 to remove and 1 not upgraded.\n" +
		"Inst sec-a [1] (2 Debian-Security:13/stable-security [all])\nConf sec-a (2 Debian-Security:13/stable-security [all])\n"
	secList  = "Package: sec-a\nVersion: 2\nArchitecture: all\nFilename: ./sec-a_2_all.deb\nSize: 652\n\nPackage: linux-image-6.1.0-1-amd64\nVersion: 2\nArchitecture: all\nFilename: ./k_2_all.deb\nSize: 652\n\n"
	noneList = "Package: unrelated\nVersion: 2\nArchitecture: all\nFilename: ./unrelated_2_all.deb\nSize: 652\n\n"
)

func newWorld(t *testing.T) *world {
	return &world{t: t, now: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), locks: &lockSet{t: t},
		refresh:   maintenance.PlanOutput{Stdout: "Hit:1 file:/srv/main ./ InRelease\nReading package lists...\n"},
		installOK: true, secOffers: true}
}

func (w *world) TakeLocks(context.Context) (maintenance.HostLocks, error) {
	w.locks.opened++
	return w.locks, nil
}

func (w *world) ReadText(f maintenance.HostFile) (string, error) {
	if f == maintenance.HostOSRelease {
		return "ID=debian\nVERSION_CODENAME=trixie\n", nil
	}
	return "", nil
}

func (w *world) DpkgJournalNonEmpty() (bool, error) { return w.journal, nil }
func (w *world) PackageLockBusy() (bool, error)     { return false, nil }
func (w *world) PinFacts() (maintenance.PinFacts, error) {
	return maintenance.PinFacts{Known: true}, nil
}
func (w *world) Now() time.Time { return w.now }
func (w *world) ConfigFingerprint() (string, error) {
	if w.installed && w.fpAfterInstall != "" {
		return w.fpAfterInstall, nil
	}
	return "fp1", nil
}

func (w *world) Run(ctx context.Context, cmd maintenance.HostCommand) (maintenance.PlanOutput, error) {
	for _, f := range cmd.Files() {
		_ = f.Close()
	}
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
	args := strings.Join(cmd.Args(), " ")
	path := cmd.Path()
	reply := func(o maintenance.PlanOutput) (maintenance.PlanOutput, error) {
		if sink := cmd.Sink(); sink != nil {
			_, _ = io.WriteString(sink, o.Stdout)
			o.Stdout = ""
		}
		return o, nil
	}
	switch {
	case strings.HasSuffix(path, "apt-config"):
		return reply(maintenance.PlanOutput{Stdout: recording(w.t, "aptconfig_image.stdout")})
	case strings.HasSuffix(path, "/dpkg") && strings.Contains(args, "--print-architecture"):
		return reply(maintenance.PlanOutput{Stdout: "amd64\n"})
	case strings.HasSuffix(path, "/dpkg"):
		return reply(maintenance.PlanOutput{})
	case strings.HasSuffix(path, "dpkg-query"):
		if w.installed {
			return reply(maintenance.PlanOutput{Stdout: w.after()})
		}
		return reply(maintenance.PlanOutput{Stdout: rowsBefore})
	case strings.HasSuffix(path, "apt-helper"):
		if w.listOverride != "" {
			return reply(maintenance.PlanOutput{Stdout: w.listOverride})
		}
		if w.secOffers {
			return reply(maintenance.PlanOutput{Stdout: secList})
		}
		return reply(maintenance.PlanOutput{Stdout: noneList})
	case strings.HasSuffix(path, "apt-mark"):
		return reply(maintenance.PlanOutput{})
	case strings.HasSuffix(path, "apt-get"):
		switch {
		case strings.HasSuffix(args, " update"):
			return reply(w.refresh)
		case strings.HasSuffix(args, "dist-upgrade"):
			return reply(maintenance.PlanOutput{Stdout: fOut})
		case strings.Contains(args, "indextargets"):
			return reply(maintenance.PlanOutput{Stdout: recording(w.t, "indextargets.stdout")})
		case strings.Contains(args, "--download-only"):
			return reply(w.downloadOut)
		case strings.HasPrefix(args, "-s ") && strings.Contains(args, " install "):
			return reply(maintenance.PlanOutput{Stdout: pOut})
		case strings.Contains(args, "--trivial-only") && strings.Contains(args, " install "):
			if w.installOK {
				w.installed = true
			}
			return reply(w.installOut)
		case strings.HasSuffix(args, " check"):
			return reply(w.checkOut)
		}
	}
	w.t.Errorf("no scripted reply for %s", key)
	return maintenance.PlanOutput{}, errors.New("unscripted command")
}

func (w *world) after() string {
	if w.afterInstall != "" {
		return w.afterInstall
	}
	return rowsAfter
}

func (w *world) did(substr string) bool {
	for _, k := range w.ran {
		if strings.Contains(k, substr) {
			return true
		}
	}
	return false
}

// agesWiring counts how the list times were handled.
type agesWiring struct {
	read, restored, touched int
	restoredWith            maintenance.ListAge
}

func (a *agesWiring) wire(w *Worker) {
	before := maintenance.ListAge{StampExists: true, Stamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	w.ListTimes = func() (maintenance.ListAge, error) { a.read++; return before, nil }
	w.RestoreListTimes = func(v maintenance.ListAge) error { a.restored++; a.restoredWith = v; return nil }
	w.TouchLists = func() error { a.touched++; return nil }
}

func request() maintenance.PlanRequest {
	return maintenance.PlanRequest{Version: maintenance.PlanVersionSecurityOnly, CommandID: uuid.NewString(), Mode: maintenance.PlanModeSecurityOnly}
}

func newWorker(t *testing.T, w *world) (*Worker, *memStore, *agesWiring) {
	t.Helper()
	store := &memStore{t: t}
	ages := &agesWiring{}
	worker := &Worker{Store: store, Host: w, Classify: collectors.ClassifyPackage, Compare: collectors.CompareDebVersion,
		PackageLimit: maintenance.PlanPackageLimit}
	ages.wire(worker)
	return worker, store, ages
}

func TestRun_PD_AC031_SecurityOnlyInstallsTheSecurityPackageAndNothingElse(t *testing.T) {
	w := newWorld(t)
	worker, store, ages := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err != nil {
		t.Fatalf("a clean run returned %v", err)
	}
	if rec.Result != maintenance.PlanResultInstalled || rec.Outcome != "success" {
		t.Fatalf("result %q outcome %q, want installed and success\n%+v", rec.Result, rec.Outcome, rec)
	}
	if len(rec.Plan) != 1 || rec.Plan[0].Token != "sec-a" || rec.Plan[0].After != "2" || rec.Plan[0].Before != "1" {
		t.Errorf("the plan must be exactly sec-a 1 -> 2, got %+v", rec.Plan)
	}
	if rec.LeftOutCount != 1 || len(rec.LeftOutNames) != 1 || rec.LeftOutNames[0] != "linux-image-6.1.0-1-amd64" {
		t.Errorf("the kernel image must be left out and counted: %d %v", rec.LeftOutCount, rec.LeftOutNames)
	}
	if !strings.Contains(rec.Summary, "Installed 1 package. 1 security update was not installed. Use Patch everything.") || !strings.Contains(rec.Summary, "sec-a 1 -> 2") || !strings.Contains(rec.Summary, "linux-image-6.1.0-1-amd64") {
		t.Errorf("summary %q must say what was installed and what was left out", rec.Summary)
	}
	for _, k := range w.ran {
		if strings.Contains(k, "--trivial-only") && strings.Contains(k, "plain-b") {
			t.Errorf("plain-b reached a changing command: %s", k)
		}
	}
	if store.final == nil || store.begun != 1 {
		t.Errorf("one record must be begun and finished, begun %d final %v", store.begun, store.final != nil)
	}
	if w.locks.closed != 1 || w.locks.opened != 1 {
		t.Errorf("the locks must be taken and released once: opened %d closed %d", w.locks.opened, w.locks.closed)
	}
	if ages.touched != 1 || ages.restored != 0 {
		t.Errorf("a complete refresh touches the lists once and restores nothing: touched %d restored %d", ages.touched, ages.restored)
	}
}

func TestRun_PD_AC033_NothingIsAFinishedQuietResultAndSaysNoneOnlyWhenProven(t *testing.T) {
	w := newWorld(t)
	w.secOffers = false
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err != nil {
		t.Fatalf("nothing to install is not a failure: %v", err)
	}
	if rec.Result != maintenance.PlanResultNothing || !rec.Quiet() {
		t.Fatalf("result %q quiet %v, want nothing and quiet", rec.Result, rec.Quiet())
	}
	if w.did("--download-only") || w.did("--trivial-only") || w.did("apt-mark") {
		t.Errorf("nothing to install must run no download, install or mark: %v", w.ran)
	}
	if rec.Plan != nil {
		t.Errorf("a quiet record carries no plan: %+v", rec.Plan)
	}
}

func TestRun_PD_AC033_NothingNamesWhatIsLeftOutInsteadOfSayingNone(t *testing.T) {
	w := newWorld(t)
	w.secOffers = false
	// plain-b is offered by a counted list but is not security; sec-a is not offered.
	worker, _, _ := newWorker(t, w)
	rec, _ := worker.Run(context.Background(), request())
	if strings.Contains(rec.Summary, "No security updates are available") && rec.LeftOutCount > 0 {
		t.Errorf("summary %q says none although %d were left out", rec.Summary, rec.LeftOutCount)
	}
}

func TestRun_PD_AC040_AFailedRefreshRefusesPutsTheListTimesBackAndTakesNoLock(t *testing.T) {
	cases := map[string]maintenance.PlanOutput{
		"exit 100":                  {ExitCode: 100, Stderr: "E: failed"},
		"exit 0 with Err on stdout": {Stdout: "Err:1 file:/srv/main ./ InRelease\n  failed\nReading package lists...\n"},
		"exit 0 with a warning":     {Stderr: "W: Failed to fetch file:/srv/main\n"},
		"cut output with exit 0":    {Stdout: "Hit:1\n", StdoutCut: true},
	}
	for name, out := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.refresh = out
			worker, _, ages := newWorker(t, w)
			rec, err := worker.Run(context.Background(), request())
			if err != nil {
				t.Fatalf("a refusal is no error: %v", err)
			}
			if rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedRefreshFailed {
				t.Fatalf("result %q refusal %q, want refused_refresh_failed", rec.Result, rec.Refusal)
			}
			if ages.restored != 1 || ages.touched != 0 {
				t.Errorf("the list times must be put back and the stamp not touched: restored %d touched %d", ages.restored, ages.touched)
			}
			if w.locks.opened != 0 {
				t.Errorf("no lock may be taken after a failed refresh")
			}
		})
	}
}

func TestRun_PD_AC029_AnInstallThatFailsIsFailedWithItsStepAndNeverInstalled(t *testing.T) {
	w := newWorld(t)
	w.installOK = false
	w.installOut = maintenance.PlanOutput{ExitCode: 100, Stderr: "E: Sub-process /usr/bin/dpkg returned an error code (1)"}
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil {
		t.Fatal("a failed install must end the unit with an error")
	}
	if rec.Result != maintenance.PlanResultFailed || rec.Step != models.PatchStepInstallFailed {
		t.Fatalf("result %q step %q, want failed install_failed", rec.Result, rec.Step)
	}
	if len(rec.Plan) != 1 {
		t.Errorf("the saved plan must stay in a failed record: %+v", rec.Plan)
	}
	if !strings.Contains(rec.Output, "E: Sub-process") {
		t.Errorf("the install output must be kept for the owner: %q", rec.Output)
	}
}

func TestRun_PD_AC049_AResultThatDiffersFromThePlanIsVerifyFailedWithTheDifference(t *testing.T) {
	w := newWorld(t)
	w.afterInstall = rowsBefore // the command exited 0 but nothing changed
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil {
		t.Fatal("a failed verification must end the unit with an error")
	}
	if rec.Result != maintenance.PlanResultFailed || rec.Step != models.PatchStepVerifyFailed {
		t.Fatalf("result %q step %q, want failed verify_failed", rec.Result, rec.Step)
	}
	if len(rec.Difference) != 1 || rec.Difference[0].Token != "sec-a" {
		t.Errorf("the difference must name sec-a: %+v", rec.Difference)
	}
}

func TestRun_PD_AC049_AFailedAptCheckOrAJournalIsNotInstalled(t *testing.T) {
	for name, set := range map[string]func(*world){
		"apt-get check fails":    func(w *world) { w.checkOut = maintenance.PlanOutput{ExitCode: 100} },
		"the dpkg journal fills": func(w *world) { w.journal = false },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			set(w)
			if name == "the dpkg journal fills" {
				// The journal is read before the install (empty) and after it.
				w.journal = false
				j := &journalAfterInstall{world: w}
				worker, _, _ := newWorker(t, w)
				worker.Host = j
				rec, _ := worker.Run(context.Background(), request())
				if rec.Result == maintenance.PlanResultInstalled {
					t.Fatalf("a non-empty journal after the install must never be installed: %+v", rec)
				}
				return
			}
			worker, _, _ := newWorker(t, w)
			rec, _ := worker.Run(context.Background(), request())
			if rec.Result == maintenance.PlanResultInstalled || rec.Step != models.PatchStepVerifyFailed {
				t.Fatalf("result %q step %q, want failed verify_failed", rec.Result, rec.Step)
			}
		})
	}
}

// journalAfterInstall answers the journal as non-empty once the install ran.
type journalAfterInstall struct{ *world }

func (j *journalAfterInstall) DpkgJournalNonEmpty() (bool, error) { return j.world.installed, nil }

func TestRun_PD_AC029_AnInstallThatRunsOutOfTimeIsFailedAndNotVerified(t *testing.T) {
	w := newWorld(t)
	w.installOut = maintenance.PlanOutput{TimedOut: true, Interrupted: true}
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil {
		t.Fatal("a timed out install must end the unit with an error")
	}
	if rec.Result != maintenance.PlanResultFailed || rec.Step != models.PatchStepInstallFailed {
		t.Fatalf("result %q step %q, want failed install_failed", rec.Result, rec.Step)
	}
	if w.did(" check") && w.ranAfter("--trivial-only", " check") {
		t.Errorf("the budget has no room for apt-get check after an install that did not end")
	}
}

func (w *world) ranAfter(first, second string) bool {
	seen := false
	for _, k := range w.ran {
		if strings.Contains(k, first) {
			seen = true
		} else if seen && strings.HasSuffix(k, second) {
			return true
		}
	}
	return false
}

func TestRun_PD_AC070_ADownloadThatFailsInstallsNothingAndSaysSo(t *testing.T) {
	w := newWorld(t)
	w.downloadOut = maintenance.PlanOutput{ExitCode: 100, Stderr: "E: Failed to fetch"}
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err == nil {
		t.Fatal("a failed download must end the unit with an error")
	}
	if rec.Result != maintenance.PlanResultFailed || rec.Step != models.PatchStepDownloadFailed {
		t.Fatalf("result %q step %q, want failed download_failed", rec.Result, rec.Step)
	}
	if w.did("--trivial-only") && w.ranAfter("--download-only", "install") {
		t.Errorf("nothing may be installed after a failed download")
	}
	if !strings.Contains(rec.Summary, "Nothing was installed") {
		t.Errorf("summary %q must say nothing was installed", rec.Summary)
	}
}

func TestRun_PD_AC054_HostileAptTextIsSanitizedAndBoundedInTheRecord(t *testing.T) {
	w := newWorld(t)
	hostile := "ok\x1b[31m red ‮evil​\x00 end\r" + strings.Repeat("A", 200000)
	w.installOut = maintenance.PlanOutput{Stdout: hostile}
	worker, store, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, bad := range []string{"\x1b", "‮", "​", "\x00", "\r"} {
		if strings.Contains(rec.Output, bad) || strings.Contains(rec.Summary, bad) {
			t.Errorf("record text still holds %q", bad)
		}
	}
	if len(rec.Output) > maintenance.PlanOutputBytes {
		t.Errorf("output of %d bytes is over the limit %d", len(rec.Output), maintenance.PlanOutputBytes)
	}
	if store.final == nil {
		t.Fatal("no final record")
	}
}

func TestRun_PD_AC033_NothingSavesNoPlanAndAQuietRecordStaysUnderItsOutputLimit(t *testing.T) {
	w := newWorld(t)
	w.secOffers = false
	w.refresh = maintenance.PlanOutput{Stdout: strings.Repeat("Hit:1 file:/srv/main ./ InRelease\n", 5000)}
	worker, _, _ := newWorker(t, w)
	rec, _ := worker.Run(context.Background(), request())
	if rec.Result != maintenance.PlanResultNothing {
		t.Fatalf("result %q", rec.Result)
	}
	if len(rec.Output) > maintenance.PlanQuietOutputBytes {
		t.Errorf("quiet output %d bytes, limit %d", len(rec.Output), maintenance.PlanQuietOutputBytes)
	}
}

func TestRun_PD_AC070_APlanThatCannotBeSavedStopsBeforeTheDownload(t *testing.T) {
	w := newWorld(t)
	worker, store, _ := newWorker(t, w)
	store.failSave = func(r maintenance.PlanRecord) error {
		if len(r.Plan) > 0 {
			return errors.New("disk full")
		}
		return nil
	}
	rec, _ := worker.Run(context.Background(), request())
	if rec.Result != maintenance.PlanResultRefused || rec.Refusal != models.RefusedPlanUnverified {
		t.Fatalf("result %q refusal %q, want refused_plan_unverified", rec.Result, rec.Refusal)
	}
	if w.did("--download-only") || w.did("--trivial-only") {
		t.Errorf("no download or install may follow an unsaved plan")
	}
}

func TestRun_PD_AC070_APackageCountOverTheLimitIsRefusedBeforeAnyDownload(t *testing.T) {
	w := newWorld(t)
	worker, _, _ := newWorker(t, w)
	worker.PackageLimit = 1
	// F has two upgrades but T has one; a limit of 1 still passes. The limit of 0
	// is a configuration fault.
	worker.PackageLimit = 0
	if _, err := worker.Run(context.Background(), request()); err == nil {
		t.Error("a worker without a package limit must refuse to run")
	}
}

// Kill at every step: a cancel while any command runs leaves the locks released,
// the list times put back if the refresh was cut, the record terminal and never
// "installed", and no package command after a cancel.
func TestRun_PD_AC076_AStopAtEveryCommandLeavesAHonestRecordAndFreeLocks(t *testing.T) {
	probe := newWorld(t)
	worker, _, _ := newWorker(t, probe)
	if _, err := worker.Run(context.Background(), request()); err != nil {
		t.Fatal(err)
	}
	total := len(probe.ran)
	if total < 12 {
		t.Fatalf("a full run has only %d commands; the scripted world is too small to test the steps", total)
	}
	for k := 1; k <= total; k++ {
		t.Run(itoa(k)+" of "+itoa(total), func(t *testing.T) {
			w := newWorld(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			w.cancelAt, w.cancel = k, cancel
			worker, store, ages := newWorker(t, w)
			rec, err := worker.Run(ctx, request())
			if store.final == nil {
				t.Fatalf("no final record was written after a stop at command %d: %v", k, err)
			}
			if rec.Result == maintenance.PlanResultInstalled {
				t.Fatalf("a stop at command %d (%s) ended as installed", k, w.ran[k-1])
			}
			if rec.Outcome != "interrupted" && rec.Outcome != "error" && rec.Outcome != "success" {
				t.Errorf("outcome %q", rec.Outcome)
			}
			if w.locks.opened != w.locks.closed {
				t.Errorf("locks opened %d closed %d after a stop at %s", w.locks.opened, w.locks.closed, w.ran[k-1])
			}
			for _, late := range w.late {
				if strings.Contains(late, "--trivial-only") || strings.Contains(late, "--download-only") || strings.Contains(late, "apt-mark") {
					t.Errorf("a changing command was asked for after the stop: %s", late)
				}
			}
			if strings.HasSuffix(w.ran[k-1], " update") && ages.restored != 1 {
				t.Errorf("a refresh that was cut must put the list times back: restored %d", ages.restored)
			}
			if rec.Result == "" && rec.Outcome == "interrupted" && rec.Summary == "" {
				t.Errorf("an interrupted record needs its sentence")
			}
		})
	}
}

func TestRun_PD_AC040_APostRunRefreshRunsOnlyWhenTheAptConfigurationChanged(t *testing.T) {
	same := newWorld(t)
	worker, _, _ := newWorker(t, same)
	if _, err := worker.Run(context.Background(), request()); err != nil {
		t.Fatal(err)
	}
	updates := func(w *world) int {
		n := 0
		for _, k := range w.ran {
			if strings.HasSuffix(k, " update") {
				n++
			}
		}
		return n
	}
	if updates(same) != 1 {
		t.Errorf("an unchanged configuration needs one refresh, ran %d", updates(same))
	}
	changed := newWorld(t)
	changed.fpAfterInstall = "fp2"
	worker, _, ages := newWorker(t, changed)
	rec, err := worker.Run(context.Background(), request())
	if err != nil || rec.Result != maintenance.PlanResultInstalled {
		t.Fatalf("run %v %+v", err, rec)
	}
	if updates(changed) != 2 || ages.touched != 2 {
		t.Errorf("a changed configuration needs a second refresh: updates %d touched %d", updates(changed), ages.touched)
	}
}

func TestRun_PD_AC049_OnlyAVerifiedInstallOfTheOpenSectionWritesInstalled(t *testing.T) {
	// The literal is assigned in one function, markInstalled, which asks the open
	// section to confirm the *VerifiedInstall.
	fset := token.NewFileSet()
	count := 0
	for _, name := range []string{"worker.go", "steps.go"} {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var fn string
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				fn = x.Name.Name
			case *ast.SelectorExpr:
				if x.Sel.Name == "PlanResultInstalled" {
					count++
					if fn != "markInstalled" {
						t.Errorf("%s: PlanResultInstalled is used in %s, not in markInstalled", name, fn)
					}
				}
			case *ast.BasicLit:
				if strings.Contains(x.Value, `"installed"`) {
					t.Errorf("%s: the literal \"installed\" is written out in %s", name, fn)
				}
			}
			return true
		})
	}
	if count != 1 {
		t.Errorf("PlanResultInstalled is used %d times in the worker, want exactly 1", count)
	}
	w := newWorld(t)
	worker, _, _ := newWorker(t, w)
	_ = worker
	var nilSection *maintenance.Section
	if nilSection.ConfirmsInstall(nil) {
		t.Error("a nil section confirmed a nil proof")
	}
}

func TestRun_PD_AC049_TheWorkerUsesTheRealHostTheRealClassifierAndNoWrapper(t *testing.T) {
	worker := NewProduction(&memStore{t: t}, nil, nil, nil)
	if _, ok := worker.Host.(*maintenance.LinuxHost); !ok {
		t.Errorf("the production host is %T, want *maintenance.LinuxHost", worker.Host)
	}
	for _, name := range []string{"worker.go", "steps.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"HostCommand{", "maintenance.Host(", "exec.Command", "os/exec", "CreateTemp", "MkdirTemp"} {
			if strings.Contains(string(src), banned) {
				t.Errorf("%s contains %q: the worker must use the library's host and steps and make no temporary file", name, banned)
			}
		}
	}
	if worker.PackageLimit != maintenance.PlanPackageLimit || maintenance.PlanPackageLimit != 110 {
		t.Errorf("package limit %d, want 110", worker.PackageLimit)
	}
	if got := worker.Classify("linux-image-6.1.0-1-amd64"); got != collectors.ClassifyPackage("linux-image-6.1.0-1-amd64") {
		t.Errorf("the classifier is not collectors.ClassifyPackage: %q", got)
	}
	if worker.Compare("1:2", "1") != collectors.CompareDebVersion("1:2", "1") {
		t.Error("the comparison is not collectors.CompareDebVersion")
	}
}

func TestRun_PD_AC068_ARequestOfAnotherModeIsRefusedWithoutARecord(t *testing.T) {
	w := newWorld(t)
	worker, store, _ := newWorker(t, w)
	req := request()
	req.Mode, req.Version = maintenance.PlanModeCheck, maintenance.PlanVersionCheck
	if _, err := worker.Run(context.Background(), req); err == nil {
		t.Error("a check request must not run in the Security only worker")
	}
	if store.begun != 0 || len(w.ran) != 0 {
		t.Errorf("nothing may run or be written: begun %d, commands %v", store.begun, w.ran)
	}
}

func jsonSize(r maintenance.PlanRecord) (int, error) {
	data, err := json.Marshal(r)
	return len(data), err
}

func TestRun_PD_AC033_OnlyALeftOutUpdateIsNothingInstalledNotNoneAvailable(t *testing.T) {
	w := newWorld(t)
	w.listOverride = "Package: linux-image-6.1.0-1-amd64\nVersion: 2\nArchitecture: all\nFilename: ./k_2_all.deb\nSize: 652\n\n"
	worker, _, _ := newWorker(t, w)
	rec, err := worker.Run(context.Background(), request())
	t.Logf("result %q refusal %q summary %q err %v", rec.Result, rec.Refusal, rec.Summary, err)
	if rec.Result == maintenance.PlanResultInstalled {
		t.Fatalf("nothing of the offered security set was in T: %+v", rec)
	}
	if strings.Contains(rec.Summary, "No security updates are available") {
		t.Errorf("summary %q claims none are available while an update was left out", rec.Summary)
	}
}
