//go:build e2e_selfupdate && darwin

package selfupdate

import (
	"fmt"
	"os"
	"os/user"

	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// macOS operations. The runner user has passwordless sudo; everything that
// touches root-owned state goes through asRoot.

const (
	scriptName  = "install-macos.sh"
	exeExt      = ""
	entryLabel  = "com.riot.agent"
	plistPath   = "/Library/LaunchDaemons/com.riot.agent.plist"
	osNameForGo = "darwin"
)

var lay = layout{
	rootDir:     "/opt/riot",
	programDir:  "/opt/riot/bin",
	launcher:    "/opt/riot/bin/riot-launcher",
	agent:       "/opt/riot/bin/riot-agent",
	previous:    "/opt/riot/bin/riot-agent.previous",
	launcherDir: "/var/lib/riot/launcher",
	logDir:      "/var/log/riot",
	config:      "/etc/riot/agent.yaml",
	idFile:      "/etc/riot/id",
	oldAgent:    "/usr/local/bin/riot-agent",
	backupDir:   "/var/lib/riot/install-backup",
	dataDirs:    []string{"/etc/riot", "/var/lib/riot", "/var/log/riot"},
}

func asRoot(timeout time.Duration, name string, args ...string) (string, int) {
	full := append([]string{"-n", name}, args...)
	return runCmd(timeout, "", "sudo", full...)
}

func readRootFile(path string) (string, error) {
	out, code := asRoot(30*time.Second, "/bin/cat", path)
	if code != 0 {
		return "", fmt.Errorf("cat %s: exit %d: %s", path, code, strings.TrimSpace(out))
	}
	return out, nil
}

func rootFileExists(path string) bool {
	_, code := asRoot(30*time.Second, "/bin/test", "-e", path)
	return code == 0
}

func rootWriteFile(path string, data []byte, mode string) error {
	tmp := filepath.Join(w.work, "rootwrite.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if out, code := asRoot(30*time.Second, "/bin/mkdir", "-p", filepath.Dir(path)); code != 0 {
		return fmt.Errorf("mkdir: %s", out)
	}
	if out, code := asRoot(30*time.Second, "/usr/bin/install", "-m", mode, "-o", "root", "-g", "wheel", tmp, path); code != 0 {
		return fmt.Errorf("install %s: %s", path, out)
	}
	return nil
}

func rootRemoveAll(path string) { asRoot(60*time.Second, "/bin/rm", "-rf", path) }

// scriptCommand builds the command that runs an installer script as root.
func scriptCommand(script string, args []string) (string, []string) {
	return "sudo", append([]string{"-n", "/bin/bash", script}, args...)
}

// scriptUnprivileged runs the script without sudo: AC-035 missing rights.
func scriptUnprivileged(script string, args []string) (string, []string) {
	return "/bin/bash", append([]string{script}, args...)
}

func assetSuffix() string { return "darwin-" + runtime.GOARCH }

func entryActive() bool {
	_, code := asRoot(30*time.Second, "/bin/launchctl", "print", "system/"+entryLabel)
	return code == 0
}

func entryDefinition() string {
	out, err := readRootFile(plistPath)
	if err != nil {
		return ""
	}
	return out
}

// riotCommandLines lists the riot processes with their arguments, for the log.
func riotCommandLines() string {
	out, _ := runCmd(20*time.Second, "", "/usr/bin/pgrep", "-fl", "riot-(launcher|agent)")
	return out
}

func procPIDs(name string) []int {
	out, _ := runCmd(20*time.Second, "", "/usr/bin/pgrep", "-x", name)
	var pids []int
	for _, f := range strings.Fields(out) {
		if n, err := strconv.Atoi(f); err == nil {
			pids = append(pids, n)
		}
	}
	sort.Ints(pids)
	return pids
}

func killPID(pid int, force bool) {
	sig := "-TERM"
	if force {
		sig = "-KILL"
	}
	asRoot(20*time.Second, "/bin/kill", sig, strconv.Itoa(pid))
}

// killIsGraceful is true where a non-forced kill can end the agent with code 0.
const killIsGraceful = true

// makeUnsafe lets every user write in the folder. The returned function undoes it.
func makeUnsafe(t *testing.T, path string) func() {
	t.Helper()
	before, _ := asRoot(20*time.Second, "/usr/bin/stat", "-f", "%Lp", path)
	before = strings.TrimSpace(before)
	if out, code := asRoot(20*time.Second, "/bin/chmod", "777", path); code != 0 {
		t.Fatalf("chmod 777 %s: %s", path, out)
	}
	return func() {
		if before == "" {
			before = "755"
		}
		asRoot(20*time.Second, "/bin/chmod", before, path)
	}
}

// snapshotTree describes every file below the given folders: name, size, mode,
// owner and SHA-256. Used to prove that nothing changed.
func snapshotTree(dirs ...string) string {
	var lines []string
	for _, d := range dirs {
		if !rootFileExists(d) {
			lines = append(lines, "absent "+d)
			continue
		}
		out, _ := asRoot(120*time.Second, "/usr/bin/find", d, "-exec", "/usr/bin/stat", "-f", "%N %z %Lp %Su", "{}", "+")
		lines = append(lines, strings.Split(strings.TrimSpace(out), "\n")...)
		out, _ = asRoot(120*time.Second, "/usr/bin/find", d, "-type", "f", "-exec", "/usr/bin/shasum", "-a", "256", "{}", "+")
		lines = append(lines, strings.Split(strings.TrimSpace(out), "\n")...)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// installOldLayout builds the layout of today: the agent in /usr/local/bin,
// the config in /etc/riot and a launchd entry that runs the agent directly.
func installOldLayout(t *testing.T, agentFile string) {
	t.Helper()
	if err := rootWriteFile(lay.config, []byte(oldAgentConfig()), "600"); err != nil {
		t.Fatal(err)
	}
	if out, code := asRoot(30*time.Second, "/bin/mkdir", "-p", filepath.Dir(lay.oldAgent), "/var/lib/riot", "/var/log/riot"); code != 0 {
		t.Fatalf("mkdir: %s", out)
	}
	if out, code := asRoot(30*time.Second, "/usr/bin/install", "-m", "755", "-o", "root", "-g", "wheel", agentFile, lay.oldAgent); code != 0 {
		t.Fatalf("install old agent: %s", out)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>-config</string><string>%s</string></array>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>StandardOutPath</key><string>/var/log/riot/agent-old.log</string>
<key>StandardErrorPath</key><string>/var/log/riot/agent-old.log</string>
</dict></plist>
`, entryLabel, lay.oldAgent, lay.config)
	if err := rootWriteFile(plistPath, []byte(plist), "644"); err != nil {
		t.Fatal(err)
	}
	if out, code := asRoot(60*time.Second, "/bin/launchctl", "bootstrap", "system", plistPath); code != 0 {
		t.Fatalf("launchctl bootstrap: exit %d: %s", code, out)
	}
}

// wipe removes every trace of an installation, old or new. Safe to call twice.
func wipe(t *testing.T) {
	asRoot(60*time.Second, "/bin/launchctl", "bootout", "system/"+entryLabel)
	rootRemoveAll(plistPath)
	for _, name := range []string{"riot-agent", "riot-launcher"} {
		asRoot(20*time.Second, "/usr/bin/pkill", "-9", "-x", name)
	}
	for _, p := range []string{lay.rootDir, "/var/lib/riot", lay.logDir, "/etc/riot", lay.oldAgent} {
		rootRemoveAll(p)
	}
	out, _ := asRoot(20*time.Second, "/bin/ls", "/private/var/root")
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "riot-install.") {
			rootRemoveAll("/private/var/root/" + f)
		}
	}
}

// checkMacSignature is AC-042: no quarantine flag and a valid signature.
func checkMacSignature(t *testing.T, path string) {
	t.Helper()
	out, code := asRoot(30*time.Second, "/usr/bin/xattr", "-l", path)
	if code != 0 || strings.Contains(out, "com.apple.quarantine") {
		t.Errorf("AC-042: %s has a quarantine flag or xattr failed (exit %d): %s", path, code, out)
	}
	if runtime.GOARCH != "arm64" {
		t.Logf("AC-042: codesign check only on arm64 (this runner is %s)", runtime.GOARCH)
		return
	}
	out, code = asRoot(30*time.Second, "/usr/bin/codesign", "--verify", "--verbose", path)
	if code != 0 {
		t.Errorf("AC-042: codesign --verify %s failed (exit %d): %s", path, code, out)
	}
}

// platformFacts is a short description for the logs.
func platformFacts() string {
	out, _ := runCmd(10*time.Second, "", "/usr/bin/sw_vers")
	return strings.ReplaceAll(strings.TrimSpace(out), "\n", "; ")
}

func goBuildEnv() []string { return nil }

func dumpExtra(t *testing.T) {
	out, _ := asRoot(30*time.Second, "/bin/launchctl", "print", "system/"+entryLabel)
	t.Logf("launchctl print:\n%s", out)
}

// killScripts ends every running installer script (and the sudo that started it).
func killScripts(t *testing.T) {
	asRoot(30*time.Second, "/usr/bin/pkill", "-9", "-f", scriptName)
}

// scriptCommandEnv runs the script as root with extra environment entries. The
// entries go through env(1), because sudo would drop them.
func scriptCommandEnv(script string, args, env []string) (string, []string, []string) {
	argv := append([]string{"-n", "/usr/bin/env"}, env...)
	argv = append(argv, "/bin/bash", script)
	return "sudo", append(argv, args...), nil
}

// applyPrintedCommands: macOS has no first step to prove (the old layout is root-owned).
func applyPrintedCommands(t *testing.T, out string) int { return 0 }

// tempEnv points the temporary folder at dir.
func tempEnv(dir string) []string { return []string{"TMPDIR=" + dir} }

// fakeToolEnv puts programs first in PATH that write marker when they run. The
// script resets PATH and uses absolute programs, so none may ever run.
func fakeToolEnv(t *testing.T, marker string) []string {
	t.Helper()
	dir := filepath.Join(w.work, "faketools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "#!/bin/sh\n/usr/bin/touch '" + marker + "'\nexit 1\n"
	for _, name := range []string{"curl", "shasum", "awk", "sed", "grep", "tr", "cut", "head", "wc", "date", "seq", "sleep", "cmp", "id", "uname", "mkdir", "cp", "mv", "rm", "chmod", "chown"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PATH=" + dir + ":/usr/bin:/bin:/usr/sbin:/sbin"}
}

// foreignOwnedData makes the data folder /var/lib/riot owned by the ordinary
// runner user and plants an install-backup in it (SEC-001). The returned
// function puts everything back.
func foreignOwnedData(t *testing.T) func() {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if out, code := asRoot(30*time.Second, "/bin/mkdir", "-p", "/var/lib/riot"); code != 0 {
		t.Fatalf("mkdir: %s", out)
	}
	if err := rootWriteFile(lay.backupDir+"/case", []byte("move\n"), "644"); err != nil {
		t.Fatal(err)
	}
	if out, code := asRoot(30*time.Second, "/usr/sbin/chown", "-R", u.Username, "/var/lib/riot"); code != 0 {
		t.Fatalf("chown: %s", out)
	}
	return func() {
		rootRemoveAll(lay.backupDir)
		asRoot(30*time.Second, "/usr/sbin/chown", "root:wheel", "/var/lib/riot")
	}
}
