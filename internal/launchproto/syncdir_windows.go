package launchproto

// SyncDir does nothing on Windows: folders cannot be opened for a flush, and
// the rename is journaled by NTFS.
func SyncDir(dir string) {}
