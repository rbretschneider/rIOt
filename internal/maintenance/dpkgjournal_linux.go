//go:build linux

package maintenance

import (
	"errors"
	"io"
	"path/filepath"
)

// dpkgJournalDir is dpkg's journal of unfinished package runs.
const dpkgJournalDir = "/var/lib/dpkg/updates"

// readDpkgJournal reports whether dpkg's journal holds any entry (SEC-016,
// C18). apt makes this test itself when it takes its lock, and Debug::NoLocking
// switches both off, so root reads the directory. It never writes and never
// removes anything: finishing the journal is what `dpkg --configure -a` of the
// repair mode does.
//
// A directory that is missing, not root-owned, writable by others or unreadable
// is an error, and the caller treats an error like a non-empty journal.
func readDpkgJournal() (nonEmpty bool, err error) { return readDpkgJournalAt(dpkgJournalDir) }

func readDpkgJournalAt(dir string) (bool, error) {
	// openParent walks every component of dir without following links and checks
	// that each one is root-owned and not writable by group or others; the leaf
	// name is only a placeholder that selects dir as the parent.
	parent, _, err := openParent(filepath.Join(dir, "journal"), -1)
	if err != nil {
		return false, err
	}
	defer parent.Close()
	names, err := parent.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(names) > 0, nil
}
