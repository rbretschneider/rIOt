//go:build linux

package maintenance

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Tests for the survivors of the QA mutation run of slice 8 in the lock set
// (lk-*), the journal (jr-*) and the reader (rd-*), and for the fixes of S8-12.

// lk-create-mode, lk-dir-*: new files and directories get their mode whatever
// the umask is.
// Covers AC-061
func TestLock_PD_AC061_NewFilesAndDirectoriesIgnoreTheUmask(t *testing.T) {
	root := lockRoot(t)
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	set, err := acquireAptLocks(context.Background(), aptLockConfig{Root: root, Wait: 3e9, Poll: 1e9})
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	for rel, want := range map[string]os.FileMode{
		"var/cache/apt": 0o755, "var/cache/apt/archives": 0o755,
		"var/lib/dpkg/lock-frontend": 0o640, "var/lib/apt/lists/lock": 0o640, "var/cache/apt/archives/lock": 0o640,
	} {
		st, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("[AC-061] %s has mode %o, want %o under umask 077", rel, st.Mode().Perm(), want)
		}
	}
	if now := syscall.Umask(0o077); now != 0o077 {
		t.Errorf("[AC-061] the umask is %o after the call, want 077 restored", now)
	}
}

// lk-excl and S8-12: another program creates the lock file at the same moment.
// Every attempt must end with a usable file, not with "exists".
// Covers AC-061
func TestLock_PD_AC061_LockFileCreatedByAnotherProgramAtTheSameMoment(t *testing.T) {
	root := lockRoot(t)
	path := filepath.Join(root, "var/lib/dpkg/lock-frontend")
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	files := make(chan *os.File, 32)
	start := make(chan struct{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f, err := openLockFile(path)
			if err != nil {
				errs <- err
				return
			}
			files <- f
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(files)
	for err := range errs {
		t.Errorf("[AC-061][S8-12] a racing open of a new lock file failed: %v", err)
	}
	for f := range files {
		_ = f.Close()
	}
}

// lk-cloexec, lk-dupfd*: the duplicates of the locks are close-on-exec, so no
// other child inherits them; only the one the section passes does.
// Covers AC-061
func TestLock_PD_AC061_DuplicatesAreCloseOnExecAndShareTheLock(t *testing.T) {
	root := lockRoot(t)
	set, err := acquireAptLocks(context.Background(), aptLockConfig{Root: root, Wait: 3e9, Poll: 1e9})
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	dups, err := set.ChildFiles()
	if err != nil {
		t.Fatal(err)
	}
	defer closeFiles(dups)
	if len(dups) != 3 {
		t.Fatalf("[AC-061] %d duplicates, want 3", len(dups))
	}
	for i, d := range dups {
		flags, err := unix.FcntlInt(d.Fd(), unix.F_GETFD, 0)
		if err != nil {
			t.Fatal(err)
		}
		if flags&unix.FD_CLOEXEC == 0 {
			t.Errorf("[AC-061] duplicate %d is not close-on-exec", i)
		}
		if d.Fd() < 3 {
			t.Errorf("[AC-061] duplicate %d is descriptor %d, below 3", i, d.Fd())
		}
		if d.Name() != set.files[i].Name() {
			t.Errorf("[AC-061] duplicate %d names %s, want %s", i, d.Name(), set.files[i].Name())
		}
	}
}

// jr-dir, jr-walk: the journal directory and every parent are checked, not only
// the leaf.
// Covers AC-076
func TestDpkgJournal_PD_AC076_EveryParentIsChecked(t *testing.T) {
	requireRoot(t)
	base := t.TempDir()
	dir := filepath.Join(base, "var", "lib", "dpkg", "updates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for p := dir; p != filepath.Dir(base); p = filepath.Dir(p) {
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if nonEmpty, err := readDpkgJournalAt(dir); err != nil || nonEmpty {
		t.Fatalf("[AC-076] a clean journal: %v, %v", nonEmpty, err)
	}
	// A parent that others can write to.
	if err := os.Chmod(filepath.Join(base, "var", "lib"), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := readDpkgJournalAt(dir); err == nil {
		t.Errorf("[AC-076] a journal below a world-writable parent was read")
	}
	if err := os.Chmod(filepath.Join(base, "var", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A parent owned by someone else.
	if err := os.Chown(filepath.Join(base, "var"), 12345, 12345); err != nil {
		t.Skipf("cannot chown: %v", err)
	}
	if _, err := readDpkgJournalAt(dir); err == nil {
		t.Errorf("[AC-076] a journal below a parent of another owner was read")
	}
}

// rd-os-mode, rd-marks-*: the files read by the section are root-owned, mode
// 0644 at most.
// Covers AC-050
func TestReader_PD_AC050_ReadsOnlyPlainRootFiles(t *testing.T) {
	requireRoot(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "os-release")
	if err := os.WriteFile(path, []byte("ID=debian\nVERSION_CODENAME=trixie\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readOSReleaseAt(path, filepath.Join(dir, "none")); err != nil {
		t.Fatalf("[AC-050] a plain file: %v", err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := readOSReleaseAt(path, filepath.Join(dir, "none")); err == nil {
		t.Errorf("[AC-050] a file that others can write was read")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 12345, 12345); err != nil {
		t.Skipf("cannot chown: %v", err)
	}
	if _, err := readOSReleaseAt(path, filepath.Join(dir, "none")); err == nil {
		t.Errorf("[AC-050] a file of another owner was read")
	}
	marks := filepath.Join(dir, "extended_states")
	if err := os.WriteFile(marks, []byte("Package: foo\nArchitecture: amd64\nAuto-Installed: 1\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(marks, 12345, 12345); err != nil {
		t.Fatal(err)
	}
	if _, err := readAutoMarksAt(marks, "amd64"); err == nil {
		t.Errorf("[AC-050] marks of another owner were read")
	}
}
