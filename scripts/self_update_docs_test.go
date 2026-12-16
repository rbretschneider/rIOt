package scripts

import (
	"regexp"
	"strings"
	"testing"
)

func selfUpdateSection(t *testing.T) string {
	t.Helper()
	readme := readPackagingFile(t, "../README.md")
	start := strings.Index(readme, "### Self-update on macOS and Windows")
	if start < 0 {
		t.Fatal("README has no section \"Self-update on macOS and Windows\"")
	}
	rest := readme[start:]
	end := strings.Index(rest, "\n### Known limitations")
	if end < 0 {
		t.Fatal("README: the self-update section must end before \"Known limitations\"")
	}
	return rest[:end]
}

// FR-039 names what README and CHANGELOG must describe.
func TestSelfUpdateDocs_AC044_ReadmeCoversEveryItem(t *testing.T) {
	section := selfUpdateSection(t)
	for _, item := range []struct{ what, text string }{
		{"setup heading", "#### Set up"},
		{"one-time move", "#### One-time move from today's layout"},
		{"confirmation setting", "agent.update_confirm_minutes"},
		{"confirmation setting default", "The default is 5 minutes"},
		{"confirmation setting range", "A value outside 2 to 7"},
		{"way back", "#### The way back"},
		{"logs", "#### Logs"},
		{"agent log macOS", "/var/log/riot/agent.log"},
		{"agent log Windows", `%ProgramData%\riot\logs\agent.log`},
		{"uninstall leftovers", "#### Uninstall"},
		{"leftover launcher", "riot-launcher.exe"},
		{"stop the Windows task for good", "#### Stopping the agent for good on Windows"},
		{"task disable", `schtasks /Change /TN "rIOt agent" /DISABLE`},
		{"task end", `schtasks /End /TN "rIOt agent"`},
		{"once a minute", "once a minute"},
		{"limits", "#### Limits"},
		{"Manual update", "Manual update"},
		{"key files", "--key-file"},
		{"Windows key file", "-KeyFile"},
		{"unsafe folder exit", "exit 4"},
	} {
		if !strings.Contains(section, item.text) {
			t.Errorf("README self-update section lacks %s (%q)", item.what, item.text)
		}
	}
}

// SEC-002 item 4: exact commands, a folder of the operator's own, a fixed link.
func TestSelfUpdateDocs_SEC002_ExactCommands(t *testing.T) {
	section := selfUpdateSection(t)
	for _, cmd := range []string{
		"sudo /bin/bash ./install-macos.sh",
		"powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\\install-windows.ps1",
		"https://github.com/rbretschneider/rIOt/releases/latest",
	} {
		if !strings.Contains(section, cmd) {
			t.Errorf("README must give the exact command or link %q", cmd)
		}
	}
	if !strings.Contains(section, "folder that only you can write to") {
		t.Error("README must say to download into the operator's own folder, not a shared one")
	}
}

// SEC-008: examples show key files; the direct parameters carry a warning.
func TestSelfUpdateDocs_SEC008_KeyFilesOnly(t *testing.T) {
	section := selfUpdateSection(t)
	for _, line := range strings.Split(section, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "sudo /bin/bash") || strings.HasPrefix(strings.TrimSpace(line), "powershell.exe") {
			if regexp.MustCompile(`(--key |--bootstrap-key |-Key |-BootstrapKey )`).MatchString(line) {
				t.Errorf("examples must use key files, not key parameters: %s", line)
			}
		}
	}
	if !strings.Contains(section, "Do not use them") {
		t.Error("the direct key parameters need a warning")
	}
}

// No real host name or address may appear in the public documents of this story.
func TestSelfUpdateDocs_NoRealAddresses(t *testing.T) {
	section := selfUpdateSection(t)
	if m := regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`).FindString(section); m != "" {
		t.Errorf("README section contains an IP address: %s", m)
	}
	for _, name := range []string{"install-macos.sh", "install-windows.ps1", "stamp-installers.sh", "assert-release-build.sh"} {
		text := readPackagingFile(t, name)
		if m := regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`).FindString(text); m != "" {
			t.Errorf("%s contains an IP address: %s", name, m)
		}
		if strings.Contains(strings.ToLower(text), "hawaii") {
			t.Errorf("%s contains a real host name", name)
		}
	}
}

func TestSelfUpdateDocs_AC044_ChangelogAndLimitation(t *testing.T) {
	unreleased := unreleasedSection(t, readPackagingFile(t, "../CHANGELOG.md"))
	for _, want := range []string{"[AGENT-UPDATE-001]", "install-macos.sh", "install-windows.ps1", "update_confirm_minutes", "riot-launcher", "Manual update", "000037", "e2e-selfupdate"} {
		if !strings.Contains(unreleased, want) {
			t.Errorf("CHANGELOG [Unreleased] must mention %q", want)
		}
	}
	readme := readPackagingFile(t, "../README.md")
	if strings.Contains(readme, "- **Linux only.** Installing a verified update works on Linux hosts") {
		t.Error("the \"Linux only\" limitation must be replaced")
	}
	if !strings.Contains(readme, "Needs the script on macOS and Windows") {
		t.Error("README limitations must say that macOS and Windows need the script")
	}
}
