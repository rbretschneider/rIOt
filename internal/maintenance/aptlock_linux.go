//go:build linux

package maintenance

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The three package locks of the locked section (PATCH-DASH-001 AD-004, SEC-002,
// SEC-020, C3, C4, C22).
//
// From the plan to the verified result no other apt or dpkg run may change the
// packages or the lists. Root takes apt's own lock files as open file
// description (OFD) locks. They belong to the open file description, not to the
// process: closing another descriptor of the same file does not drop them, and a
// child that inherits the descriptor keeps them for as long as it lives. A
// helper that is killed during the install therefore leaves the lock with apt,
// and nobody else can start until apt ends (M2). The locks are never released
// with F_UNLCK, because a child may share them; they end when the last
// descriptor is closed.

// Bounds of the lock wait (AD-004).
const (
	// aptLockWait is the longest total wait for all three locks.
	aptLockWait = 120 * time.Second
	// aptLockPoll is the pause between two all-or-nothing attempts.
	aptLockPoll = time.Second
)

// aptLockRel are the lock files in the order they are taken. /var/lib/dpkg/lock
// is not among them: dpkg needs it itself.
var aptLockRel = [3]string{
	"var/lib/dpkg/lock-frontend",
	"var/lib/apt/lists/lock",
	"var/cache/apt/archives/lock",
}

// aptLockConfig configures acquireAptLocks. Root, the clock and the sleep exist
// for tests; defaultAptLockConfig is the production value.
type aptLockConfig struct {
	// Root is the directory the paths of aptLockRel are relative to: "/".
	Root       string
	Wait, Poll time.Duration
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) error
}

// defaultAptLockConfig waits up to 120 seconds, polling once a second.
func defaultAptLockConfig() aptLockConfig {
	return aptLockConfig{Root: "/", Wait: aptLockWait, Poll: aptLockPoll, Now: time.Now, Sleep: sleepContext}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// aptLockSet holds the three lock descriptors.
type aptLockSet struct {
	files []*os.File
}

// ofdLayoutOK checks that unix.Flock_t has the layout of the kernel's struct
// flock64, which is what fcntl(F_OFD_SETLK) reads. On 64-bit systems and on
// 32-bit ARM it is 32 bytes with l_start at 8, l_len at 16 and l_pid at 24; on
// 32-bit x86 the structure is packed and 24 bytes. x/sys uses fcntl64 on the
// 32-bit systems. Any other layout refuses to lock: a wrong layout would take no
// lock at all, silently.
func ofdLayoutOK() bool {
	var lk unix.Flock_t
	switch unsafe.Sizeof(lk) {
	case 32:
		return unsafe.Offsetof(lk.Whence) == 2 && unsafe.Offsetof(lk.Start) == 8 && unsafe.Offsetof(lk.Len) == 16 && unsafe.Offsetof(lk.Pid) == 24
	case 24:
		return unsafe.Offsetof(lk.Whence) == 2 && unsafe.Offsetof(lk.Start) == 4 && unsafe.Offsetof(lk.Len) == 12 && unsafe.Offsetof(lk.Pid) == 20
	}
	return false
}

// acquireAptLocks takes all three locks or none. If one is busy it closes those
// it holds, waits cfg.Poll and tries again, so there is no hold-and-wait and no
// deadlock with any other order. After cfg.Wait in total it refuses with
// refused_busy (R6). A lock file or directory that cannot be used safely is R16.
// A cancelled context ends the wait with the context's error.
func acquireAptLocks(ctx context.Context, cfg aptLockConfig) (*aptLockSet, error) {
	if !ofdLayoutOK() {
		return nil, refuse(PlanRefusePlanUnverified, "the lock structure of this system is not one that is known to work")
	}
	if cfg.Root == "" {
		cfg.Root = "/"
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleepContext
	}
	if cfg.Poll <= 0 || cfg.Wait <= 0 {
		return nil, errors.New("the lock wait and poll must be positive")
	}
	if err := ensureCacheDirs(cfg.Root); err != nil {
		return nil, err
	}
	deadline := cfg.Now().Add(cfg.Wait)
	// The attempts are counted as well as timed, so a clock that never advances
	// cannot make the loop endless.
	attempts := int(cfg.Wait/cfg.Poll) + 2
	for attempt := 0; ; attempt++ {
		set, busy, err := tryAptLocks(cfg.Root)
		if err != nil {
			return nil, err
		}
		if set != nil {
			return set, nil
		}
		if attempt+1 >= attempts || !cfg.Now().Before(deadline) {
			return nil, refuse(PlanRefuseBusy, "another package program holds %s", busy)
		}
		if err := cfg.Sleep(ctx, cfg.Poll); err != nil {
			return nil, err
		}
	}
}

// tryAptLocks makes one all-or-nothing attempt. It returns the set, or the path
// of the lock that was busy.
func tryAptLocks(root string) (*aptLockSet, string, error) {
	set := &aptLockSet{}
	for _, rel := range aptLockRel {
		path := filepath.Join(root, rel)
		f, err := openLockFile(path)
		if err != nil {
			_ = set.Close()
			return nil, "", err
		}
		busy, err := lockOFD(f)
		if err != nil || busy {
			_ = f.Close()
			_ = set.Close()
			if err != nil {
				return nil, "", refuse(PlanRefusePlanUnverified, "cannot lock %s: %v", path, err)
			}
			return nil, path, nil
		}
		set.files = append(set.files, f)
	}
	return set, "", nil
}

// lockOFD takes a non-blocking write lock on the whole file.
func lockOFD(f *os.File) (busy bool, err error) {
	rc, err := f.SyscallConn()
	if err != nil {
		return false, err
	}
	var lockErr error
	if err = rc.Control(func(fd uintptr) {
		lk := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: 0, Len: 0}
		lockErr = unix.FcntlFlock(fd, unix.F_OFD_SETLK, &lk)
	}); err != nil {
		return false, err
	}
	switch {
	case lockErr == nil:
		return false, nil
	case errors.Is(lockErr, unix.EAGAIN), errors.Is(lockErr, unix.EACCES):
		return true, nil
	}
	return false, lockErr
}

// openLockFile opens a lock file without following a link, below parents that
// root owns. It must be a regular, root-owned file with one link that no one
// else can write; a missing one is created with mode 0640.
func openLockFile(path string) (*os.File, error) {
	dir, base, err := openParent(path, -1)
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the directory of %s is not usable: %v", path, err)
	}
	defer dir.Close()
	const flags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	created := false
	fd, err := unix.Openat(int(dir.Fd()), base, flags, 0)
	if errors.Is(err, unix.ENOENT) {
		fd, err = unix.Openat(int(dir.Fd()), base, flags|unix.O_CREAT|unix.O_EXCL, 0640)
		created = true
		if errors.Is(err, unix.EEXIST) {
			// Another program created the file between the two calls. It is then
			// not ours to fix and is checked like any existing lock file (S8-12).
			fd, err = unix.Openat(int(dir.Fd()), base, flags, 0)
			created = false
		}
	}
	if err != nil {
		return nil, refuse(PlanRefusePlanUnverified, "the lock file %s cannot be opened: %v", path, err)
	}
	f := os.NewFile(uintptr(fd), path)
	if created {
		// The helper's umask is 0027; the mode is set on the descriptor (rule 21).
		if err = unix.Fchmod(fd, 0640); err != nil {
			f.Close()
			return nil, refuse(PlanRefusePlanUnverified, "the lock file %s cannot be set to mode 0640: %v", path, err)
		}
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Nlink != 1 || st.Mode&0022 != 0 {
		f.Close()
		return nil, refuse(PlanRefusePlanUnverified, "the lock file %s is not a root-owned regular file with one link", path)
	}
	return f, nil
}

// ensureCacheDirs creates /var/cache/apt and /var/cache/apt/archives if they are
// missing, one level at a time, below a root-owned parent that is walked without
// following links. A directory that exists keeps its mode and must be root-owned
// and not writable by others. A new one gets mode 0755 on its descriptor, whatever
// the umask is: with 0750 apt's download user could not enter it, and apt would
// download as root from then on (SEC-020, S-T5). A missing /var/lib/dpkg or
// /var/lib/apt/lists is not created: the host is not usable for a plan.
func ensureCacheDirs(root string) error {
	for _, step := range [][2]string{{"var/cache", "apt"}, {"var/cache/apt", "archives"}} {
		if err := ensureDir(filepath.Join(root, step[0]), step[1]); err != nil {
			return err
		}
	}
	return nil
}

func ensureDir(parentPath, name string) error {
	full := filepath.Join(parentPath, name)
	parent, _, err := openParent(full, -1)
	if err != nil {
		return refuse(PlanRefusePlanUnverified, "the directory %s is not usable: %v", parentPath, err)
	}
	defer parent.Close()
	created := false
	// The umask is set to 0022 around the call, so that the directory is never
	// visible with a narrower mode than apt's download user needs (S8-12).
	old := unix.Umask(0022)
	err = unix.Mkdirat(int(parent.Fd()), name, 0755)
	unix.Umask(old)
	if err == nil {
		created = true
	} else if !errors.Is(err, unix.EEXIST) {
		return refuse(PlanRefusePlanUnverified, "the directory %s cannot be created: %v", full, err)
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return refuse(PlanRefusePlanUnverified, "%s is not a directory: %v", full, err)
	}
	defer unix.Close(fd)
	if created {
		if err = unix.Fchmod(fd, 0755); err != nil {
			return refuse(PlanRefusePlanUnverified, "the directory %s cannot be set to mode 0755: %v", full, err)
		}
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err != nil || st.Uid != 0 || st.Mode&0022 != 0 {
		return refuse(PlanRefusePlanUnverified, "the directory %s is not root-owned or is writable by others", full)
	}
	return nil
}

// ChildFiles returns fresh duplicates of the three descriptors for one child
// process. They share the open file descriptions, so the child holds the locks
// for as long as it lives. The caller passes them to the command, which closes
// them; on an error none is left open.
func (s *aptLockSet) ChildFiles() ([]*os.File, error) {
	if s == nil || len(s.files) != len(aptLockRel) {
		return nil, errors.New("the apt locks are not held")
	}
	out := make([]*os.File, 0, len(s.files))
	for _, f := range s.files {
		rc, err := f.SyscallConn()
		if err != nil {
			closeFiles(out)
			return nil, err
		}
		var dup int
		var dupErr error
		if err = rc.Control(func(fd uintptr) {
			dup, dupErr = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3)
		}); err != nil || dupErr != nil {
			closeFiles(out)
			return nil, errors.Join(err, dupErr)
		}
		out = append(out, os.NewFile(uintptr(dup), f.Name()))
	}
	return out, nil
}

// Close closes the three descriptors. It never unlocks explicitly.
func (s *aptLockSet) Close() error {
	if s == nil {
		return nil
	}
	err := closeFiles(s.files)
	s.files = nil
	return err
}

// closeFiles closes every file; a file that is already closed is not an error.
func closeFiles(files []*os.File) error {
	var errs []error
	for _, f := range files {
		if f == nil {
			continue
		}
		if err := f.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
