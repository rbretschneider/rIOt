package launcher

import (
	"errors"

	"golang.org/x/sys/windows"
)

// acquireLock opens the lock file without sharing: a second open fails.
func acquireLock(path string) (func(), error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
		windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil, errLocked
		}
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}
