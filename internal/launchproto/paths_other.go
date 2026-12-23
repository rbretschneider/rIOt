//go:build !darwin && !windows

package launchproto

import "errors"

// ErrUnsupported is returned off macOS and Windows.
var ErrUnsupported = errors.New("the launcher supports only macOS and Windows")

// DefaultLayout has no layout off macOS and Windows.
func DefaultLayout() (Layout, error) { return Layout{}, ErrUnsupported }
