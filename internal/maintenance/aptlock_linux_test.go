//go:build linux

package maintenance

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// requireRoot skips a test that needs root-owned fixtures. The CI container and
// the riot_s8_* containers run as root.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root: the lock files and their directories must be root-owned")
	}
}

// lockRoot builds a fake root with the directories apt has on every host.
func lockRoot(t *testing.T) string {
	t.Helper()
	requireRoot(t)
	root := t.TempDir()
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"var", "var/lib", "var/lib/dpkg", "var/lib/apt", "var/lib/apt/lists", "var/cache"} {
		if err := os.Mkdir(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// lockClock makes the lock wait deterministic: Sleep advances the clock.
type lockClock struct {
	now    time.Time
	sleeps int
}

func (c *lockClock) Now() time.Time { return c.now }
func (c *lockClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	c.sleeps++
	return nil
}

func testLockConfig(root string, clock *lockClock) aptLockConfig {
	return aptLockConfig{Root: root, Wait: 3 * time.Second, Poll: time.Second, Now: clock.Now, Sleep: clock.Sleep}
}

func newClock() *lockClock { return &lockClock{now: time.Unix(1_000_000, 0)} }

func TestLock_PD_AC061_StructLayoutIsTheKernelsOnThisArchitecture(t *testing.T) {
	var lk unix.Flock_t
	size := unsafe.Sizeof(lk)
	switch runtime.GOARCH {
	case "amd64", "arm64", "arm":
		if size != 32 || unsafe.Offsetof(lk.Start) != 8 || unsafe.Offsetof(lk.Len) != 16 || unsafe.Offsetof(lk.Pid) != 24 {
			t.Errorf("[AC-061][C22] %s: Flock_t size %d, start %d len %d pid %d, want 32 / 8 / 16 / 24", runtime.GOARCH, size,
				unsafe.Offsetof(lk.Start), unsafe.Offsetof(lk.Len), unsafe.Offsetof(lk.Pid))
		}
	case "386":
		if size != 24 || unsafe.Offsetof(lk.Start) != 4 || unsafe.Offsetof(lk.Len) != 12 || unsafe.Offsetof(lk.Pid) != 20 {
			t.Errorf("[AC-061][C22] 386: Flock_t size %d, want 24 / 4 / 12 / 20", size)
		}
	default:
		t.Logf("%s has no recorded layout; the guard must refuse to lock there", runtime.GOARCH)
	}
	if !ofdLayoutOK() {
		t.Errorf("[AC-061][C22] the layout guard refuses %s although its layout is known", runtime.GOARCH)
	}
}

func TestLock_PD_AC061_TakesAllThreeAndCreatesTheCacheDirs(t *testing.T) {
	root := lockRoot(t)
	old := syscall.Umask(0027)
	defer syscall.Umask(old)
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatalf("[AC-061] %v", err)
	}
	defer set.Close()
	for _, rel := range []string{"var/cache/apt", "var/cache/apt/archives"} {
		fi, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("[AC-061] %s: %v", rel, err)
		}
		if fi.Mode().Perm() != 0755 {
			t.Errorf("[AC-061][S-T5] %s has mode %o under umask 0027, want 0755: apt's download user must be able to enter it", rel, fi.Mode().Perm())
		}
	}
	for _, rel := range aptLockRel {
		fi, err := os.Stat(filepath.Join(root, rel))
		if err != nil || fi.Mode().Perm() != 0640 {
			t.Errorf("[AC-061] lock file %s: %v, mode %v, want 0640", rel, err, fi)
		}
	}
	if n := len(set.files); n != 3 {
		t.Errorf("[AC-061] %d locks held, want 3", n)
	}
}

func TestLock_PD_AC061_ExistingCacheDirKeepsItsMode(t *testing.T) {
	root := lockRoot(t)
	for _, d := range []string{"var/cache/apt", "var/cache/apt/archives"} {
		if err := os.Mkdir(filepath.Join(root, d), 0750); err != nil {
			t.Fatal(err)
		}
	}
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	fi, _ := os.Stat(filepath.Join(root, "var/cache/apt/archives"))
	if fi.Mode().Perm() != 0750 {
		t.Errorf("[AC-061] an existing directory's mode changed to %o", fi.Mode().Perm())
	}
}

func TestLock_PD_AC061_LockWaitLimitRefuses(t *testing.T) {
	root := lockRoot(t)
	holder, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	clock := newClock()
	_, err = acquireAptLocks(context.Background(), testLockConfig(root, clock))
	r := wantRefusal(t, err, PlanRefuseBusy)
	if clock.sleeps < 2 || clock.sleeps > 4 {
		t.Errorf("[AC-061] %d polls for a 3 second wait at 1 second, want about 3", clock.sleeps)
	}
	if !strings.Contains(r.Detail, "lock-frontend") {
		t.Errorf("[AC-061] detail %q does not name the busy lock", r.Detail)
	}
}

func TestLock_PD_AC061_ClockThatStandsStillStillEnds(t *testing.T) {
	root := lockRoot(t)
	holder, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	cfg := aptLockConfig{Root: root, Wait: 5 * time.Second, Poll: time.Second, Now: func() time.Time { return time.Unix(1, 0) },
		Sleep: func(context.Context, time.Duration) error { return nil }}
	_, err = acquireAptLocks(context.Background(), cfg)
	wantRefusal(t, err, PlanRefuseBusy)
}

func TestLock_PD_AC061_AllOrNothing(t *testing.T) {
	root := lockRoot(t)
	// Hold only the last lock from outside.
	first, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	lastPath := filepath.Join(root, aptLockRel[2])
	last, err := openLockFile(lastPath)
	if err != nil {
		t.Fatal(err)
	}
	defer last.Close()
	if busy, err := lockOFD(last); busy || err != nil {
		t.Fatalf("setup: busy %v err %v", busy, err)
	}
	_, err = acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	wantRefusal(t, err, PlanRefuseBusy)
	// The refused attempt must not keep the first two.
	for _, rel := range aptLockRel[:2] {
		f, err := openLockFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		busy, err := lockOFD(f)
		f.Close()
		if busy || err != nil {
			t.Errorf("[AC-061] a refused attempt still holds %s (busy %v, err %v)", rel, busy, err)
		}
	}
}

func TestLock_PD_AC061_InheritedDescriptorKeepsTheLockAfterTheParentCloses(t *testing.T) {
	root := lockRoot(t)
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	dups, err := set.ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(dups) != 3 {
		t.Fatalf("[AC-061] %d duplicates, want 3", len(dups))
	}
	if err := set.Close(); err != nil {
		t.Fatal(err)
	}
	busyNow := func() bool {
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		if err == nil {
			return false
		}
		return RefusalCode(err) == PlanRefuseBusy
	}
	if !busyNow() {
		t.Error("[AC-061][M2] the lock was released when the parent's descriptors closed, but a duplicate is still open")
	}
	closeFiles(dups)
	other, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatalf("[AC-061] the lock must end with the last descriptor: %v", err)
	}
	other.Close()
}

func TestLock_PD_AC061_ChildProcessKeepsTheLockWhileItLives(t *testing.T) {
	root := lockRoot(t)
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	files, err := set.ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	set.Close()
	done := make(chan error, 1)
	go func() {
		_, err := runPlanCommand(context.Background(), func(string, []string) bool { return true }, planCommandSpec{
			Command: planCommand{Path: "/bin/sleep", Args: []string{"2"}},
			Limits:  CommandLimits{Timeout: 10 * time.Second, Grace: time.Second},
			Files:   files,
		})
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	sawBusy := false
	for time.Now().Before(deadline) && !sawBusy {
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		sawBusy = err != nil && RefusalCode(err) == PlanRefuseBusy
		if err == nil {
			// The child may not have started yet; the parent took the lock first.
			t.Fatal("[AC-061] the locks were free while the command had not yet run: the duplicates must hold them")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawBusy {
		t.Error("[AC-061][M2] the locks were not busy while the child lived")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatalf("[AC-061] the locks must be free after the child ended: %v", err)
	}
	after.Close()
}

func TestLock_PD_AC061_UnsafeFilesAndDirectoriesAreR16(t *testing.T) {
	t.Run("link as lock file", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Symlink("/etc/passwd", filepath.Join(root, aptLockRel[0])); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lock file with a second link", func(t *testing.T) {
		root := lockRoot(t)
		p := filepath.Join(root, aptLockRel[0])
		if err := os.WriteFile(p, nil, 0640); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(p, p+".other"); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("group-writable lock file", func(t *testing.T) {
		root := lockRoot(t)
		p := filepath.Join(root, aptLockRel[1])
		if err := os.WriteFile(p, nil, 0640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0660); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lock file owned by another user", func(t *testing.T) {
		root := lockRoot(t)
		p := filepath.Join(root, aptLockRel[1])
		if err := os.WriteFile(p, nil, 0640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(p, 12345, 12345); err != nil {
			t.Skipf("cannot chown: %v", err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lists directory missing", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Remove(filepath.Join(root, "var/lib/apt/lists")); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lists directory writable by others", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Chmod(filepath.Join(root, "var/lib/apt/lists"), 0777); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("cache directory is a link", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Symlink("/tmp", filepath.Join(root, "var/cache/apt")); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("cache archives is a file", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.MkdirAll(filepath.Join(root, "var/cache/apt"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "var/cache/apt/archives"), nil, 0644); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
}

func TestLock_PD_AC061_BadConfigurationAndCancel(t *testing.T) {
	root := lockRoot(t)
	if _, err := acquireAptLocks(context.Background(), aptLockConfig{Root: root}); err == nil {
		t.Error("[AC-061] a zero wait must be refused")
	}
	holder, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := testLockConfig(root, newClock())
	cfg.Sleep = sleepContext
	if _, err := acquireAptLocks(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Errorf("[AC-061] a cancelled wait returned %v, want context.Canceled", err)
	}
}

func TestLock_PD_AC061_ChildFilesNeedHeldLocks(t *testing.T) {
	var s *aptLockSet
	if _, err := s.ChildFiles(); err == nil {
		t.Error("[AC-061] ChildFiles of nothing must fail")
	}
	if err := s.Close(); err != nil {
		t.Errorf("[AC-061] Close of nothing: %v", err)
	}
	root := lockRoot(t)
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	set.Close()
	if _, err := set.ChildFiles(); err == nil {
		t.Error("[AC-061] ChildFiles after Close must fail")
	}
}

func TestDpkgJournal_PD_AC076_ReadsTheDirectoryAndNeverWrites(t *testing.T) {
	requireRoot(t)
	dir := filepath.Join(t.TempDir(), "updates")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if nonEmpty, err := readDpkgJournalAt(dir); err != nil || nonEmpty {
		t.Fatalf("[AC-076] empty journal: nonEmpty %v, err %v", nonEmpty, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0001"), []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}
	if nonEmpty, err := readDpkgJournalAt(dir); err != nil || !nonEmpty {
		t.Fatalf("[AC-076] journal with an entry: nonEmpty %v, err %v", nonEmpty, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("[AC-076] the reader changed the journal: %d entries left", len(entries))
	}
}

func TestDpkgJournal_PD_AC076_UnreadableOrUnsafeIsAnError(t *testing.T) {
	requireRoot(t)
	base := t.TempDir()
	if _, err := readDpkgJournalAt(filepath.Join(base, "missing")); err == nil {
		t.Error("[AC-076] a missing journal directory must be an error, not an empty journal")
	}
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0777); err != nil {
		t.Fatal(err)
	}
	if _, err := readDpkgJournalAt(open); err == nil {
		t.Error("[AC-076] a journal directory that others can write must be an error")
	}
	target := filepath.Join(base, "real")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readDpkgJournalAt(link); err == nil {
		t.Error("[AC-076] a journal directory that is a link must be an error")
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readDpkgJournalAt(file); err == nil {
		t.Error("[AC-076] a journal path that is a file must be an error")
	}
}

func TestReader_PD_AC050_StreamsAreSeparatedAndExitCodeIsData(t *testing.T) {
	allow := func(string, []string) bool { return true }
	out, err := runPlanCommand(context.Background(), allow, planCommandSpec{
		Command: planCommand{Path: "/bin/sh", Args: []string{"-c", "echo to-out; echo to-err >&2; exit 3"}},
		Limits:  CommandLimits{Timeout: 10 * time.Second, Grace: time.Second},
	})
	if err != nil {
		t.Fatalf("[AC-050] a non-zero exit is data, not an error: %v", err)
	}
	if out.Stdout != "to-out\n" || out.Stderr != "to-err\n" || out.ExitCode != 3 || out.Unusable() || out.Succeeded() {
		t.Errorf("[AC-050] output = %+v", out)
	}
}

func TestReader_PD_AC050_OutputIsBoundedAndMarkedCut(t *testing.T) {
	allow := func(string, []string) bool { return true }
	out, err := runPlanCommand(context.Background(), allow, planCommandSpec{
		Command: planCommand{Path: "/bin/sh", Args: []string{"-c", "i=0; while [ $i -lt 2000 ]; do echo 0123456789; echo 0123456789 >&2; i=$((i+1)); done"}},
		Limits:  CommandLimits{Timeout: 10 * time.Second, Grace: time.Second, StdoutBytes: 100, StderrBytes: 50},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Stdout) != 100 || !out.StdoutCut || len(out.Stderr) != 50 || !out.StderrCut {
		t.Errorf("[AC-050] stdout %d cut %v, stderr %d cut %v; want 100/true and 50/true", len(out.Stdout), out.StdoutCut, len(out.Stderr), out.StderrCut)
	}
	if !out.Unusable() {
		t.Error("[AC-050] a cut stream must be unusable")
	}
	if _, err := parseFullPlan(out); err == nil {
		t.Error("[AC-050] a cut stream must be refused by the parser")
	}
}

func TestReader_PD_AC050_TimeoutKillsAndIsReported(t *testing.T) {
	allow := func(string, []string) bool { return true }
	start := time.Now()
	out, err := runPlanCommand(context.Background(), allow, planCommandSpec{
		Command: planCommand{Path: "/bin/sleep", Args: []string{"30"}},
		Limits:  CommandLimits{Timeout: 300 * time.Millisecond, Grace: 500 * time.Millisecond},
	})
	if err != nil {
		t.Fatalf("[AC-050] %v", err)
	}
	if !out.TimedOut || !out.Unusable() {
		t.Errorf("[AC-050] output = %+v, want timed out", out)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("[AC-050] the command was killed after %v, want within the timeout and grace", took)
	}
}

func TestReader_PD_AC050_CancelledContextIsAnError(t *testing.T) {
	allow := func(string, []string) bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	_, err := runPlanCommand(ctx, allow, planCommandSpec{
		Command: planCommand{Path: "/bin/sleep", Args: []string{"30"}},
		Limits:  CommandLimits{Timeout: 20 * time.Second, Grace: 500 * time.Millisecond},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("[AC-050] err = %v, want context.Canceled", err)
	}
}

func TestReader_PD_AC060_OnlyAllowedCommandsRunAndFilesAreClosedAnyway(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, err = runPlanCommand(context.Background(), func(string, []string) bool { return false }, planCommandSpec{
		Command: planCommand{Path: "/bin/true"}, Limits: CommandLimits{Timeout: time.Second, Grace: time.Second}, Files: []*os.File{r},
	})
	if err == nil {
		t.Fatal("[AC-060] a command outside the plan ran")
	}
	if _, err := r.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Errorf("[AC-061] the descriptor handed to a refused command is still open: %v", err)
	}
	if _, err := runPlanCommand(context.Background(), nil, planCommandSpec{Command: planCommand{Path: "/bin/true"}, Limits: CommandLimits{Timeout: time.Second, Grace: time.Second}}); err == nil {
		t.Error("[AC-060] a nil check must refuse everything")
	}
	allow := func(string, []string) bool { return true }
	for _, lim := range []CommandLimits{{}, {Timeout: time.Second}, {Grace: time.Second}} {
		if _, err := runPlanCommand(context.Background(), allow, planCommandSpec{Command: planCommand{Path: "/bin/true"}, Limits: lim}); err == nil {
			t.Errorf("[AC-050] limits %+v: a command without a timeout and a grace must not run", lim)
		}
	}
}

type failingSink struct{ n int }

func (f *failingSink) Write(p []byte) (int, error) {
	f.n += len(p)
	if f.n > 100 {
		return 0, errIndexTooLarge
	}
	return len(p), nil
}

func TestReader_PD_AC033_SinkErrorEndsTheCommand(t *testing.T) {
	allow := func(string, []string) bool { return true }
	start := time.Now()
	_, err := runPlanCommand(context.Background(), allow, planCommandSpec{
		Command: planCommand{Path: "/bin/sh", Args: []string{"-c", "while true; do echo 0123456789012345678901234567890123456789; done"}},
		Limits:  CommandLimits{Timeout: 20 * time.Second, Grace: time.Second},
		Sink:    &failingSink{},
	})
	if !errors.Is(err, errIndexTooLarge) {
		t.Errorf("[AC-033] err = %v, want the sink's error", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("[AC-033] the command was not stopped when the sink failed")
	}
}

func TestReader_PD_AC033_SinkReadsAWholeList(t *testing.T) {
	allow := func(string, []string) bool { return true }
	offers := newIndexOffers()
	r := newIndexReader(map[string]bool{"sec-a": true}, offers, newListBudget(MaxIndexBytes))
	text := mustRecording(t, "trixie", "packages_sec.stdout")
	path := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
	out, err := runPlanCommand(context.Background(), allow, planCommandSpec{
		Command: planCommand{Path: "/bin/cat", Args: []string{path}}, Limits: CommandLimits{Timeout: 10 * time.Second, Grace: time.Second}, Sink: r,
	})
	if err != nil || out.ExitCode != 0 {
		t.Fatalf("[AC-033] %+v, %v", out, err)
	}
	if err := r.finish(out); err != nil || !offers.Has("sec-a", "all", "2") {
		t.Errorf("[AC-033] finish %v, offers sec-a = %v", err, offers.Has("sec-a", "all", "2"))
	}
}

func TestReader_PD_AC050_OSReleaseFallsBackWhenItIsALink(t *testing.T) {
	requireRoot(t)
	dir := t.TempDir()
	for _, d := range []string{"etc", "usr/lib"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	real := filepath.Join(dir, "usr/lib/os-release")
	if err := os.WriteFile(real, []byte("ID=debian\nVERSION_CODENAME=trixie\n"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "etc/os-release")
	if err := os.Symlink(osReleaseLinkTarget, link); err != nil {
		t.Fatal(err)
	}
	o, err := readOSReleaseAt(link, real)
	if err != nil || o.ID != "debian" || o.Codename != "trixie" {
		t.Fatalf("[AC-033] os-release = %+v, %v", o, err)
	}
	if _, err := readOSReleaseAt(link, filepath.Join(dir, "none")); err == nil {
		t.Error("[AC-033] no readable os-release must refuse")
	} else {
		wantRefusal(t, err, PlanRefuseSecurityUnknown)
	}
	// A missing /etc/os-release falls back as well.
	if o, err := readOSReleaseAt(filepath.Join(dir, "etc/missing"), real); err != nil || o.Codename != "trixie" {
		t.Errorf("[AC-033] a missing file: %+v, %v", o, err)
	}
	// A link that goes anywhere else is no reason to read another file (S8-12).
	other := filepath.Join(dir, "etc/other")
	if err := os.Symlink(real, other); err != nil {
		t.Fatal(err)
	}
	if _, err := readOSReleaseAt(other, real); err == nil {
		t.Error("[AC-033][S8-12] a link to an absolute path fell back")
	} else {
		wantRefusal(t, err, PlanRefuseSecurityUnknown)
	}
	// A file that is too large is not replaced by the fallback either.
	big := filepath.Join(dir, "etc/big")
	if err := os.WriteFile(big, []byte(strings.Repeat("A=b\n", MaxOSReleaseBytes)), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readOSReleaseAt(big, real); err == nil {
		t.Error("[AC-033][S8-12] an oversized file fell back")
	}
}

func TestReader_PD_C22_ExtendedStatesMissingFileMeansNoMarks(t *testing.T) {
	requireRoot(t)
	dir := t.TempDir()
	m, err := readAutoMarksAt(filepath.Join(dir, "none"), "amd64")
	if err != nil || m.IsAuto("foo", "amd64") {
		t.Fatalf("[X6] a missing file: %v", err)
	}
	p := filepath.Join(dir, "extended_states")
	if err := os.WriteFile(p, []byte("Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m, err = readAutoMarksAt(p, "amd64")
	if err != nil || !m.IsAuto("foo", "amd64") {
		t.Fatalf("[X6] read: %v", err)
	}
	if err := os.WriteFile(p, []byte("junk\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = readAutoMarksAt(p, "amd64"); err == nil {
		t.Error("[X6] a file that does not parse must refuse")
	}
	if err := os.Chmod(p, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err = readAutoMarksAt(p, "amd64"); err == nil {
		t.Error("[X6] a file that others can write must refuse")
	}
}

// The helper process of the next test. It takes the locks, hands them to a
// child that sleeps, tells its parent, and then waits to be killed.
func TestLockHelperProcess_PD_AC061(t *testing.T) {
	root := os.Getenv("RIOT_LOCK_HELPER_ROOT")
	if root == "" {
		t.Skip("only runs as the helper of TestLock_PD_AC061_ChildKeepsTheLockWhenTheParentIsKilled")
	}
	set, err := acquireAptLocks(context.Background(), aptLockConfig{Root: root, Wait: 3 * time.Second, Poll: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	files, err := set.ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	// runPlanCommand blocks until the child ends; the parent kills this process
	// first. The child is a sleep that outlives it.
	go func() {
		_, _ = runPlanCommand(context.Background(), func(string, []string) bool { return true }, planCommandSpec{
			Command: planCommand{Path: "/bin/sleep", Args: []string{"4"}},
			Limits:  CommandLimits{Timeout: time.Minute, Grace: time.Second},
			Files:   files,
		})
	}()
	time.Sleep(500 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(root, "ready"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Minute)
}

func TestLock_PD_AC061_ChildKeepsTheLockWhenTheParentIsKilled(t *testing.T) {
	root := lockRoot(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess_PD_AC061$")
	cmd.Env = append(os.Environ(), "RIOT_LOCK_HELPER_ROOT="+root)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := false
	defer func() {
		if !reaped {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("[AC-061] the helper process did not start its child in time")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	reaped = true
	cfg := aptLockConfig{Root: root, Wait: 500 * time.Millisecond, Poll: 100 * time.Millisecond}
	if _, err := acquireAptLocks(context.Background(), cfg); RefusalCode(err) != PlanRefuseBusy {
		t.Errorf("[AC-061][M2] the parent was killed, its child still runs, and the locks are gone: %v", err)
	}
	// The child ends after 4 seconds; then the locks are free again.
	cfg.Wait = 10 * time.Second
	set, err := acquireAptLocks(context.Background(), cfg)
	if err != nil {
		t.Fatalf("[AC-061] the locks must be free once the child has ended: %v", err)
	}
	set.Close()
}
