//go:build linux

package maintenance

import "os"

// ReadRunLimit reads the host's run limit setting once, with the reader the
// DietPi policy uses: the path is walked without following links below
// root-owned directories that nobody else can write, and the file must be a
// regular root-owned file with one link, mode 0644 at most, and at most 512
// bytes. It returns the value in force, where it comes from and, for a fault,
// the reason. The helper, the agent and `riot-agent doctor` all use it
// (PATCH-DASH-001 AD-006).
func ReadRunLimit() RunLimit {
	return readRunLimitAt(RunLimitPath, 0, os.Geteuid() == 0)
}

func readRunLimitAt(path string, uid int, privileged bool) RunLimit {
	data, err := readSafeMode(path, RunLimitMaxBytes, uid, -1, 0644)
	return ResolveRunLimit(data, err, privileged)
}
