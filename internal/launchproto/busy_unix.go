//go:build !windows

package launchproto

// IsBusy is always false here: an open file does not block a rename or a read.
func IsBusy(error) bool { return false }
