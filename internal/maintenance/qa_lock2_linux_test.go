//go:build linux

package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). Second batch of Linux probes,
// written after the mutation checks. Like the slice's own tests they need root.

func qaCloexec(t *testing.T, f *os.File) bool {
	t.Helper()
	rc, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags int
	var ferr error
	if err = rc.Control(func(fd uintptr) { flags, ferr = unix.FcntlInt(fd, unix.F_GETFD, 0) }); err != nil || ferr != nil {
		t.Fatal(err, ferr)
	}
	return flags&unix.FD_CLOEXEC != 0
}

// A lock descriptor that is not close-on-exec would leak into every other child
// of the helper and keep the locks alive after the run. Only the duplicates that
// are handed to one command are meant to be inherited, and those are made
// close-on-exec too, so that Go's own exec is the only way they reach a child.
// Covers AC-061
func TestLock_PD_AC061_QA_DescriptorsAreCloseOnExec(t *testing.T) {
	root := lockRoot(t)
	set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	for _, f := range set.files {
		if !qaCloexec(t, f) {
			t.Errorf("[AC-061] %s is not close-on-exec", f.Name())
		}
	}
	dups, err := set.ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	defer closeFiles(dups)
	for _, f := range dups {
		if !qaCloexec(t, f) {
			t.Errorf("[AC-061] a duplicate of %s is not close-on-exec", f.Name())
		}
		if f.Fd() < 3 {
			t.Errorf("[AC-061] a duplicate sits on descriptor %d", f.Fd())
		}
	}
}

// A cache directory that exists but is owned by someone else, or can be written
// by others, is not a safe place for the archives lock.
// Covers AC-061
func TestLock_PD_AC061_QA_ExistingCacheDirMustBeRootOwnedAndClosed(t *testing.T) {
	t.Run("writable by others", func(t *testing.T) {
		root := lockRoot(t)
		for _, d := range []string{"var/cache/apt", "var/cache/apt/archives"} {
			if err := os.Mkdir(filepath.Join(root, d), 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(root, "var/cache/apt/archives"), 0777); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("owned by another user", func(t *testing.T) {
		root := lockRoot(t)
		for _, d := range []string{"var/cache/apt", "var/cache/apt/archives"} {
			if err := os.Mkdir(filepath.Join(root, d), 0755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chown(filepath.Join(root, "var/cache/apt/archives"), 12345, 12345); err != nil {
			t.Skipf("cannot chown: %v", err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("apt directory writable by group", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Mkdir(filepath.Join(root, "var/cache/apt"), 0775); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(root, "var/cache/apt"), 0775); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
}

// The production wait is 120 seconds with a one second poll (ADD AD-004).
// Covers AC-061
func TestLock_PD_AC061_QA_ProductionWaitIsTheDesignedOne(t *testing.T) {
	cfg := defaultAptLockConfig()
	if cfg.Wait != 120*time.Second || cfg.Poll != time.Second || aptLockWait != 120*time.Second || aptLockPoll != time.Second || cfg.Root != "/" {
		t.Errorf("[AC-061] default lock config %+v, want 120 s wait, 1 s poll, root /", cfg)
	}
}

// A stream that is exactly at its cap is complete; one byte more is cut. The
// defaults are 4 MiB for stdout and 256 KiB for stderr.
// Covers AC-050
func TestReader_PD_AC050_QA_CapsAreExactAndDefaultsAreTheDesignedOnes(t *testing.T) {
	allow := func(string, []string) bool { return true }
	run := func(script string, lim CommandLimits) PlanOutput {
		lim.Timeout, lim.Grace = 20*time.Second, 2*time.Second
		out, err := runPlanCommand(context.Background(), allow, planCommandSpec{Command: planCommand{Path: "/bin/sh", Args: []string{"-c", script}}, Limits: lim})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := run("head -c 100 /dev/zero | tr '\\0' x", CommandLimits{StdoutBytes: 100})
	if out.StdoutCut || len(out.Stdout) != 100 {
		t.Errorf("[AC-050] 100 bytes at a cap of 100: cut %v, %d bytes", out.StdoutCut, len(out.Stdout))
	}
	out = run("head -c 101 /dev/zero | tr '\\0' x", CommandLimits{StdoutBytes: 100})
	if !out.StdoutCut || len(out.Stdout) != 100 {
		t.Errorf("[AC-050] 101 bytes at a cap of 100: cut %v, %d bytes", out.StdoutCut, len(out.Stdout))
	}
	out = run("head -c 4194304 /dev/zero | tr '\\0' x", CommandLimits{})
	if out.StdoutCut || len(out.Stdout) != MaxSimulationBytes {
		t.Errorf("[AC-050] default stdout cap: cut %v, %d bytes", out.StdoutCut, len(out.Stdout))
	}
	out = run("head -c 4194305 /dev/zero | tr '\\0' x", CommandLimits{})
	if !out.StdoutCut {
		t.Errorf("[AC-050] 4 MiB + 1 byte on stdout was not cut by default")
	}
	out = run("head -c 262144 /dev/zero | tr '\\0' x >&2", CommandLimits{})
	if out.StderrCut || len(out.Stderr) != MaxSimulationErrBytes {
		t.Errorf("[AC-050] default stderr cap: cut %v, %d bytes", out.StderrCut, len(out.Stderr))
	}
	out = run("head -c 262145 /dev/zero | tr '\\0' x >&2", CommandLimits{})
	if !out.StderrCut {
		t.Errorf("[AC-050] 256 KiB + 1 byte on stderr was not cut by default")
	}
}

// extended_states and os-release are read without trusting a file that others can
// write or that is larger than its limit.
// Covers C22, AC-033
func TestReader_PD_C22_QA_SafeReadsRefuseWritableAndOversizeFiles(t *testing.T) {
	requireRoot(t)
	dir := t.TempDir()
	write := func(name string, size int, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		data := []byte(strings.Repeat("#", size))
		if err := os.WriteFile(p, data, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := readAutoMarksAt(write("es-ok", 0, 0644), qaNative); err != nil {
		t.Errorf("[C22] an empty extended_states: %v", err)
	}
	for name, mode := range map[string]os.FileMode{"es-group": 0664, "es-other": 0646} {
		_, err := readAutoMarksAt(write(name, 0, mode), qaNative)
		wantRefusal(t, err, PlanRefusePlanUnverified)
	}
	_, err := readAutoMarksAt(write("es-big", MaxExtendedStatesBytes+1, 0644), qaNative)
	wantRefusal(t, err, PlanRefusePlanUnverified)

	good := "ID=debian\nVERSION_CODENAME=bookworm\n"
	pGood := filepath.Join(dir, "os-good")
	if err = os.WriteFile(pGood, []byte(good), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(pGood, 0644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "os-missing")
	if o, err := readOSReleaseAt(pGood, missing); err != nil || o.ID != "debian" {
		t.Errorf("[AC-033] a good os-release: %+v %v", o, err)
	}
	bad := filepath.Join(dir, "os-writable")
	if err = os.WriteFile(bad, []byte(good), 0666); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(bad, 0666); err != nil {
		t.Fatal(err)
	}
	if _, err = readOSReleaseAt(bad, missing); err == nil {
		t.Errorf("[AC-033] a world-writable os-release was read")
	}
	// S8-12: a file that is there but unsafe is not a reason to read another one.
	if o, err := readOSReleaseAt(bad, pGood); RefusalCode(err) != PlanRefuseSecurityUnknown {
		t.Errorf("[AC-033][S8-12] an unsafe primary must refuse and not fall back: %+v %v", o, err)
	}
	big := filepath.Join(dir, "os-big")
	if err = os.WriteFile(big, []byte(good+"#"+strings.Repeat("c", MaxOSReleaseBytes)), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(big, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = readOSReleaseAt(big, missing); err == nil {
		t.Errorf("[AC-033] an oversize os-release was read")
	}
}

// The journal of the real system: the production path is the one dpkg uses.
// Covers AC-076
func TestDpkgJournal_PD_AC076_QA_ProductionPathIsDpkgsOwn(t *testing.T) {
	requireRoot(t)
	entries, err := os.ReadDir("/var/lib/dpkg/updates")
	if err != nil {
		t.Skipf("no dpkg journal directory on this system: %v", err)
	}
	nonEmpty, rerr := readDpkgJournal()
	if rerr != nil {
		t.Fatalf("[AC-076] the production journal could not be read: %v", rerr)
	}
	if nonEmpty != (len(entries) > 0) {
		t.Errorf("[AC-076] journal non-empty = %v, directory holds %d entries", nonEmpty, len(entries))
	}
}
