package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
)

// errCrash is what a test fault returns to stand for the death of the process.
var errCrash = errors.New("simulated crash")

func isCrash(err error) bool { return errors.Is(err, errCrash) }

// isNoSpace recognises a full disk on every system.
func isNoSpace(err error) bool {
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	var en syscall.Errno
	if errors.As(err, &en) {
		return en == 112 || en == 39 // ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL
	}
	return false
}

// hashFile returns the SHA-256 of a regular file ("" and os.ErrNotExist when it
// is missing).
func hashFile(path string) (string, error) {
	f, fi, err := launchproto.OpenRegular(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi.Size() > launchproto.MaxAgentBytes {
		return "", launchproto.ErrTooLarge
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, launchproto.MaxAgentBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashOrEmpty is hashFile that maps a missing or unreadable file to "".
func hashOrEmpty(path string) string {
	h, err := hashFile(path)
	if err != nil {
		return ""
	}
	return h
}

// copyAtomic copies src to dst through a temp file in dst's folder: write,
// fsync, rename. The temp file is removed on failure.
func copyAtomic(src, dst string, mode os.FileMode, rename func(a, b string) error) error {
	in, fi, err := launchproto.OpenRegular(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if fi.Size() > launchproto.MaxAgentBytes {
		return launchproto.ErrTooLarge
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, launchproto.MaxAgentBytes+1)); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	launchproto.SyncDir(filepath.Dir(dst))
	return nil
}

// writeExclusive creates path (which must not exist) with data, fsynced.
func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return err
	}
	launchproto.SyncDir(filepath.Dir(path))
	return nil
}
