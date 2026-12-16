//go:build !windows

package launchproto

import "os"

// SyncDir flushes a folder so a rename survives a power loss. Errors are
// ignored: not every file system supports it.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
