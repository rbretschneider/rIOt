package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release gate (SEC-009) is run here against small programs built with and
// without a release key override. It reads build information only; it starts
// none of the files.

const keyPackageFlag = "github.com/DesyncTheThird/rIOt/internal/releasekey.PublicKeyBase64=dGVzdA=="

func buildProbe(t *testing.T, out, ldflags string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", out, "./testdata/assertprog")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, o)
	}
}

var releaseAssets = []string{
	"riot-agent-darwin-amd64", "riot-agent-darwin-arm64", "riot-agent-windows-amd64.exe",
	"riot-launcher-darwin-amd64", "riot-launcher-darwin-arm64", "riot-launcher-windows-amd64.exe",
}

// gateDist makes a dist folder like the release job does, up to the gate.
func gateDist(t *testing.T, version string, tweak func(dir string)) string {
	t.Helper()
	dir := t.TempDir()
	good := filepath.Join(dir, "probe.good")
	buildProbe(t, good, "-X main.version="+version)
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(good)
	for _, name := range releaseAssets {
		// each file differs, so the three launcher hashes differ
		if err := os.WriteFile(filepath.Join(dir, name), append(append([]byte(nil), data...), []byte(name)...), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"install-macos.sh", "install-windows.ps1"} {
		src, _ := os.ReadFile(name)
		if err := os.WriteFile(filepath.Join(dir, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bash := findBash(t)
	stamp, _ := filepath.Abs("stamp-installers.sh")
	if out, err := exec.Command(bash, filepath.ToSlash(stamp), filepath.ToSlash(dir), version).CombinedOutput(); err != nil {
		t.Fatalf("stamp: %v\n%s", err, out)
	}
	if tweak != nil {
		tweak(dir)
	}
	return dir
}

func writeChecksums(t *testing.T, dir string, order ...string) {
	t.Helper()
	bash := findBash(t)
	script := "cd '" + filepath.ToSlash(dir) + "' && sha256sum " + strings.Join(order, " ") + " > checksums.txt"
	if out, err := exec.Command(bash, "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("checksums: %v\n%s", err, out)
	}
}

var goodOrder = []string{
	"riot-agent-darwin-amd64", "riot-agent-darwin-arm64", "riot-agent-windows-amd64.exe",
	"riot-launcher-darwin-amd64", "riot-launcher-darwin-arm64", "riot-launcher-windows-amd64.exe",
	"install-macos.sh", "install-windows.ps1",
}

func runGate(t *testing.T, dir, version string) (string, error) {
	t.Helper()
	gate, _ := filepath.Abs("assert-release-build.sh")
	out, err := exec.Command(findBash(t), filepath.ToSlash(gate), filepath.ToSlash(dir), version).CombinedOutput()
	return string(out), err
}

func TestReleaseGate_SEC009(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("needs the go tool")
	}
	t.Run("accepts a clean release build", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", nil)
		writeChecksums(t, dir, goodOrder...)
		if out, err := runGate(t, dir, "1.2.3"); err != nil {
			t.Fatalf("a clean build must pass: %v\n%s", err, out)
		}
	})

	t.Run("fails on a build with a test key", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			buildProbe(t, filepath.Join(dir, "riot-launcher-darwin-arm64"), "-X main.version=1.2.3 -X "+keyPackageFlag)
		})
		writeChecksums(t, dir, goodOrder...)
		out, err := runGate(t, dir, "1.2.3")
		if err == nil || !strings.Contains(out, "release key override") {
			t.Fatalf("a launcher built with a test key must fail the gate; err=%v\n%s", err, out)
		}
	})

	t.Run("fails on an agent with a test key even when the version is right", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			buildProbe(t, filepath.Join(dir, "riot-agent-windows-amd64.exe"), "-X main.version=1.2.3 -X "+keyPackageFlag)
		})
		writeChecksums(t, dir, goodOrder...)
		if out, err := runGate(t, dir, "1.2.3"); err == nil {
			t.Fatalf("an agent built with a test key must fail the gate\n%s", out)
		}
	})

	t.Run("fails when the embedded version differs", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			buildProbe(t, filepath.Join(dir, "riot-agent-darwin-amd64"), "-X main.version=1.2.4")
		})
		writeChecksums(t, dir, goodOrder...)
		out, err := runGate(t, dir, "1.2.3")
		if err == nil || !strings.Contains(out, "does not carry version") {
			t.Fatalf("a wrong embedded version must fail; err=%v\n%s", err, out)
		}
	})

	t.Run("fails when the version is missing", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			buildProbe(t, filepath.Join(dir, "riot-launcher-darwin-amd64"), "-s -w")
		})
		writeChecksums(t, dir, goodOrder...)
		out, err := runGate(t, dir, "1.2.3")
		if err == nil || !strings.Contains(out, "exactly one -X main.version=") {
			t.Fatalf("a missing version must fail; err=%v\n%s", err, out)
		}
	})

	t.Run("fails when the version is set twice", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			buildProbe(t, filepath.Join(dir, "riot-launcher-darwin-amd64"), "-X main.version=1.2.3 -X main.version=1.2.3")
		})
		writeChecksums(t, dir, goodOrder...)
		if out, err := runGate(t, dir, "1.2.3"); err == nil {
			t.Fatalf("a doubled version must fail\n%s", out)
		}
	})

	t.Run("fails when a launcher changed after it was stamped", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			p := filepath.Join(dir, "riot-launcher-windows-amd64.exe")
			data, _ := os.ReadFile(p)
			_ = os.WriteFile(p, append(data, 'x'), 0o755)
		})
		writeChecksums(t, dir, goodOrder...)
		out, err := runGate(t, dir, "1.2.3")
		if err == nil || !strings.Contains(out, "wrong launcher hash") {
			t.Fatalf("a launcher that no longer matches its stamp must fail; err=%v\n%s", err, out)
		}
	})

	t.Run("fails when the new assets are not last, in order", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", nil)
		bad := append([]string{"install-macos.sh", "install-windows.ps1"}, goodOrder[:6]...)
		writeChecksums(t, dir, bad...)
		out, err := runGate(t, dir, "1.2.3")
		if err == nil || !strings.Contains(out, "last five entries") {
			t.Fatalf("a wrong checksum order must fail; err=%v\n%s", err, out)
		}
	})

	t.Run("fails on an unstamped script", func(t *testing.T) {
		dir := gateDist(t, "1.2.3", func(dir string) {
			src, _ := os.ReadFile("install-macos.sh")
			_ = os.WriteFile(filepath.Join(dir, "install-macos.sh"), src, 0o644)
		})
		writeChecksums(t, dir, goodOrder...)
		if out, err := runGate(t, dir, "1.2.3"); err == nil {
			t.Fatalf("an unstamped script must fail\n%s", out)
		}
	})
}

// The workflow runs the gate after the checksums and before the signature.
func TestReleaseGate_SEC009_WorkflowOrderAndPermissions(t *testing.T) {
	wf := readPackagingFile(t, filepath.Join("..", ".github", "workflows", "release.yml"))
	order := []string{
		"name: Build launchers", "name: Stamp installer scripts", "name: Generate checksums",
		"name: Assert release builds", "name: Sign checksums", "name: Verify signature against embedded key", "name: Create GitHub Release",
	}
	prev := -1
	for _, step := range order {
		i := strings.Index(wf, step)
		if i < 0 || i < prev {
			t.Fatalf("release.yml: step %q is missing or out of order (build, stamp, checksum, assert, sign, verify, publish)", step)
		}
		prev = i
	}
	if !strings.Contains(wf, "needs: [test, e2e]") {
		t.Error("the release job must need the end-to-end jobs")
	}
	if strings.Contains(wf, "secrets: inherit") {
		t.Error("the end-to-end jobs must not inherit secrets")
	}
	top := wf[:strings.Index(wf, "env:")]
	if !strings.Contains(top, "permissions:\n  contents: read") || strings.Contains(top, "contents: write") || strings.Contains(top, "packages: write") {
		t.Errorf("top-level permissions must be read-only:\n%s", top)
	}
	e2e := wf[strings.Index(wf, "  e2e:"):strings.Index(wf, "  agent-binaries:")]
	if strings.Contains(e2e, "write") || !strings.Contains(e2e, "contents: read") {
		t.Errorf("the e2e job must have read-only permissions:\n%s", e2e)
	}
	called := readPackagingFile(t, filepath.Join("..", ".github", "workflows", "e2e-selfupdate.yml"))
	for _, want := range []string{"workflow_call:", "permissions:\n  contents: read", "persist-credentials: false", "macos-latest", "windows-latest"} {
		if !strings.Contains(called, want) {
			t.Errorf("e2e-selfupdate.yml must contain %q", want)
		}
	}
	for _, bad := range []string{"secrets.", "pull_request_target", "self-hosted", "contents: write", "packages: write"} {
		if strings.Contains(called, bad) {
			t.Errorf("e2e-selfupdate.yml must not contain %q", bad)
		}
	}
	ci := readPackagingFile(t, filepath.Join("..", ".github", "workflows", "ci.yml"))
	if strings.Contains(ci, "pull_request_target") {
		t.Error("ci.yml must not use pull_request_target")
	}
	if !strings.Contains(ci, "  e2e-selfupdate:\n") {
		t.Error("ci.yml needs the always-present e2e-selfupdate summary job")
	}
}
