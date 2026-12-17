package launcher

import (
	"os"
	"path/filepath"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// requiredPaths must exist after an install; optionalPaths are checked when
// they exist (AD-009, SEC-001, SEC-006). The agent is optional: on a first
// install or a move it only appears with the first swap, and its folder is
// checked in any case.
func requiredPaths(l launchproto.Layout) []string {
	return []string{l.RootDir, l.ProgramDir, l.LauncherPath, l.LauncherDir, l.LogDir, l.DataRoot}
}

func optionalPaths(l launchproto.Layout) []string {
	p := []string{l.AgentPath, l.PreviousPath, l.IncomingPath, l.StagedDir, l.BackupDir, l.ConfigPath, filepath.Dir(l.ConfigPath)}
	if l.GOOS == "windows" {
		// SEC-001: every direct entry of %ProgramData%\riot follows the strict rule.
		if es, err := os.ReadDir(l.DataRoot); err == nil {
			for _, e := range es {
				p = append(p, filepath.Join(l.DataRoot, e.Name()))
			}
		}
	}
	return p
}

// TrustCheck applies the folder rules to the installed layout. With
// BeforeInstall, a missing item is fine and an existing one must pass (SEC-001).
func TrustCheck(l launchproto.Layout, opt trustpath.Options) error {
	if opt.BeforeInstall {
		return trustpath.Check(append(requiredPaths(l), optionalPaths(l)...), opt)
	}
	if err := trustpath.Check(requiredPaths(l), trustpath.Options{}); err != nil {
		return err
	}
	return trustpath.Check(optionalPaths(l), trustpath.Options{BeforeInstall: true})
}
