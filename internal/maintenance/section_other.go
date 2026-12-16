//go:build !linux

package maintenance

import (
	"context"
	"errors"
	"os"
	"time"
)

// LinuxHost is the host of a real run. On this system it refuses everything.
type LinuxHost struct{}

// NewLinuxHost returns the host of this machine.
func NewLinuxHost() *LinuxHost { return &LinuxHost{} }

// TakeLocks is only implemented on Linux.
func (*LinuxHost) TakeLocks(context.Context) (HostLocks, error) { return nil, ErrUnsupported }

// Run is only implemented on Linux.
func (*LinuxHost) Run(_ context.Context, cmd HostCommand) (PlanOutput, error) {
	_ = closeFiles(cmd.Files())
	return PlanOutput{}, ErrUnsupported
}

// ReadText is only implemented on Linux.
func (*LinuxHost) ReadText(HostFile) (string, error) { return "", ErrUnsupported }

// DpkgJournalNonEmpty is only implemented on Linux.
func (*LinuxHost) DpkgJournalNonEmpty() (bool, error) { return false, ErrUnsupported }

// PackageLockBusy is not available off Linux.
func (*LinuxHost) PackageLockBusy() (bool, error) { return false, ErrUnsupported }

// PinFacts is only implemented on Linux.
func (*LinuxHost) PinFacts() (PinFacts, error) { return PinFacts{}, ErrUnsupported }

// ConfigFingerprint is only implemented on Linux.
func (*LinuxHost) ConfigFingerprint() (string, error) { return "", ErrUnsupported }

// Now is the wall clock.
func (*LinuxHost) Now() time.Time { return time.Now() }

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
