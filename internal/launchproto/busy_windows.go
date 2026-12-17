package launchproto

import (
	"errors"

	"golang.org/x/sys/windows"
)

// IsBusy reports an error that another program causes for a moment by holding a
// file open: a virus scanner, or a reader that does not share deletion.
func IsBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
		errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
