//go:build linux && aptfixture

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/maintenance"
)

// Real apt tests (PATCH-DASH-001 ADD 8.3). They change /etc/apt and package
// state, so they run only in a disposable Debian container as root:
//
//	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -tags aptfixture ./cmd/riot-maintenance
//	docker run --rm --network none -e RIOT_APT_FIXTURE=1 -v ...:/t:ro debian:trixie-slim /t/riot-maintenance.test -test.v
//
// The repository is built inside the container over file:. The "unreachable"
// source is http://127.0.0.1:9/, where nothing listens; --network none keeps
// everything else off the network.

const (
	fixtureCommandID  = "3db2d182-61f4-4a4a-b515-243000a43d34"
	fixtureSourceFile = "/etc/apt/sources.list.d/riot-fixture.list"
	fixtureHookFile   = "/etc/apt/apt.conf.d/99riot-fixture-stamp"
	fixtureOutputFile = "/etc/apt/apt.conf.d/99riot-fixture-output"
	fixturePrefFile   = "/etc/apt/preferences.d/riot-fixture.pref"
	fixturePackage    = "riot-fixture-pkg"

	// stockStampHook is what Debian's apt ships in 15update-stamp, which the slim
	// images leave out.
	stockStampHook = `APT::Update::Post-Invoke-Success {"touch /var/lib/apt/periodic/update-success-stamp 2>/dev/null || true";};` + "\n"
)

func requireDisposableContainer(t *testing.T) {
	t.Helper()
	if os.Getenv("RIOT_APT_FIXTURE") != "1" {
		t.Skip("RIOT_APT_FIXTURE=1 is required: this test changes /etc/apt and package state")
	}
	if os.Geteuid() != 0 {
		t.Skip("the apt fixture needs root")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Skip("the apt fixture runs only inside a disposable Docker container")
	}
}

// fixtureStore keeps the records of one run in memory.
type fixtureStore struct{ records []maintenance.Record }

func (s *fixtureStore) Current() (maintenance.Record, error) {
	if len(s.records) == 0 {
		return maintenance.Record{}, os.ErrNotExist
	}
	return s.records[len(s.records)-1], nil
}
func (s *fixtureStore) Begin(r maintenance.Record) error {
	s.records = append(s.records, r)
	return nil
}
func (s *fixtureStore) Save(r maintenance.Record) error   { s.records = append(s.records, r); return nil }
func (s *fixtureStore) Finish(r maintenance.Record) error { return s.Save(r) }

// aptFixture is one clean apt host: only the fixture repository is configured,
// version 1 of the fixture package is installed and no list is present.
type aptFixture struct {
	t     *testing.T
	repo  string
	debs  map[int]string
	saved string
}

func newAptFixture(t *testing.T) *aptFixture {
	t.Helper()
	requireDisposableContainer(t)
	f := &aptFixture{t: t, debs: map[int]string{}}
	repo, err := os.MkdirTemp("/srv", "riot-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	// The _apt user must be able to read the repository, or apt downloads
	// unsandboxed and prints a warning that has nothing to do with the test.
	if err = os.Chmod(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	f.repo = repo
	f.saved = t.TempDir()
	f.moveAwayDefaultSources()
	t.Cleanup(f.cleanup)

	f.debs[1] = f.buildDeb("1", "")
	f.debs[2] = f.buildDeb("2", "#!/bin/sh\nset -e\nprintf 'Package: riot-fixture-nothing\\nPin: release a=never\\nPin-Priority: -1\\n' > "+fixturePrefFile+"\n")
	f.writeSources(false)
	f.publish(1)
	f.run("apt-get", "-o", "Acquire::Retries=0", "update")
	f.run("dpkg", "-i", f.debs[1])
	return f
}

func (f *aptFixture) moveAwayDefaultSources() {
	f.t.Helper()
	entries, err := os.ReadDir("/etc/apt/sources.list.d")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		f.move(filepath.Join("/etc/apt/sources.list.d", e.Name()), filepath.Join(f.saved, "d-"+e.Name()))
	}
	if _, err = os.Stat("/etc/apt/sources.list"); err == nil {
		f.move("/etc/apt/sources.list", filepath.Join(f.saved, "sources.list"))
	}
}

func (f *aptFixture) move(from, to string) {
	f.t.Helper()
	if err := os.Rename(from, to); err != nil {
		f.t.Fatalf("move %s: %v", from, err)
	}
}

func (f *aptFixture) cleanup() {
	for _, p := range []string{fixtureSourceFile, fixtureHookFile, fixtureOutputFile, fixturePrefFile} {
		_ = os.Remove(p)
	}
	_ = exec.Command("dpkg", "--purge", fixturePackage).Run()
	_ = os.RemoveAll(f.repo)
	if entries, err := os.ReadDir(f.saved); err == nil {
		for _, e := range entries {
			if name, ok := strings.CutPrefix(e.Name(), "d-"); ok {
				_ = os.Rename(filepath.Join(f.saved, e.Name()), filepath.Join("/etc/apt/sources.list.d", name))
			} else if e.Name() == "sources.list" {
				_ = os.Rename(filepath.Join(f.saved, e.Name()), "/etc/apt/sources.list")
			}
		}
	}
	lists, _ := filepath.Glob("/var/lib/apt/lists/*_*")
	for _, p := range lists {
		_ = os.Remove(p)
	}
	_ = os.Remove("/var/lib/apt/periodic/update-success-stamp")
}

// run executes one command, in C locale, and fails the test unless it exits 0.
func (f *aptFixture) run(name string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func (f *aptFixture) buildDeb(version, postinst string) string {
	f.t.Helper()
	dir := filepath.Join(f.t.TempDir(), fixturePackage+"-"+version)
	if err := os.MkdirAll(filepath.Join(dir, "DEBIAN"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	control := fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: all\nMaintainer: rIOt fixture <fixture@example.invalid>\nDescription: disposable list-age fixture\n", fixturePackage, version)
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "control"), []byte(control), 0o644); err != nil {
		f.t.Fatal(err)
	}
	if postinst != "" {
		if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "postinst"), []byte(postinst), 0o755); err != nil {
			f.t.Fatal(err)
		}
	}
	deb := filepath.Join(f.t.TempDir(), fmt.Sprintf("%s_%s_all.deb", fixturePackage, version))
	f.run("dpkg-deb", "--build", "--root-owner-group", dir, deb)
	return deb
}

// publish makes the repository offer exactly one version of the fixture
// package. A new version changes the Packages list, so apt rewrites its list
// file and moves the lists directory time.
func (f *aptFixture) publish(version int) {
	f.t.Helper()
	entries, err := os.ReadDir(f.repo)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		if err = os.Remove(filepath.Join(f.repo, e.Name())); err != nil {
			f.t.Fatal(err)
		}
	}
	name := filepath.Base(f.debs[version])
	data, err := os.ReadFile(f.debs[version])
	if err != nil {
		f.t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.repo, name), data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	control := f.run("dpkg-deb", "-f", filepath.Join(f.repo, name))
	sum := f.run("sha256sum", filepath.Join(f.repo, name))
	packages := fmt.Sprintf("%sFilename: ./%s\nSize: %d\nSHA256: %s\n\n", control, name, len(data), strings.Fields(sum)[0])
	if err = os.WriteFile(filepath.Join(f.repo, "Packages"), []byte(packages), 0o644); err != nil {
		f.t.Fatal(err)
	}
	pkgSum := f.run("sha256sum", filepath.Join(f.repo, "Packages"))
	release := fmt.Sprintf("Origin: Debian\nLabel: Debian\nSuite: stable\nCodename: fixture\nDate: Thu, 01 Jan 2026 00:00:00 UTC\nArchitectures: all %s\nSHA256:\n %s %d Packages\n",
		strings.TrimSpace(f.run("dpkg", "--print-architecture")), strings.Fields(pkgSum)[0], len(packages))
	if err = os.WriteFile(filepath.Join(f.repo, "Release"), []byte(release), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// writeSources configures the fixture repository and, when unreachable is set,
// a second source on a port where nothing listens.
func (f *aptFixture) writeSources(unreachable bool) {
	f.t.Helper()
	text := "deb [trusted=yes] file:" + f.repo + " ./\n"
	if unreachable {
		text += "deb [trusted=yes] http://127.0.0.1:9/debian ./\n"
	}
	if err := os.WriteFile(fixtureSourceFile, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *aptFixture) writeConf(path, text string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// setOldListAge makes the lists look refreshed 60 days ago. withStamp says
// whether apt's success stamp exists before the run.
func (f *aptFixture) setOldListAge(withStamp bool) time.Time {
	f.t.Helper()
	old := time.Now().Add(-60 * 24 * time.Hour).Truncate(time.Second)
	const stamp = "/var/lib/apt/periodic/update-success-stamp"
	if withStamp {
		if err := os.WriteFile(stamp, nil, 0o644); err != nil {
			f.t.Fatal(err)
		}
	} else if err := os.Remove(stamp); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	if err := aptListAgeFiles.restore(maintenance.ListAge{Dir: old, Stamp: old, StampExists: withStamp}); err != nil {
		f.t.Fatalf("set the old list age: %v", err)
	}
	return old
}

// worker is the production wiring of the list-age handling with the real runner
// and an in-memory store. Sources is the production fingerprint.
func (f *aptFixture) worker() (*maintenance.Worker, *fixtureStore) {
	store := &fixtureStore{}
	w := &maintenance.Worker{Store: store, Runner: maintenance.ExecRunner{}, Sources: aptSourcesFingerprint}
	wireListAge(w)
	return w, store
}

func (f *aptFixture) installedVersion() string {
	f.t.Helper()
	return strings.TrimSpace(f.run("dpkg-query", "-W", "-f", "${Version}", fixturePackage))
}

// agentListAge is the time the agent reports: the later of the two
// (internal/agent/collectors/listsfresh.go).
func agentListAge(t *testing.T) (age maintenance.ListAge, later time.Time) {
	t.Helper()
	age, err := readAptListAge()
	if err != nil {
		t.Fatalf("read the list age: %v", err)
	}
	later = age.Dir
	if age.StampExists && age.Stamp.After(later) {
		later = age.Stamp
	}
	return age, later
}

func runFull(t *testing.T, w *maintenance.Worker) maintenance.Record {
	t.Helper()
	rec, err := w.Execute(context.Background(), maintenance.Request{Version: 1, CommandID: fixtureCommandID, Mode: "full"})
	if err != nil {
		t.Fatalf("Patch everything must go on as before; it failed: %v\nsummary: %s\noutput:\n%s", err, rec.Summary, rec.Output)
	}
	if rec.Outcome != "success" || rec.ExitCode != 0 {
		t.Fatalf("outcome %q exit %d, want success 0\nsummary: %s", rec.Outcome, rec.ExitCode, rec.Output)
	}
	return rec
}

func within(a, b time.Time, d time.Duration) bool {
	delta := a.Sub(b)
	return delta > -d && delta < d
}

const listAgeLine = "[lists_stamp] a package list failed; list age not reset"

// checkKeptListAge is the shared assertion of the failing-refresh cases.
func checkKeptListAge(t *testing.T, f *aptFixture, rec maintenance.Record, old time.Time, wantStamp bool) {
	t.Helper()
	if v := f.installedVersion(); v != "2" {
		t.Errorf("[AC-067] the upgrade must still happen as before: %s is %q, want 2", fixturePackage, v)
	}
	if !strings.Contains(rec.Output, "Err:") && !strings.Contains(rec.Output, "Warning: Failed to fetch") && !strings.Contains(rec.Output, "W: Failed to fetch") {
		t.Errorf("[AC-067] the refresh must have shown apt's failure lines with exit 0, otherwise this test proves nothing:\n%s", rec.Output)
	}
	if n := strings.Count(rec.Output, listAgeLine); n != 2 {
		t.Errorf("[AC-067] the list-age line appears %d times, want 2 (own refresh and post-run refresh):\n%s", n, rec.Output)
	}
	if !strings.Contains(rec.Output, "[post_refresh]") {
		t.Errorf("[AC-067] the post-run refresh must have run (the fixture package changes the apt preferences):\n%s", rec.Output)
	}
	age, later := agentListAge(t)
	if !within(age.Dir, old, time.Millisecond) {
		t.Errorf("[AC-067][C10] lists directory time = %v, want the old %v", age.Dir, old)
	}
	if age.StampExists != wantStamp {
		t.Errorf("[AC-067][C10] success stamp exists = %v, want %v", age.StampExists, wantStamp)
	}
	if wantStamp && !within(age.Stamp, old, time.Millisecond) {
		t.Errorf("[AC-067][C10] success stamp time = %v, want the old %v", age.Stamp, old)
	}
	if !within(later, old, time.Millisecond) {
		t.Errorf("[AC-067][C10] the list age the agent would report is %v, want the old %v", later, old)
	}
}

func TestApt_PD_AC067_FullPartialFailureKeepsListAge(t *testing.T) {
	for _, withStamp := range []bool{false, true} {
		t.Run(fmt.Sprintf("without a success hook, stamp present before: %v", withStamp), func(t *testing.T) {
			f := newAptFixture(t)
			old := f.setOldListAge(withStamp)
			f.publish(2)
			f.writeSources(true)
			w, _ := f.worker()
			rec := runFull(t, w)
			checkKeptListAge(t, f, rec, old, withStamp)
		})
	}
}

func TestApt_PD_AC067_SuccessHookStampPutBack(t *testing.T) {
	for _, withStamp := range []bool{false, true} {
		t.Run(fmt.Sprintf("with the stock success hook, stamp present before: %v", withStamp), func(t *testing.T) {
			f := newAptFixture(t)
			f.writeConf(fixtureHookFile, stockStampHook)
			old := f.setOldListAge(withStamp)
			f.publish(2)
			f.writeSources(true)
			w, _ := f.worker()
			rec := runFull(t, w)
			// With the hook, apt itself creates or moves the stamp, so the stamp
			// exists afterwards whether or not it did before.
			checkKeptListAge(t, f, rec, old, true)
		})
	}
}

func TestApt_PD_AC067_NewMessageStyleKeepsListAge(t *testing.T) {
	f := newAptFixture(t)
	// A host setting that makes apt 3 print Warning: instead of W: and, with
	// quiet, nothing but the warnings.
	f.writeConf(fixtureOutputFile, "APT::Output-Version \"30\";\nquiet \"2\";\n")
	old := f.setOldListAge(true)
	f.publish(2)
	f.writeSources(true)
	w, _ := f.worker()
	rec := runFull(t, w)
	if strings.Contains(f.run("apt-get", "--version"), "apt 3.") && !strings.Contains(rec.Output, "Warning: Failed to fetch") {
		t.Errorf("[C24] on apt 3 the host setting must produce the Warning: spelling, otherwise this test proves nothing:\n%s", rec.Output)
	}
	checkKeptListAge(t, f, rec, old, true)
}

func TestApt_PD_AC067_CompleteRefreshStillStamps(t *testing.T) {
	f := newAptFixture(t)
	f.setOldListAge(true)
	f.publish(2)
	w, _ := f.worker()
	rec := runFull(t, w)
	if strings.Contains(rec.Output, "[lists_stamp]") {
		t.Errorf("[AC-067] a complete refresh left a [lists_stamp] line:\n%s", rec.Output)
	}
	if v := f.installedVersion(); v != "2" {
		t.Errorf("[AC-067] %s is %q, want 2", fixturePackage, v)
	}
	age, later := agentListAge(t)
	if !within(age.Dir, time.Now(), 5*time.Minute) || !within(later, time.Now(), 5*time.Minute) {
		t.Errorf("[AC-067] after a complete refresh the lists directory time is %v and the list age %v, want about now", age.Dir, later)
	}
}

// TestApt_PD_AC067_FaultBeforeTheChange shows the fault that AD-007 removes. An
// unreachable source makes apt-get update exit 0 with failure lines. The helper
// before this change took exit 0 as a complete refresh and stamped the lists, so
// the old lists looked fresh. The two lines below the call are exactly what
// worker.go did then.
func TestApt_PD_AC067_FaultBeforeTheChange(t *testing.T) {
	f := newAptFixture(t)
	f.writeConf(fixtureHookFile, stockStampHook)
	old := f.setOldListAge(true)
	f.publish(2)
	f.writeSources(true)

	res, err := maintenance.ExecRunner{}.Run(context.Background(), "/usr/bin/apt-get", "-o", "Acquire::Retries=0", "update")
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("[AC-067] the fault needs apt-get update to exit 0 after a partial failure; exit %d, err %v\n%s", res.ExitCode, err, res.Output)
	}
	if reason := maintenance.ScanRefresh(res, err); reason == "" {
		t.Fatalf("[AC-067] the output of the failed refresh has no failure marker:\n%s", res.Output)
	}
	// What apt's own success hook does although the update failed (T11).
	_, later := agentListAge(t)
	if !within(later, time.Now(), 5*time.Minute) {
		t.Errorf("[AC-067] expected apt's success hook to have moved the list age to now, got %v (old %v)", later, old)
	}
	// What the worker did before the change: exit 0 means stamp.
	if err = touchAptLists(); err != nil {
		t.Fatal(err)
	}
	age, later := agentListAge(t)
	if !within(age.Dir, time.Now(), 5*time.Minute) || !within(later, time.Now(), 5*time.Minute) {
		t.Errorf("[AC-067] before the change the lists looked fresh after a failed refresh; here dir %v, list age %v", age.Dir, later)
	}
	if later.Sub(old) < 59*24*time.Hour {
		t.Errorf("[AC-067] the fault was not reproduced: list age moved only from %v to %v", old, later)
	}
}
