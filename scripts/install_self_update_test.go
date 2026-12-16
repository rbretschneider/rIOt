package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// These tests read the installer scripts as text. They never run an installer:
// the real behaviour is proved on macOS and Windows runners (test/e2e).

func macScript(t *testing.T) string { return readPackagingFile(t, "install-macos.sh") }
func winScript(t *testing.T) string { return readPackagingFile(t, "install-windows.ps1") }
func nonBlank(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// codeLines drops comment lines, so a rule is not satisfied by a comment.
func codeLines(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func TestInstallSelfUpdate_AC033_StampsAreExactlyOnceAndValidated(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	for _, tc := range []struct {
		name, text string
		stamps     []string
	}{
		{"install-macos.sh", mac, []string{"@@RIOT_VERSION@@", "@@SHA256_LAUNCHER_DARWIN_AMD64@@", "@@SHA256_LAUNCHER_DARWIN_ARM64@@"}},
		{"install-windows.ps1", win, []string{"@@RIOT_VERSION@@", "@@SHA256_LAUNCHER_WINDOWS_AMD64@@"}},
	} {
		for _, stamp := range tc.stamps {
			if n := strings.Count(tc.text, stamp); n != 1 {
				t.Errorf("%s must contain %s exactly once so the stamp tool and the validation cannot disagree; found %d", tc.name, stamp, n)
			}
		}
	}
	// The refusal of an unstamped script must test the shape of the values, not
	// compare with the placeholder (which stamping would rewrite).
	for _, want := range []string{`^[0-9]+\.[0-9]+\.[0-9]+$`, `^[0-9a-f]{64}$`} {
		if !strings.Contains(mac, want) || !strings.Contains(win, strings.ReplaceAll(want, "$", `\z`)) {
			t.Errorf("both scripts must validate stamps with %q (the whole value; \\z on Windows)", want)
		}
	}
	// verify gets the script file itself, so a changed script fails.
	for name, text := range map[string]string{"mac": mac, "win": win} {
		if !strings.Contains(text, "--script-file") || !strings.Contains(text, "--script-asset") {
			t.Errorf("%s script must pass its own file to riot-launcher verify", name)
		}
	}
	if !strings.Contains(mac, "not from a pipe") || !strings.Contains(win, "must run from a file") {
		t.Error("a piped script must be refused with a clear message")
	}
}

func TestInstallSelfUpdate_SEC002_MacSafeEnvironmentAndSingleEntry(t *testing.T) {
	mac := macScript(t)
	if !strings.HasPrefix(mac, "#!/bin/bash -p\n") {
		t.Fatal("first line must be #!/bin/bash -p")
	}
	code := strings.Split(codeLines(mac), "\n")
	var first []string
	for _, l := range code {
		if strings.TrimSpace(l) != "" {
			first = append(first, strings.TrimSpace(l))
		}
		if len(first) == 7 {
			break
		}
	}
	want := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "export PATH", "LC_ALL=C", "export LC_ALL", "umask 077"}
	for i, w := range want {
		if first[i] != w {
			t.Fatalf("statement %d = %q; want %q (safe environment must come first)", i+1, first[i], w)
		}
	}
	if !strings.HasPrefix(first[5], "unset TMPDIR CDPATH CURL_HOME") {
		t.Errorf("statement 6 = %q; want unset of TMPDIR CDPATH CURL_HOME", first[5])
	}
	lines := nonBlank(mac)
	if last := strings.TrimSpace(lines[len(lines)-1]); last != `main "$@"` {
		t.Errorf("last line = %q; all work must be in one function called last", last)
	}
	for _, bad := range []string{"set -x", "set -o xtrace", "Set-ExecutionPolicy"} {
		if strings.Contains(mac, bad) {
			t.Errorf("script must not contain %q", bad)
		}
	}
	// curl: -q first, HTTPS only, also after redirects.
	if !regexp.MustCompile(`/usr/bin/curl -q --proto '=https' --proto-redir '=https'`).MatchString(mac) {
		t.Error("curl must run as: /usr/bin/curl -q --proto '=https' --proto-redir '=https' ...")
	}
	// Every program is called with an absolute path, or is a builtin or a
	// tool found only through the fixed PATH.
	for _, tool := range []string{"launchctl", "shasum", "plutil", "sysctl"} {
		for _, l := range strings.Split(codeLines(mac), "\n") {
			if regexp.MustCompile(`(^|[ (\x60$])`+tool+` `).MatchString(l) && !strings.Contains(l, "/"+tool) && !strings.Contains(l, "entry_") {
				t.Errorf("%s must be called by absolute path: %q", tool, l)
			}
		}
	}
}

func TestInstallSelfUpdate_SEC002_WindowsSafeEnvironment(t *testing.T) {
	win := winScript(t)
	code := codeLines(win)
	iParam := strings.Index(code, "param(")
	iModule := strings.Index(code, "$env:PSModulePath = [System.IO.Path]::Combine($PSHOME, 'Modules')")
	if iParam < 0 || iModule < iParam {
		t.Fatal("param block must be first and PSModulePath must be set right after it")
	}
	firstCmdlet := regexp.MustCompile(`(?m)^\s*(Set-StrictMode|Get-|New-|Join-Path|Test-Path|Write-Host)`).FindStringIndex(code[iModule:])
	if firstCmdlet == nil || firstCmdlet[0] <= 0 {
		t.Fatal("expected cmdlets after the PSModulePath assignment")
	}
	for _, bad := range []string{"Set-ExecutionPolicy", "Read-Host", "Pause", "$env:ProgramFiles", "$env:ProgramData", "$env:PROGRAMDATA", "$env:TEMP", "$env:TMP", "GetTempPath", "Get-FileHash", "Invoke-Expression", "iex "} {
		if strings.Contains(code, bad) {
			t.Errorf("script must not contain %q", bad)
		}
	}
	for _, want := range []string{"GetFolderPath('ProgramFiles')", "GetFolderPath('CommonApplicationData')", "GetFolderPath('System')"} {
		if !strings.Contains(code, want) {
			t.Errorf("paths must come from the known-folder API: missing %s", want)
		}
	}
	lines := nonBlank(win)
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "Invoke-Script" {
		t.Errorf("last line = %q; all work must be in one function called last", last)
	}
	// System programs only through the absolute path of the system folder.
	for _, l := range strings.Split(code, "\n") {
		if regexp.MustCompile(`(?i)\b(schtasks|icacls|takeown|sc)\.exe\b`).MatchString(l) && !strings.Contains(l, "Join-Path $system") {
			t.Errorf("system programs must be reached through the system folder path: %q", l)
		}
	}
}

func TestInstallSelfUpdate_Encoding(t *testing.T) {
	for _, name := range []string{"install-macos.sh", "install-windows.ps1", "stamp-installers.sh"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "\r") {
			t.Errorf("%s must keep LF line endings", name)
		}
		if name == "install-windows.ps1" {
			for i, b := range data {
				if b > 0x7e || (b < 0x20 && b != '\n' && b != '\t') {
					t.Fatalf("install-windows.ps1 must be pure ASCII; byte 0x%02x at offset %d", b, i)
				}
			}
		}
	}
}

func TestInstallSelfUpdate_BashSyntax(t *testing.T) {
	bash := findBash(t)
	for _, name := range []string{"install-macos.sh", "stamp-installers.sh"} {
		// -n parses only; nothing is executed.
		if out, err := exec.Command(bash, "-n", name).CombinedOutput(); err != nil {
			t.Errorf("bash -n %s: %v\n%s", name, err, out)
		}
	}
}

// macOS ships bash 3.2: no associative arrays, no case-changing expansions.
func TestInstallSelfUpdate_MacScriptIsBash32(t *testing.T) {
	code := codeLines(macScript(t))
	for _, bad := range []string{"declare -A", "local -A", "mapfile", "readarray", "${!", "&>>", "|&", "${1,,}", ",,}", "^^}", "coproc"} {
		if strings.Contains(code, bad) {
			t.Errorf("bash 3.2 has no %q", bad)
		}
	}
	if regexp.MustCompile(`\[\[\s.*=~`).MatchString(code) {
		t.Error("avoid [[ =~ ]]: quoting rules differ in bash 3.2")
	}
}

func TestInstallSelfUpdate_PowerShellParses(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the PowerShell parser is checked on Windows")
	}
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("powershell.exe not found")
	}
	abs, _ := filepath.Abs("install-windows.ps1")
	cmd := `$e=$null;$t=$null;[void][System.Management.Automation.Language.Parser]::ParseFile($args[0],[ref]$t,[ref]$e);if($e){$e|ForEach-Object{$_.ToString()};exit 1}`
	out, err := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", "& {"+cmd+"}", abs).CombinedOutput()
	if err != nil {
		t.Fatalf("install-windows.ps1 does not parse: %v\n%s", err, out)
	}
}

func TestInstallSelfUpdate_SEC001_CheckComesFirstAndNeverRepairs(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	main := mac[strings.Index(mac, "main() {"):]
	order := []string{"verify_downloads", "run_check --before-install", "recover_interrupted", "detect_case", "do_install"}
	prev := -1
	for _, step := range order {
		i := strings.Index(main, step)
		if i < 0 || i < prev {
			t.Fatalf("mac main(): %q must come after the previous steps %v", step, order)
		}
		prev = i
	}
	wmain := win[strings.Index(win, "function Main {"):]
	prev = -1
	for _, step := range []string{"Test-Downloads", "Invoke-Check $true", "Resume-Interrupted", "Find-Case", "Install-Everything"} {
		i := strings.Index(wmain, step)
		if i < 0 || i < prev {
			t.Fatalf("Windows Main: %q out of order", step)
		}
		prev = i
	}
	// Nothing repairs an existing folder. Owner and rules are written only for
	// what the script creates itself: in New-ProtectedSecurity (create call) and
	// Set-AdminOwner (a file just created).
	winCode := codeLines(win)
	for _, fn := range []string{"function New-ProtectedSecurity", "function Set-AdminOwner"} {
		i := strings.Index(winCode, fn)
		j := strings.Index(winCode[i:], "\n}\n")
		winCode = winCode[:i] + winCode[i+j:]
	}
	for _, bad := range []string{"takeown", "SetOwner", "SetAccessControl", "Set-Acl", "Invoke-Native $script:Icacls"} {
		if strings.Contains(winCode, bad) {
			t.Errorf("Windows script must not change the owner or rules of an existing folder: %s", bad)
		}
	}
	for _, bad := range []string{"chmod -R", "chown -R", "chmod -h", "install -d"} {
		if strings.Contains(codeLines(mac), bad) {
			t.Errorf("mac script must not repair or reuse folders: %s", bad)
		}
	}
	if !strings.Contains(mac, "exit 4") || !strings.Contains(mac, "never repairs") || !strings.Contains(win, "never repairs") {
		t.Error("an unsafe folder must exit 4 with the way to inspect and fix it")
	}
	if !strings.Contains(win, "$info.Create((New-ProtectedSecurity $true))") {
		t.Error("Windows folders must be created with their protected rules in the create call")
	}
	if !strings.Contains(mac, `mkdir -m "$mode" "$path"`) {
		t.Error("mac folders must be created with their final mode in the create call")
	}
}

func TestInstallSelfUpdate_SEC003_PrivateTempFolder(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	if !strings.Contains(mac, "TEMP_ROOT='/private/var/root'") || !strings.Contains(mac, "riot-install.") {
		t.Error("mac work folder must be /private/var/root/riot-install.<random>")
	}
	if strings.Contains(codeLines(mac), "mktemp") || strings.Contains(codeLines(mac), "$TMPDIR") {
		t.Error("mac script must not use mktemp or TMPDIR")
	}
	if !strings.Contains(win, "'riot-install-'") || !strings.Contains(win, "Join-Path $script:ProgramFiles ('riot-install-'") {
		t.Error("Windows work folder must be Program Files\\riot-install-<random>")
	}
	for name, text := range map[string]string{"mac": mac, "win": win} {
		if !strings.Contains(text, "riot-install") {
			t.Errorf("%s: leftovers of killed runs must be removed by name pattern", name)
		}
	}
	// Asset files are copied first; later steps use only the copies.
	if !strings.Contains(mac, `cp "$ASSET_DIR/$name" "$TMP_DIR/$name"`) {
		t.Error("mac: --asset-dir files must be copied into the private folder")
	}
	if !strings.Contains(win, "Copy-Item -LiteralPath $src -Destination (Join-Path $script:TmpDir $Name)") {
		t.Error("Windows: -AssetDir files must be copied into the private folder")
	}
	if !strings.Contains(mac, "trap on_exit EXIT") || !strings.Contains(win, "finally {") {
		t.Error("the work folder must be removed at every exit")
	}
}

func TestInstallSelfUpdate_SEC008_KeysNeverLeakOrInject(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	for _, want := range []string{"--key-file", "--bootstrap-key-file"} {
		if !strings.Contains(mac, want) {
			t.Errorf("mac script lacks %s", want)
		}
	}
	for _, want := range []string{"-KeyFile", "-BootstrapKeyFile"} {
		if !strings.Contains(win, want) {
			t.Errorf("Windows script lacks %s", want)
		}
	}
	// The key variables never reach output or another program's arguments.
	macKey := regexp.MustCompile(`\$\{?(KEY|BOOTSTRAP_KEY)\b`)
	for _, l := range strings.Split(codeLines(mac), "\n") {
		if !macKey.MatchString(l) {
			continue
		}
		for _, sink := range []string{"say ", "warn ", "die ", "echo ", "printf '%s\\n'", "logger"} {
			if strings.Contains(l, sink) {
				t.Errorf("mac: key variable on an output line: %q", strings.TrimSpace(l))
			}
		}
	}
	winKey := regexp.MustCompile(`\$script:(KeyArg|BootstrapArg)\b`)
	for _, l := range strings.Split(codeLines(win), "\n") {
		if !winKey.MatchString(l) {
			continue
		}
		for _, sink := range []string{"Write-Say", "Write-Warn", "Write-Host", "Fail ", "WriteLine", "Invoke-Native"} {
			// the length test and the YAML line are the only uses next to a sink
			if strings.Contains(l, sink) && !strings.Contains(l, ".Length") {
				t.Errorf("Windows: key variable on an output or program line: %q", strings.TrimSpace(l))
			}
		}
	}
	for _, text := range []string{codeLines(mac), codeLines(win)} {
		if strings.Contains(text, "set -x") || strings.Contains(text, "Set-PSDebug") || strings.Contains(text, "Start-Transcript") {
			t.Error("tracing must stay off")
		}
	}
	// Control characters, quotes, backslashes are refused.
	if !strings.Contains(mac, `*\"*|*\'*|*\\*)`) || !strings.Contains(mac, "[:graph:]") {
		t.Error("mac: values with control characters, quotes or backslashes must be refused")
	}
	if !strings.Contains(win, `^[\x21-\x7E]+\z`) || !strings.Contains(win, `["''\\]`) {
		t.Error("Windows: values with control characters, quotes or backslashes must be refused")
	}
}

func TestInstallSelfUpdate_AC035_RefusalsBeforeAnyChange(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	for name, text := range map[string]string{"mac": mac, "win": win} {
		for _, want := range []string{"needs", "Nothing was changed", "older"} {
			_ = want
		}
		if !strings.Contains(text, "A fresh install needs") && !strings.Contains(text, "A first install needs") {
			t.Errorf("%s: a missing server address must be refused with a message", name)
		}
		if !strings.Contains(text, "is newer than this release") {
			t.Errorf("%s: an older release must be refused", name)
		}
	}
	if !strings.Contains(mac, `die 2 "Run this script as root`) || !strings.Contains(win, "Run this script as Administrator") {
		t.Error("missing rights must exit 2 with a clear message")
	}
	if !strings.Contains(mac, "die 6 ") || !strings.Contains(win, "Fail 6 ") {
		t.Error("older release must exit 6")
	}
	// The refusals happen before the first folder is created.
	if m := mac[strings.Index(mac, "main() {"):]; strings.Index(m, "Run this script as root") > strings.Index(m, "prepare_temp") {
		t.Error("mac: the rights check must precede folder creation")
	}
}

func TestInstallSelfUpdate_SEC012_UninstalledDuringMoveRestoresNothing(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	if !regexp.MustCompile(`13\) NO_RESTORE=1; die 1 "The device was uninstalled`).MatchString(mac) {
		t.Error("mac: wait exit 13 must end the script without a restore")
	}
	if !regexp.MustCompile(`13 \{ \$script:NoRestore = \$true; Fail 1 .The device was uninstalled`).MatchString(win) {
		t.Error("Windows: wait exit 13 must end the script without a restore")
	}
}

func TestInstallSelfUpdate_Limits(t *testing.T) {
	mac, win := macScript(t), winScript(t)
	if !strings.Contains(mac, `--max-time "$left"`) || !strings.Contains(mac, "DOWNLOAD_BUDGET_SECONDS=150") || !strings.Contains(win, "TotalSeconds -gt $left") || !strings.Contains(win, "$script:DownloadBudgetSeconds = 150") {
		t.Error("downloads are limited to 150 seconds together")
	}
	if !strings.Contains(mac, "WAIT_TRIAL_SECONDS=420") || !strings.Contains(win, "$script:WaitTrialSeconds = 420") || !strings.Contains(mac, "OVERALL_SECONDS=900") || !strings.Contains(win, "$script:OverallSeconds = 900") {
		t.Error("the whole run is limited to 15 minutes and the trial wait is 7 minutes")
	}
	if !strings.Contains(mac, "--max-filesize") || !strings.Contains(win, "larger than its limit") {
		t.Error("download sizes are limited")
	}
	// Defaults of a fresh install: nothing risky is on.
	for name, text := range map[string]string{"mac": mac, "win": win} {
		for _, want := range []string{"allow_reboot: false", "allow_shutdown: false", "allow_patching: false", "host_terminal:", "enabled: false"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: fresh config lacks %q", name, want)
			}
		}
		if !strings.Contains(text, "- security") || strings.Contains(text, "- docker") || strings.Contains(text, "- usb") {
			t.Errorf("%s: collector list must hold only collectors that exist on these systems", name)
		}
	}
}

// ---- the stamp tool is not an installer: it runs against a temp folder.

func runStamp(t *testing.T, dir, version string) (string, error) {
	t.Helper()
	bash := findBash(t)
	script, _ := filepath.Abs("stamp-installers.sh")
	script, dir = filepath.ToSlash(script), filepath.ToSlash(dir)
	out, err := exec.Command(bash, script, dir, version).CombinedOutput()
	return string(out), err
}

func stampFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for src, dst := range map[string]string{"install-macos.sh": "install-macos.sh", "install-windows.ps1": "install-windows.ps1"} {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, dst), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"riot-launcher-darwin-amd64", "riot-launcher-darwin-arm64", "riot-launcher-windows-amd64.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("launcher "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestInstallSelfUpdate_StampTool(t *testing.T) {
	t.Run("stamps version and hashes, nothing else changes", func(t *testing.T) {
		dir := stampFixture(t)
		before := readPackagingFile(t, "install-macos.sh")
		out, err := runStamp(t, dir, "9.0.1")
		if err != nil {
			t.Fatalf("stamp failed: %v\n%s", err, out)
		}
		mac := readPackagingFile(t, filepath.Join(dir, "install-macos.sh"))
		if !strings.Contains(mac, "STAMP_VERSION='9.0.1'") || strings.Contains(mac, "@@") {
			t.Error("mac script not fully stamped")
		}
		if !regexp.MustCompile(`STAMP_SHA256_ARM64='[0-9a-f]{64}'`).MatchString(mac) {
			t.Error("arm64 launcher hash missing")
		}
		win := readPackagingFile(t, filepath.Join(dir, "install-windows.ps1"))
		if !strings.Contains(win, "'9.0.1'") || strings.Contains(win, "@@") {
			t.Error("Windows script not fully stamped")
		}
		unstamped := strings.NewReplacer("@@RIOT_VERSION@@", "9.0.1").Replace(before)
		if len(strings.Split(mac, "\n")) != len(strings.Split(unstamped, "\n")) {
			t.Error("stamping changed the number of lines")
		}
	})
	t.Run("refuses a version that is not x.y.z", func(t *testing.T) {
		for _, v := range []string{"v9.0.1", "9.0", "9.0.1-rc1", "", "9.0.1; rm"} {
			if out, err := runStamp(t, stampFixture(t), v); err == nil {
				t.Errorf("version %q must be refused; output: %s", v, out)
			}
		}
	})
	t.Run("refuses when a launcher file is missing", func(t *testing.T) {
		dir := stampFixture(t)
		_ = os.Remove(filepath.Join(dir, "riot-launcher-windows-amd64.exe"))
		if out, err := runStamp(t, dir, "9.0.1"); err == nil {
			t.Errorf("a missing launcher must be refused; output: %s", out)
		}
	})
	t.Run("refuses a script with a doubled placeholder", func(t *testing.T) {
		dir := stampFixture(t)
		p := filepath.Join(dir, "install-macos.sh")
		data, _ := os.ReadFile(p)
		_ = os.WriteFile(p, append(data, []byte("\n# @@RIOT_VERSION@@\n")...), 0o644)
		if out, err := runStamp(t, dir, "9.0.1"); err == nil {
			t.Errorf("a placeholder that occurs twice must be refused; output: %s", out)
		}
	})
}

// ---------------------------------------------------------------- review round: restore on every failure

func TestInstallSelfUpdate_Review_MacRestoresAtTheSingleExitPoint(t *testing.T) {
	code := codeLines(macScript(t))
	for _, want := range []string{
		"trap on_exit EXIT",
		"trap '' PIPE",
		"trap '' HUP",
		"trap 'exit 130' INT",
		"trap 'exit 143' TERM",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("install-macos.sh lacks %q", want)
		}
	}
	if strings.Contains(code, "trap cleanup EXIT") {
		t.Error("the exit trap must be on_exit (restore and clean-up), not cleanup alone")
	}
	exit := between(t, code, "on_exit() {", "\n}\n")
	for _, want := range []string{`"$CRITICAL" = 1`, `"$NO_RESTORE" = 0`, `restore_former "$CASE"`, "rc=7", `exit "$rc"`} {
		if !strings.Contains(exit, want) {
			t.Errorf("on_exit lacks %q", want)
		}
	}
	// The critical section starts in save_backup, before anything is created.
	backup := between(t, code, "save_backup() {", "\n}\n")
	if !strings.Contains(backup, "enter_critical") || strings.Index(backup, "enter_critical") > strings.Index(backup, "make_dir") {
		t.Error("save_backup must enter the critical section first")
	}
	// No call may restore on its own: that would skip the exit point.
	if strings.Contains(between(t, code, "fail_restore() {", "\n}\n"), "restore_former") {
		t.Error("fail_restore must only end the script; the restore runs at on_exit")
	}
	// The two exceptions.
	if !regexp.MustCompile(`13\) NO_RESTORE=1; die 1`).MatchString(code) {
		t.Error("exit 13 (uninstalled) must restore nothing")
	}
	if !strings.Contains(between(t, code, "wait_id() {", "\n}\n"), "NO_RESTORE=1") {
		t.Error("a failed trial after a healthy launcher upgrade must keep the new launcher")
	}
	// Exit codes survive: 4 for an unsafe folder.
	if !strings.Contains(code, `fail_restore "A folder is not safe for the agent." 4`) {
		t.Error("an unsafe folder at stage must exit 4 after the restore")
	}
}

func TestInstallSelfUpdate_Review_WindowsRestoresAtTheSingleExitPoint(t *testing.T) {
	code := codeLines(winScript(t))
	script := between(t, code, "function Invoke-Script {", "\nInvoke-Script")
	finally := script[strings.Index(script, "finally"):]
	for _, want := range []string{"$script:CanRestore", "-not $script:NoRestore", "Restore-Former $script:Case", "$script:ExitCode = 7"} {
		if !strings.Contains(finally, want) {
			t.Errorf("the finally block lacks %q (the restore must be at the single exit point)", want)
		}
	}
	if strings.Contains(between(t, code, "function Stop-AndRestore", "\n}\n"), "Restore-Former") {
		t.Error("Stop-AndRestore must only end the script; the restore runs in Invoke-Script")
	}
	if !strings.Contains(code, "13 { $script:NoRestore = $true; Fail 1") {
		t.Error("exit 13 (uninstalled) must restore nothing")
	}
	if !strings.Contains(between(t, code, "function Wait-Id", "\n}\n"), "$script:NoRestore = $true") {
		t.Error("a failed trial after a healthy launcher upgrade must keep the new launcher")
	}
	if !strings.Contains(code, "4 { Stop-AndRestore 'A folder is not safe for the agent.' 4 }") {
		t.Error("an unsafe folder at stage must exit 4 after the restore")
	}
	save := between(t, code, "function Save-Backup {", "\n}\n")
	if !strings.Contains(save, "$script:CanRestore = $true") ||
		strings.Index(save, "$script:CanRestore = $true") > strings.Index(save, "New-ProtectedDirectory") {
		t.Error("Save-Backup must enter the critical section before it creates anything")
	}
}

func TestInstallSelfUpdate_Review_MacSmallFixes(t *testing.T) {
	code := codeLines(macScript(t))
	if !strings.Contains(code, `make_dir 700 "$CONF_DIR"`) || strings.Contains(code, `make_dir 755 "$CONF_DIR"`) {
		t.Error("/etc/riot must be created with mode 700")
	}
	start := between(t, code, "entry_start() {", "\n}\n")
	if !strings.Contains(start, "for attempt in 1 2 3 4 5") || !strings.Contains(start, "sleep 2") {
		t.Error("entry_start must try 5 times, 2 seconds apart")
	}
	stage := between(t, code, "stage_agent() {", "\n}\n")
	if !strings.Contains(stage, `[ -L "$OLD_AGENT" ]`) || !strings.Contains(stage, "--installed") {
		t.Error("--installed must also be passed when the old agent is a link")
	}
}

func TestInstallSelfUpdate_Review_UpgradeWaitsForIdleBeforeAnyChange(t *testing.T) {
	mac := codeLines(macScript(t))
	body := between(t, mac, "do_install() {", "\n}\n")
	if !strings.Contains(body, "wait_idle") || strings.Index(body, "wait_idle") > strings.Index(body, "save_backup") {
		t.Error("macOS: wait_idle must run before save_backup (before anything changes)")
	}
	if !strings.Contains(between(t, mac, "wait_idle() {", "\n}\n"), "IDLE_BUDGET_SECONDS / 3") ||
		!strings.Contains(between(t, mac, "wait_idle() {", "\n}\n"), "sleep 3") {
		t.Error("macOS: wait_idle must be bounded by the idle budget (120 s)")
	}
	win := codeLines(winScript(t))
	wbody := between(t, win, "function Install-Everything {", "\n}\n")
	if !strings.Contains(wbody, "Wait-LauncherIdle") || strings.Index(wbody, "Wait-LauncherIdle") > strings.Index(wbody, "Save-Backup") {
		t.Error("Windows: Wait-LauncherIdle must run before Save-Backup")
	}
	if !strings.Contains(between(t, win, "function Wait-LauncherIdle {", "\n}\n"), "$script:IdleBudgetSeconds / 3") {
		t.Error("Windows: the idle wait must be bounded by the idle budget (120 s)")
	}
	if !strings.Contains(win, "Test-AnyEntry $script:OldAgent") {
		t.Error("Windows: --installed must also be passed when the old agent is a link")
	}
}

// between returns the text from the first start marker to the next end marker.
func between(t *testing.T, s, start, end string) string {
	t.Helper()
	i := strings.Index(s, start)
	if i < 0 {
		t.Fatalf("marker %q not found", start)
	}
	rest := s[i:]
	j := strings.Index(rest[len(start):], end)
	if j < 0 {
		return rest
	}
	return rest[:len(start)+j]
}

// ---------------------------------------------------------------- QA round: D-01, D-03, D-06, D-07

func TestInstallSelfUpdate_QA_WindowsOwnerIsAdministrators(t *testing.T) {
	code := codeLines(winScript(t))
	sec := between(t, code, "function New-ProtectedSecurity", "\n}\n")
	if !strings.Contains(sec, "$sec.SetOwner($script:SidAdmins)") {
		t.Error("New-ProtectedSecurity must set the owner to Administrators in the create call")
	}
	for _, want := range []string{
		"Set-AdminOwner $new", "Set-AdminOwner $script:LauncherPrev", "Set-AdminOwner $tmp",
		"Set-AdminOwner $taskFile", "Set-AdminOwner $caseFile", "Set-AdminOwner $script:TmpLauncher",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("a file the script creates must get its owner set: %q is missing", want)
		}
	}
	// The owner is set before the launcher's full check runs on the new launcher.
	body := between(t, code, "function Install-Everything {", "\n}\n")
	if strings.Index(body, "Install-LauncherFile") > strings.Index(body, "Invoke-Check $false") {
		t.Error("the launcher file must be installed (owner set) before the full check")
	}
}

func TestInstallSelfUpdate_QA_ExitFourPrintsTheExactCommands(t *testing.T) {
	win := codeLines(winScript(t))
	help := between(t, win, "function Write-FolderHelp", "\n}\n")
	for _, want := range []string{
		`/setowner "*S-1-5-32-544" /T /C /L`,
		`/inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F"`,
		`\*" /reset /T /C /L`,
		"$script:RiotDataDir", "$script:RiotProgramDir",
		"agent.yaml names your own server",
	} {
		if !strings.Contains(help, want) {
			t.Errorf("the exit-4 help lacks %q", want)
		}
	}
	// There is no switch that repairs a folder (SEC-001.3).
	for _, bad := range []string{"-ResetDataPermissions", "-Repair", "-Force"} {
		if strings.Contains(strings.SplitN(win, "function Fail", 2)[0], bad) {
			t.Errorf("the script must not have a repair switch (%s)", bad)
		}
	}
	mac := codeLines(macScript(t))
	uf := between(t, mac, "unsafe_folder() {", "\n}\n")
	for _, want := range []string{"/usr/sbin/chown root:wheel", "/bin/chmod -N", "/bin/chmod go-w", "exit 4"} {
		if !strings.Contains(uf, want) {
			t.Errorf("macOS unsafe_folder lacks %q", want)
		}
	}
	readme := readPackagingFile(t, "../README.md")
	for _, want := range []string{`/setowner "*S-1-5-32-544" /T /C /L`, `/inheritance:r /grant:r "*S-1-5-18:(OI)(CI)F"`, "Do not close the window"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README lacks %q", want)
		}
	}
}

func TestInstallSelfUpdate_QA_RegexesMatchTheWholeValue(t *testing.T) {
	win := codeLines(winScript(t))
	for _, l := range strings.Split(win, "\n") {
		if (strings.Contains(l, "-match '^") || strings.Contains(l, "-notmatch '^") || strings.Contains(l, "-cmatch '^") || strings.Contains(l, "-cnotmatch '^")) &&
			strings.Contains(l, "$'") {
			t.Errorf("a PowerShell regex ends with $ (it also matches before a final line feed); use \\z: %s", strings.TrimSpace(l))
		}
	}
	if !strings.Contains(win, `'^[\x21-\x7E]+\z'`) {
		t.Error("Assert-SafeValue must use \\z")
	}
	mac := codeLines(macScript(t))
	if strings.Contains(mac, "| grep -Eq '^[0-9a-f]{") {
		t.Error("macOS: hash and id checks must use whole_match (grep tests each line alone)")
	}
	if !strings.Contains(mac, "whole_match() {") {
		t.Error("macOS: whole_match is missing")
	}
}

func TestInstallSelfUpdate_QA_InterruptedRunWaitsForIdleBeforeCleanup(t *testing.T) {
	mac := codeLines(macScript(t))
	rec := between(t, mac, "recover_interrupted() {", "\n}\n")
	if i, j := strings.Index(rec, "wait_idle"), strings.Index(rec, `rm -rf "$BACKUP_DIR"`); i < 0 || i > j {
		t.Error("macOS: recover_interrupted must wait for idle before it deletes the backup")
	}
	win := codeLines(winScript(t))
	res := between(t, win, "function Resume-Interrupted {", "\n}\n")
	if i, j := strings.Index(res, "Wait-LauncherIdle"), strings.Index(res, "Remove-Item -LiteralPath $script:BackupDir"); i < 0 || i > j {
		t.Error("Windows: Resume-Interrupted must wait for idle before it deletes the backup")
	}
}

func TestInstallSelfUpdate_QA_DoNotCloseNoticeAndOverallLimit(t *testing.T) {
	win := codeLines(winScript(t))
	if !strings.Contains(win, "Do not close this window. If it is closed, the agent stays off, also after a restart, until this script runs again.") {
		t.Error("Windows: the do-not-close notice is missing")
	}
	body := between(t, win, "function Install-Everything {", "\n}\n")
	if strings.Index(body, "Write-DoNotClose") > strings.Index(body, "Stop-Entry") {
		t.Error("Windows: the notice must come before the start entry is stopped")
	}
	if !strings.Contains(body, "$script:OverallSeconds") && !strings.Contains(win, "$script:OverallSeconds - $script:WaitHealthySeconds - $script:WaitTrialSeconds") {
		t.Error("Windows: the overall limit must be checked before the change")
	}
	mac := codeLines(macScript(t))
	if !strings.Contains(mac, "OVERALL_SECONDS - WAIT_HEALTHY_SECONDS - WAIT_TRIAL_SECONDS") {
		t.Error("macOS: the overall limit must be checked before the change")
	}
}

// In strict mode a function that returns no item or one item has no Count.
// The result must be wrapped in @() first (found by the Windows e2e job).
func TestInstallSelfUpdate_WindowsCountsOnlyWrappedResults(t *testing.T) {
	bad := regexp.MustCompile(`(?:^|[^@])\([A-Z][A-Za-z]+-[A-Za-z]+[^()]*\)\.Count`)
	if m := bad.FindString(codeLines(winScript(t))); m != "" {
		t.Errorf("%q fails in strict mode with fewer than two results; write @(...).Count", m)
	}
	if !bad.MatchString("if ((Get-RiotProcesses).Count -eq 0)") || bad.MatchString("if (@(Get-RiotProcesses).Count -eq 0)") {
		t.Error("the pattern of this test is wrong")
	}
}
