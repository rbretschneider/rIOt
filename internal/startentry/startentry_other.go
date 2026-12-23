//go:build !darwin && !windows

package startentry

import "errors"

var errUnsupported = errors.New("no start entry on this system")

// Exists is always false off macOS and Windows.
func Exists() bool { return false }

// Remove has nothing to remove.
func Remove() error { return nil }

// Bootout has nothing to do.
func Bootout() error { return errUnsupported }
