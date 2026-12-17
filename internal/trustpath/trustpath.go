// Package trustpath decides whether the folders and files the agent and the
// launcher are loaded from can be changed by anyone but root (macOS) or
// SYSTEM, Administrators and TrustedInstaller (Windows). AGENT-UPDATE-001 AD-009,
// SEC-001, SEC-006, SEC-007.
//
// Any error means unsafe. The result names the first offending path.
package trustpath

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Violation is the first offending path and why.
type Violation struct {
	Path   string
	Reason string
}

func (v *Violation) Error() string { return v.Path + ": " + v.Reason }

// Options select the mode of Check.
type Options struct {
	// BeforeInstall makes a missing own item acceptable (SEC-001): an item that
	// exists must still pass. Its nearest existing ancestors are checked.
	BeforeInstall bool
}

// Check applies the strict rule to every path in own and the ancestor rule to
// every parent of each. It returns nil when everything is safe, else a
// *Violation.
func Check(own []string, opt Options) error {
	seen := map[string]bool{}
	for _, p := range own {
		p = filepath.Clean(p)
		missing, err := checkOwnItem(p)
		if err != nil {
			return violation(p, err)
		}
		if missing && !opt.BeforeInstall {
			return &Violation{Path: p, Reason: "does not exist"}
		}
		if err := checkAncestors(p, seen); err != nil {
			return err
		}
	}
	return nil
}

func violation(p string, err error) error {
	var v *Violation
	if errors.As(err, &v) {
		return v
	}
	return &Violation{Path: p, Reason: err.Error()}
}

func checkOwnItem(p string) (missing bool, err error) {
	if _, lerr := os.Lstat(p); lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return true, nil
		}
		return false, lerr
	}
	return false, checkOwn(p)
}

func checkAncestors(p string, seen map[string]bool) error {
	for dir := filepath.Dir(p); ; dir = filepath.Dir(dir) {
		if !seen[dir] {
			seen[dir] = true
			if _, err := os.Lstat(dir); err == nil {
				if err := checkAncestor(dir); err != nil {
					return violation(dir, err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return violation(dir, err)
			}
		}
		if parent := filepath.Dir(dir); parent == dir {
			return nil
		}
	}
}

// Describe renders a violation for the operator.
func Describe(err error) string {
	var v *Violation
	if errors.As(err, &v) {
		return fmt.Sprintf("unsafe folder %s (%s)", v.Path, strings.TrimSpace(v.Reason))
	}
	return "unsafe folder: " + err.Error()
}
