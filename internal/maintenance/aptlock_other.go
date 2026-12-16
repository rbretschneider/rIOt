//go:build !linux

package maintenance

import (
	"context"
	"os"
	"time"
)

// Bounds of the lock wait (AD-004). The locks themselves are Linux only.
const (
	aptLockWait = 120 * time.Second
	aptLockPoll = time.Second
)

// aptLockConfig mirrors the Linux type.
type aptLockConfig struct {
	Root       string
	Wait, Poll time.Duration
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) error
}

// defaultAptLockConfig mirrors the Linux function.
func defaultAptLockConfig() aptLockConfig {
	return aptLockConfig{Root: "/", Wait: aptLockWait, Poll: aptLockPoll}
}

// aptLockSet is never held on this system.
type aptLockSet struct{}

// acquireAptLocks is only implemented on Linux.
func acquireAptLocks(context.Context, aptLockConfig) (*aptLockSet, error) {
	return nil, ErrUnsupported
}

// ChildFiles is only implemented on Linux.
func (*aptLockSet) ChildFiles() ([]*os.File, error) { return nil, ErrUnsupported }

// Close does nothing.
func (*aptLockSet) Close() error { return nil }
