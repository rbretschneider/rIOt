package launchproto

import "path/filepath"

// Layout is every path the launcher and the agent use (ADD AD-003). Tests build
// their own inside a temp folder with LayoutIn.
type Layout struct {
	GOOS string
	// RootDir is the folder that must follow the strict rule (C:\Program Files\riot,
	// /opt/riot); ProgramDir is its bin folder.
	RootDir      string
	ProgramDir   string
	LauncherPath string
	AgentPath    string
	PreviousPath string
	IncomingPath string
	// OldAgentPath is the agent of the former layout, removed by uninstall.
	OldAgentPath string
	LauncherDir  string
	StagedDir    string
	BackupDir    string
	LogDir       string
	// DataRoot holds the configuration and identity (and, on Windows, the
	// launcher and log folders as well).
	DataRoot   string
	ConfigPath string
	// StateDir is the agent's own state folder (/var/lib/riot); equal to DataRoot
	// on Windows.
	StateDir string
	// ProgramData is the value the agent gets as PROGRAMDATA on Windows.
	ProgramData string
}

// Name of the executables for a system.
func exeName(goos, base string) string {
	if goos == "windows" {
		return base + ".exe"
	}
	return base
}

// LayoutIn builds a layout below root. It is what tests use; real folders come
// from DefaultLayout.
func LayoutIn(goos, root string) Layout {
	prog := filepath.Join(root, "prog", "bin")
	data := filepath.Join(root, "data")
	l := Layout{
		GOOS:         goos,
		RootDir:      filepath.Join(root, "prog"),
		ProgramDir:   prog,
		LauncherPath: filepath.Join(prog, exeName(goos, "riot-launcher")),
		AgentPath:    filepath.Join(prog, exeName(goos, "riot-agent")),
		PreviousPath: filepath.Join(prog, previousName(goos)),
		IncomingPath: filepath.Join(prog, newName(goos)),
		OldAgentPath: filepath.Join(root, "old", exeName(goos, "riot-agent")),
		LauncherDir:  filepath.Join(data, "launcher"),
		LogDir:       filepath.Join(data, "logs"),
		DataRoot:     data,
		ConfigPath:   filepath.Join(data, "agent.yaml"),
		StateDir:     data,
		ProgramData:  root,
	}
	l.StagedDir = filepath.Join(l.LauncherDir, DirStaged)
	l.BackupDir = filepath.Join(data, "install-backup")
	return l
}

func previousName(goos string) string {
	if goos == "windows" {
		return "riot-agent.previous.exe"
	}
	return "riot-agent.previous"
}

func newName(goos string) string {
	if goos == "windows" {
		return "riot-agent.new.exe"
	}
	return "riot-agent.new"
}

// layoutFrom fills the standard names from the base folders of a real system.
func layoutFrom(goos, rootDir, dataRoot, launcherDir, logDir, configPath, stateDir, oldAgent, programData string) Layout {
	prog := filepath.Join(rootDir, "bin")
	l := Layout{
		GOOS:         goos,
		RootDir:      rootDir,
		ProgramDir:   prog,
		LauncherPath: filepath.Join(prog, exeName(goos, "riot-launcher")),
		AgentPath:    filepath.Join(prog, exeName(goos, "riot-agent")),
		PreviousPath: filepath.Join(prog, previousName(goos)),
		IncomingPath: filepath.Join(prog, newName(goos)),
		OldAgentPath: oldAgent,
		LauncherDir:  launcherDir,
		LogDir:       logDir,
		DataRoot:     dataRoot,
		ConfigPath:   configPath,
		StateDir:     stateDir,
		ProgramData:  programData,
	}
	l.StagedDir = filepath.Join(launcherDir, DirStaged)
	l.BackupDir = filepath.Join(filepath.Dir(launcherDir), "install-backup")
	return l
}

// StatePath returns a file inside the launcher folder.
func (l Layout) StatePath(name string) string { return filepath.Join(l.LauncherDir, name) }

// AgentLog and LauncherLog are the two log files.
func (l Layout) AgentLog() string    { return filepath.Join(l.LogDir, "agent.log") }
func (l Layout) LauncherLog() string { return filepath.Join(l.LogDir, "launcher.log") }
