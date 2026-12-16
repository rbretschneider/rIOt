//go:build !linux

package maintenance

// ReadDpkgJournal is only implemented on Linux.
func ReadDpkgJournal() (bool, error) { return false, ErrUnsupported }
