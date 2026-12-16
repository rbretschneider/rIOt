//go:build linux

package maintenance

import (
	"context"
	"errors"
	"io"
	"os"
	"time"
)

// LinuxHost is the host of a real run: the OFD locks of aptlock_linux.go, the
// bounded runner of reader_linux.go and the real files. It is the only Host that
// is not a test double (a test asserts this).
type LinuxHost struct{}

// NewLinuxHost returns the host of this machine.
func NewLinuxHost() *LinuxHost { return &LinuxHost{} }

// maxPrefEntries bounds the look into /etc/apt/preferences.d.
const maxPrefEntries = 1000

// TakeLocks takes the three package locks, waiting at most 120 seconds.
func (*LinuxHost) TakeLocks(ctx context.Context) (HostLocks, error) {
	set, err := acquireAptLocks(ctx, defaultAptLockConfig())
	if err != nil {
		return nil, err
	}
	return set, nil
}

// Run runs a command that the section built and checked. A command that did not
// come from the section is refused, and its descriptors are closed.
func (*LinuxHost) Run(ctx context.Context, cmd HostCommand) (PlanOutput, error) {
	if !cmd.Sealed() {
		_ = closeFiles(cmd.Files())
		return PlanOutput{}, errors.New("the host runs only commands of a section")
	}
	return runPlanCommand(ctx, func(string, []string) bool { return true }, planCommandSpec{
		Command: planCommand{Path: cmd.Path(), Args: cmd.Args()}, Limits: cmd.Limits(), Files: cmd.Files(), Sink: cmd.Sink(),
	})
}

// ReadText reads os-release or the marks file.
func (*LinuxHost) ReadText(file HostFile) (string, error) {
	switch file {
	case HostOSRelease:
		return readOSReleaseTextAt(osReleasePath, osReleaseFallback)
	case HostExtendedStates:
		return readExtendedStatesTextAt(extendedStatesPath)
	}
	return "", errors.New("unknown file")
}

// DpkgJournalNonEmpty reads dpkg's journal directory.
func (*LinuxHost) DpkgJournalNonEmpty() (bool, error) { return readDpkgJournal() }

// PinFacts looks for a preferences file or any entry in preferences.d. It does not
// read their content: any entry is taken as a pin, which only makes answers more
// careful.
func (*LinuxHost) PinFacts() (PinFacts, error) {
	const file = "/etc/apt/preferences"
	const dir = "/etc/apt/preferences.d"
	any := false
	if _, err := os.Lstat(file); err == nil {
		any = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return PinFacts{}, err
	}
	d, err := os.Open(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PinFacts{Known: true, Any: any}, nil
		}
		return PinFacts{}, err
	}
	defer d.Close()
	names, err := d.Readdirnames(maxPrefEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return PinFacts{}, err
	}
	return PinFacts{Known: true, Any: any || len(names) > 0}, nil
}

// ConfigFingerprint is the fingerprint of the apt source and preference files,
// plus the state of /etc/apt/preferences, which the scan does not list.
func (*LinuxHost) ConfigFingerprint() (string, error) {
	entries, err := AptSourceEntries("/", aptFingerprintBudget)
	if err != nil {
		return "", err
	}
	fp := AptSourcesFingerprint(entries)
	if st, err := os.Lstat("/etc/apt/preferences"); err == nil {
		fp += "preferences|" + st.ModTime().Format(time.RFC3339Nano) + "\n"
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return fp, nil
}

// Now is the wall clock.
func (*LinuxHost) Now() time.Time { return time.Now() }
