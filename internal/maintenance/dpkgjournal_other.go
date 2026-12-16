//go:build !linux

package maintenance

// readDpkgJournal is only implemented on Linux.
func readDpkgJournal() (bool, error) { return false, ErrUnsupported }
