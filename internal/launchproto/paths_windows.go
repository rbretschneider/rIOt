package launchproto

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// DefaultLayout is the Windows layout. Program Files and ProgramData come from
// the known-folder API, never from environment variables (SEC-002).
func DefaultLayout() (Layout, error) {
	pf, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return Layout{}, fmt.Errorf("program files folder: %w", err)
	}
	pd, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return Layout{}, fmt.Errorf("program data folder: %w", err)
	}
	data := filepath.Join(pd, "riot")
	return layoutFrom("windows", filepath.Join(pf, "riot"), data, filepath.Join(data, "launcher"),
		filepath.Join(data, "logs"), filepath.Join(data, "agent.yaml"), data,
		filepath.Join(pf, "riot", "riot-agent.exe"), pd), nil
}
