//go:build e2e_selfupdate && windows

package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Windows operations. The runner is an elevated Administrator, so nothing
// needs a helper to become root.

const (
	scriptName  = "install-windows.ps1"
	exeExt      = ".exe"
	taskName    = "rIOt agent"
	osNameForGo = "windows"
)

var (
	sysRoot      = envOr("SystemRoot", `C:\Windows`)
	programFiles = `C:\Program Files`
	programData  = `C:\ProgramData`
	powershell   = filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	schtasks     = filepath.Join(sysRoot, "System32", "schtasks.exe")
	icacls       = filepath.Join(sysRoot, "System32", "icacls.exe")
	taskkill     = filepath.Join(sysRoot, "System32", "taskkill.exe")
	tasklist     = filepath.Join(sysRoot, "System32", "tasklist.exe")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

var lay = layout{
	rootDir:     filepath.Join(programFiles, "riot"),
	programDir:  filepath.Join(programFiles, "riot", "bin"),
	launcher:    filepath.Join(programFiles, "riot", "bin", "riot-launcher.exe"),
	agent:       filepath.Join(programFiles, "riot", "bin", "riot-agent.exe"),
	previous:    filepath.Join(programFiles, "riot", "bin", "riot-agent.previous.exe"),
	launcherDir: filepath.Join(programData, "riot", "launcher"),
	logDir:      filepath.Join(programData, "riot", "logs"),
	config:      filepath.Join(programData, "riot", "agent.yaml"),
	idFile:      filepath.Join(programData, "riot", "id"),
	oldAgent:    filepath.Join(programFiles, "riot", "riot-agent.exe"),
	backupDir:   filepath.Join(programData, "riot", "install-backup"),
	dataDirs:    []string{filepath.Join(programData, "riot")},
}

func asRoot(timeout time.Duration, name string, args ...string) (string, int) {
	return runCmd(timeout, "", name, args...)
}

func readRootFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

func rootFileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func rootWriteFile(path string, data []byte, _ string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func rootRemoveAll(path string) {
	for i := 0; i < 10; i++ {
		if err := os.RemoveAll(path); err == nil {
			return
		}
		time.Sleep(time.Second)
	}
}

func scriptCommand(script string, args []string) (string, []string) {
	full := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script}
	return powershell, append(full, args...)
}

// scriptUnprivileged: the runner is always elevated, so the missing-rights case
// of AC-035 is covered on macOS only.
func scriptUnprivileged(script string, args []string) (string, []string) { return "", nil }

func assetSuffix() string { return "windows-amd64" }

func entryActive() bool {
	_, code := runCmd(30*time.Second, "", schtasks, "/Query", "/TN", taskName)
	return code == 0
}

func entryDefinition() string {
	out, code := runCmd(30*time.Second, "", schtasks, "/Query", "/TN", taskName, "/XML")
	if code != 0 {
		return ""
	}
	return out
}

// riotCommandLines lists the riot processes with their arguments, for the log.
func riotCommandLines() string {
	cmd := `Get-CimInstance Win32_Process -Filter "Name LIKE 'riot-%'" | ForEach-Object { '{0} {1}' -f $_.ProcessId, $_.CommandLine }`
	out, _ := runCmd(30*time.Second, "", powershell, "-NoProfile", "-NonInteractive", "-Command", cmd)
	return out
}

func procPIDs(name string) []int {
	out, _ := runCmd(30*time.Second, "", tasklist, "/FI", "IMAGENAME eq "+name+".exe", "/FO", "CSV", "/NH")
	var pids []int
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), `","`)
		if len(f) >= 2 && strings.EqualFold(strings.Trim(f[0], `"`), name+".exe") {
			if n, err := strconv.Atoi(strings.Trim(f[1], `"`)); err == nil {
				pids = append(pids, n)
			}
		}
	}
	sort.Ints(pids)
	return pids
}

// killPID ends a process. Windows has no graceful signal for a service-like
// console process, so both modes are forced.
func killPID(pid int, _ bool) {
	runCmd(30*time.Second, "", taskkill, "/PID", strconv.Itoa(pid), "/F")
}

const killIsGraceful = false

// makeUnsafe gives the Users group modify rights on the folder.
func makeUnsafe(t *testing.T, path string) func() {
	t.Helper()
	if out, code := runCmd(60*time.Second, "", icacls, path, "/grant", "*S-1-5-32-545:(OI)(CI)M"); code != 0 {
		t.Fatalf("icacls grant on %s: %s", path, out)
	}
	return func() {
		runCmd(60*time.Second, "", icacls, path, "/remove:g", "*S-1-5-32-545")
	}
}

func snapshotTree(dirs ...string) string {
	var lines []string
	for _, d := range dirs {
		if _, err := os.Lstat(d); err != nil {
			lines = append(lines, "absent "+d)
			continue
		}
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				lines = append(lines, "error "+p)
				return nil
			}
			info, _ := e.Info()
			if info == nil {
				return nil
			}
			line := fmt.Sprintf("%s %d %s", p, info.Size(), info.Mode())
			if info.Mode().IsRegular() {
				if f, err := os.Open(p); err == nil {
					h := sha256.New()
					_, _ = io.Copy(h, f)
					f.Close()
					line += " " + hex.EncodeToString(h.Sum(nil))
				}
			}
			lines = append(lines, line)
			return nil
		})
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// installOldLayout builds the layout of today: the agent in Program Files, the
// config in ProgramData and a SYSTEM task that runs the agent directly.
func installOldLayout(t *testing.T, agentFile string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(lay.oldAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(agentFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lay.oldAgent, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := rootWriteFile(lay.config, []byte(oldAgentConfig()), ""); err != nil {
		t.Fatal(err)
	}
	xml := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><Hidden>true</Hidden></Settings>
  <Actions Context="Author"><Exec><Command>%s</Command><Arguments>-config "%s"</Arguments></Exec></Actions>
</Task>
`, lay.oldAgent, lay.config)
	file := filepath.Join(w.work, "old-task.xml")
	if err := os.WriteFile(file, utf16le(xml), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, code := runCmd(60*time.Second, "", schtasks, "/Create", "/TN", taskName, "/XML", file, "/F"); code != 0 {
		t.Fatalf("schtasks create: exit %d: %s", code, out)
	}
	if out, code := runCmd(60*time.Second, "", schtasks, "/Run", "/TN", taskName); code != 0 {
		t.Fatalf("schtasks run: exit %d: %s", code, out)
	}
}

func utf16le(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func wipe(t *testing.T) {
	runCmd(60*time.Second, "", schtasks, "/End", "/TN", taskName)
	runCmd(60*time.Second, "", schtasks, "/Delete", "/TN", taskName, "/F")
	for _, name := range []string{"riot-agent.exe", "riot-launcher.exe"} {
		runCmd(30*time.Second, "", taskkill, "/IM", name, "/F")
	}
	time.Sleep(2 * time.Second)
	rootRemoveAll(lay.rootDir)
	rootRemoveAll(filepath.Join(programData, "riot"))
	if m, _ := filepath.Glob(filepath.Join(programFiles, "riot-install-*")); len(m) > 0 {
		for _, p := range m {
			rootRemoveAll(p)
		}
	}
}

func checkMacSignature(t *testing.T, path string) {}

func platformFacts() string {
	out, _ := runCmd(20*time.Second, "", powershell, "-NoProfile", "-NonInteractive", "-Command", "(Get-CimInstance Win32_OperatingSystem).Caption")
	return strings.TrimSpace(out)
}

func goBuildEnv() []string { return nil }

func dumpExtra(t *testing.T) {
	out, _ := runCmd(30*time.Second, "", schtasks, "/Query", "/TN", taskName, "/V", "/FO", "LIST")
	t.Logf("schtasks:\n%s", out)
}

// killScripts ends every running installer script except this PowerShell.
func killScripts(t *testing.T) {
	cmd := `Get-CimInstance Win32_Process | Where-Object { $_.CommandLine -like '*install-windows.ps1*' -and $_.ProcessId -ne $PID } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }`
	runCmd(60*time.Second, "", powershell, "-NoProfile", "-NonInteractive", "-Command", cmd)
}

// scriptCommandEnv runs the script with extra environment entries.
func scriptCommandEnv(script string, args, env []string) (string, []string, []string) {
	name, argv := scriptCommand(script, args)
	return name, argv, env
}

// applyPrintedCommands runs the icacls commands that the script printed after
// exit 4, exactly as printed (an operator copies them). It returns how many ran.
func applyPrintedCommands(t *testing.T, out string) int {
	t.Helper()
	n := 0
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		if !strings.HasPrefix(l, "icacls ") {
			continue
		}
		if !strings.Contains(l, "/setowner") && !strings.Contains(l, "/inheritance:r") && !strings.Contains(l, "/reset") {
			continue
		}
		step(t, "operator command: %s", l)
		o, code := runCmd(5*time.Minute, "", powershell, "-NoProfile", "-NonInteractive", "-Command", l)
		if code != 0 {
			t.Fatalf("the printed command failed (exit %d): %s\n%s", code, l, o)
		}
		n++
	}
	return n
}

// tempEnv points the temporary folder at dir.
func tempEnv(dir string) []string { return []string{"TEMP=" + dir, "TMP=" + dir} }

// fakeToolEnv puts modules first in PSModulePath that write marker when they
// are imported or when one of their commands runs. The script sets PSModulePath
// itself, so none may ever load.
func fakeToolEnv(t *testing.T, marker string) []string {
	t.Helper()
	dir := filepath.Join(w.work, "fakemods")
	write := "[System.IO.File]::WriteAllText('" + marker + "', 'ran')\n"
	for _, m := range []string{"Microsoft.PowerShell.Utility", "Microsoft.PowerShell.Management", "Microsoft.PowerShell.Security"} {
		d := filepath.Join(dir, m)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		body := write
		for _, fn := range []string{"Get-FileHash", "Invoke-WebRequest", "Get-Item", "Get-Process", "Get-Acl", "Copy-Item", "Remove-Item", "Test-Path"} {
			body += "function " + fn + " { " + write + " }\n"
		}
		if err := os.WriteFile(filepath.Join(d, m+".psm1"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PSModulePath=" + dir + ";" + os.Getenv("PSModulePath")}
}

// foreignOwnedData makes %ProgramData%\riot owned by the Users group (an
// ordinary user's folder) and plants an install-backup in it (SEC-001). When the
// owner cannot be set, it gives Users write rights instead, which is refused
// the same way. The returned function puts everything back.
func foreignOwnedData(t *testing.T) func() {
	t.Helper()
	root := filepath.Join(programData, "riot")
	if err := os.MkdirAll(filepath.Join(root, "install-backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "install-backup", "case"), []byte("move\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	granted := false
	if out, code := runCmd(60*time.Second, "", icacls, root, "/setowner", "*S-1-5-32-545"); code != 0 {
		t.Logf("could not set the owner (%s); granting Users write rights instead", strings.TrimSpace(out))
		if out, code := runCmd(60*time.Second, "", icacls, root, "/grant", "*S-1-5-32-545:(OI)(CI)M"); code != 0 {
			t.Fatalf("icacls grant: %s", out)
		}
		granted = true
	}
	return func() {
		rootRemoveAll(filepath.Join(root, "install-backup"))
		runCmd(60*time.Second, "", icacls, root, "/setowner", "*S-1-5-32-544")
		if granted {
			runCmd(60*time.Second, "", icacls, root, "/remove:g", "*S-1-5-32-545")
		}
	}
}
