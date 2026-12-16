//go:build !linux

package maintenance

import (
	"context"
	"os"
	"time"
)

// Bounds of the lock wait (AD-004). The locks themselves are Linux only.
const (
	AptLockWait = 120 * time.Second
	AptLockPoll = time.Second
)

// AptLockConfig mirrors the Linux type.
type AptLockConfig struct {
	Root       string
	Wait, Poll time.Duration
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) error
}

// DefaultAptLockConfig mirrors the Linux function.
func DefaultAptLockConfig() AptLockConfig {
	return AptLockConfig{Root: "/", Wait: AptLockWait, Poll: AptLockPoll}
}

// AptLockSet is never held on this system.
type AptLockSet struct{}

// AcquireAptLocks is only implemented on Linux.
func AcquireAptLocks(context.Context, AptLockConfig) (*AptLockSet, error) {
	return nil, ErrUnsupported
}

// ChildFiles is only implemented on Linux.
func (*AptLockSet) ChildFiles() ([]*os.File, error) { return nil, ErrUnsupported }

// Close does nothing.
func (*AptLockSet) Close() error { return nil }
