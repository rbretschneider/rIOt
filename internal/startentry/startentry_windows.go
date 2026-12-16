package startentry

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func schtasks(args ...string) error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "schtasks.exe"), args...)
	cmd.Env = []string{"SystemRoot=" + filepath.Dir(dir)}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd.Run()
}

// Exists reports whether the scheduled task is present.
func Exists() bool { return schtasks("/Query", "/TN", TaskName) == nil }

// Remove deletes the scheduled task. A missing task is fine.
func Remove() error {
	if !Exists() {
		return nil
	}
	return schtasks("/Delete", "/TN", TaskName, "/F")
}

// Bootout does nothing on Windows.
func Bootout() error { return nil }
