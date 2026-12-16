//go:build linux

package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// Added by QA Engineer (PATCH-DASH-001 slice 8). Lock probes that the slice's own
// tests leave open. Like theirs, they need root.

// A lock file that is a FIFO or a directory, or a lock directory that is a link,
// is R16 and nothing stays locked.
// Covers AC-061
func TestLock_PD_AC061_QA_OddLockFilesAndDirectoriesAreR16(t *testing.T) {
	t.Run("lock file is a FIFO", func(t *testing.T) {
		root := lockRoot(t)
		if err := syscall.Mkfifo(filepath.Join(root, aptLockRel[0]), 0640); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lock file is a directory", func(t *testing.T) {
		root := lockRoot(t)
		if err := os.Mkdir(filepath.Join(root, aptLockRel[1]), 0755); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
	})
	t.Run("lists directory is a link", func(t *testing.T) {
		root := lockRoot(t)
		target := filepath.Join(root, "elsewhere")
		if err := os.Mkdir(target, 0755); err != nil {
			t.Fatal(err)
		}
		lists := filepath.Join(root, "var/lib/apt/lists")
		if err := os.Remove(lists); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, lists); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
		if _, serr := os.Stat(filepath.Join(target, "lock")); serr == nil {
			t.Errorf("[AC-061] a lock file was created through the link")
		}
	})
	t.Run("dpkg directory is a link", func(t *testing.T) {
		root := lockRoot(t)
		target := filepath.Join(root, "elsewhere")
		if err := os.Mkdir(target, 0755); err != nil {
			t.Fatal(err)
		}
		dpkg := filepath.Join(root, "var/lib/dpkg")
		if err := os.Remove(dpkg); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, dpkg); err != nil {
			t.Fatal(err)
		}
		_, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
		if _, serr := os.Stat(filepath.Join(target, "lock-frontend")); serr == nil {
			t.Errorf("[AC-061] a lock file was created through the link")
		}
	})
	t.Run("a refusal leaves no lock behind", func(t *testing.T) {
		root := lockRoot(t)
		// The second file is unusable, so the first was opened and locked before the refusal.
		if err := os.Mkdir(filepath.Join(root, aptLockRel[1]), 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock())); err == nil {
			t.Fatal("[AC-061] expected a refusal")
		}
		if err := os.Remove(filepath.Join(root, aptLockRel[1])); err != nil {
			t.Fatal(err)
		}
		set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		if err != nil {
			t.Fatalf("[AC-061] the first lock stayed held after the refusal: %v", err)
		}
		set.Close()
	})
}

// A full disk (no free inode, or no free block) must end in R16 and must not leave
// a lock held. The test needs a small file system; it is skipped unless
// RIOT_QA_FULLFS_ROOT names the root of one, for example a tmpfs mounted with
// nr_inodes=24: docker run --tmpfs /qafull:size=64k,nr_inodes=24 -e RIOT_QA_FULLFS_ROOT=/qafull
// Covers AC-061
func TestLock_PD_AC061_QA_FullDiskIsR16AndHoldsNothing(t *testing.T) {
	requireRoot(t)
	base := os.Getenv("RIOT_QA_FULLFS_ROOT")
	if base == "" {
		t.Skip("set RIOT_QA_FULLFS_ROOT to a small file system to run this test")
	}
	for _, withCacheDirs := range []bool{false, true} {
		root, err := os.MkdirTemp(base, "lockfull")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(root, 0755); err != nil {
			t.Fatal(err)
		}
		dirs := []string{"var", "var/lib", "var/lib/dpkg", "var/lib/apt", "var/lib/apt/lists", "var/cache"}
		if withCacheDirs {
			dirs = append(dirs, "var/cache/apt", "var/cache/apt/archives")
		}
		for _, d := range dirs {
			if err = os.Mkdir(filepath.Join(root, d), 0755); err != nil {
				t.Fatal(err)
			}
		}
		filler := filepath.Join(root, "filler")
		if err = os.Mkdir(filler, 0755); err != nil {
			t.Fatal(err)
		}
		n := 0
		for ; n < 10000; n++ {
			f, ferr := os.OpenFile(filepath.Join(filler, "f"+strconv.Itoa(n)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if ferr != nil {
				break
			}
			f.Close()
		}
		if n >= 10000 {
			t.Fatalf("the file system at %s is not small enough to fill", base)
		}
		_, err = acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		wantRefusal(t, err, PlanRefusePlanUnverified)
		if err = os.RemoveAll(filler); err != nil {
			t.Fatal(err)
		}
		set, err := acquireAptLocks(context.Background(), testLockConfig(root, newClock()))
		if err != nil {
			t.Fatalf("[AC-061] cache dirs %v: the locks were not free after the full disk ended: %v", withCacheDirs, err)
		}
		set.Close()
		if err = os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
	}
}

// Finding S8-04 (medium), fixed at the reader: a command that fails, times out or
// is cut leaves the list unfinished, and an unfinished list is R13 and never
// complete. The test asserted the defect; it now asserts the refusal.
// Covers AC-033
func TestReader_PD_AC033_QA_S8_04_FailedCommandDoesNotFinishTheList(t *testing.T) {
	allow := func(string, []string) bool { return true }
	for name, script := range map[string]string{
		"exit 100":           "printf 'Package: other\\nVersion: 1\\nArchitecture: all\\n\\n'; exit 100",
		"cut inside a line":  "printf 'Package: other\\nVersion: 1\\nArchitecture: al'; exit 0",
		"cut before blank":   "printf 'Package: other\\nVersion: 1\\nArchitecture: all\\n'; exit 0",
		"nothing and exit 0": "exit 0",
	} {
		offers := newIndexOffers()
		reader := newIndexReader(map[string]bool{"sec-a": true}, offers, newListBudget(MaxIndexBytes))
		out, err := runPlanCommand(context.Background(), allow, planCommandSpec{
			Command: planCommand{Path: "/bin/sh", Args: []string{"-c", script}},
			Limits:  CommandLimits{Timeout: 10e9, Grace: 2e9},
			Sink:    reader,
		})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ferr := reader.finish(out)
		if RefusalCode(ferr) != PlanRefuseSecurityUnknown {
			t.Errorf("[AC-033] %s: finish = %v, want %s", name, ferr, PlanRefuseSecurityUnknown)
		}
		if offers.complete() {
			t.Errorf("[AC-033] %s: the offers of an unfinished list are complete", name)
		}
	}
}
