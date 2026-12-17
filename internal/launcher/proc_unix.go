//go:build !windows

package launcher

import (
	"os"
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// adopt does nothing: on macOS the child stays in the launcher's process group,
// which launchd kills when the launcher dies (AbandonProcessGroup is not set).
func adopt(*os.Process) {}

// initGroup does nothing on unix.
func initGroup() error { return nil }

func terminate(p *os.Process) { _ = p.Signal(syscall.SIGTERM) }
