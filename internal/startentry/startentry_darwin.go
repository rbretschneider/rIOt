package startentry

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"time"
)

// Exists reports whether the plist is present.
func Exists() bool {
	_, err := os.Lstat(PlistPath)
	return err == nil
}

// Remove deletes the plist so nothing starts after a restart. A missing plist
// is fine.
func Remove() error {
	if err := os.Remove(PlistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Bootout unloads the job from launchd. It is the last act of an uninstall,
// because it ends the caller when the caller is the launcher.
func Bootout() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/launchctl", "bootout", "system/"+Label)
	cmd.Env = []string{"LC_ALL=C"}
	return cmd.Run()
}
