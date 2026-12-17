//go:build !windows

package trustpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const maxLinkDepth = 8

func ownerAndMode(fi os.FileInfo) (uid uint32, perm os.FileMode, err error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errors.New("owner cannot be read")
	}
	return st.Uid, fi.Mode().Perm(), nil
}

func checkOwn(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("is a link")
	}
	return checkNode(path, fi)
}

func checkNode(path string, fi os.FileInfo) error {
	uid, perm, err := ownerAndMode(fi)
	if err != nil {
		return err
	}
	if uid != 0 {
		return fmt.Errorf("owned by user %d, not root", uid)
	}
	if perm&0o022 != 0 {
		return fmt.Errorf("group or other may write (mode %04o)", uint32(perm))
	}
	return checkACL(path)
}

func checkAncestor(dir string) error { return checkAncestorDepth(dir, 0) }

func checkAncestorDepth(dir string, depth int) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		if depth >= maxLinkDepth {
			return errors.New("too many links")
		}
		uid, _, err := ownerAndMode(fi)
		if err != nil || uid != 0 {
			return errors.New("a link not owned by root")
		}
		target, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		// The folder holding the link is checked by the walk; the target and every
		// component of it are checked here.
		for p := target; ; p = filepath.Dir(p) {
			if err := checkAncestorDepth(p, depth+1); err != nil {
				return fmt.Errorf("link target %s: %w", p, err)
			}
			if filepath.Dir(p) == p {
				break
			}
		}
		return nil
	}
	return checkNode(dir, fi)
}
