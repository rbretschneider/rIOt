//go:build e2e_selfupdate && (darwin || windows)

// Package selfupdate holds the end-to-end tests of AGENT-UPDATE-001. They run
// real riot-agent builds, the real riot-launcher and the real installer
// scripts against launchd or Task Scheduler on a GitHub Actions runner, with a
// stub server and a key pair made for the run. They refuse to run anywhere else
// (see test/e2e/guard).
package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/test/e2e/guard"
	"github.com/DesyncTheThird/rIOt/test/e2e/stubserver"
)

// keyMarker is written into the key file. No output of any script may contain it.
const keyMarker = "e2e-key-marker-7f3a9c1d"

const keyPkg = "github.com/DesyncTheThird/rIOt/internal/releasekey.PublicKeyBase64"

type layout struct {
	rootDir, programDir, launcher, agent, previous string
	launcherDir, logDir, config, idFile            string
	oldAgent, backupDir                            string
	dataDirs                                       []string
}

type world struct {
	repo, work string
	pubB64     string
	priv       ed25519.PrivateKey
	otherPriv  ed25519.PrivateKey
	stub       *stubserver.Server
	keyFile    string
	started    time.Time
	releases   map[string]release
}

var w *world

type release struct {
	Version string
	Dir     string
}

func TestMain(m *testing.M) {
	if err := guard.Check(os.Getenv, runtime.GOOS); err != nil {
		fmt.Println("SKIP:", err)
		os.Exit(0)
	}
	code, err := setup(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e setup failed:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func setup(m *testing.M) (int, error) {
	repo, err := findRepo()
	if err != nil {
		return 0, err
	}
	work, err := os.MkdirTemp("", "riot-e2e-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(work)
	pub, privB64, err := releasekey.GenerateKeyPair()
	if err != nil {
		return 0, err
	}
	if err := guard.CheckTestKey(pub, releasekey.PublicKeyBase64); err != nil {
		return 0, err
	}
	privBytes, _ := base64.StdEncoding.DecodeString(privB64)
	_, other, _ := ed25519.GenerateKey(nil)
	stub, err := stubserver.New()
	if err != nil {
		return 0, err
	}
	defer stub.Close()
	kf := filepath.Join(work, "key.txt")
	if err := os.WriteFile(kf, []byte(keyMarker+"\n"), 0o600); err != nil {
		return 0, err
	}
	w = &world{repo: repo, work: work, pubB64: pub, priv: ed25519.PrivateKey(privBytes), otherPriv: other,
		stub: stub, keyFile: kf, started: time.Now(), releases: map[string]release{}}
	fmt.Printf("e2e: %s %s, work folder %s, stub %s\n", runtime.GOOS, platformFacts(), work, stub.URL())
	return m.Run(), nil
}

func findRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		dir = filepath.Dir(dir)
	}
	return "", fmt.Errorf("go.mod not found above the test folder")
}

// ---------------------------------------------------------------- running things

// runCmd runs a program with a time limit and returns its combined output and
// exit code (-1 when it could not start or was stopped by the limit).
func runCmd(timeout time.Duration, dir, name string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if ee, ok := err.(*exec.ExitError); ok && ctx.Err() == nil {
		return string(out), ee.ExitCode()
	}
	return string(out) + "\n[" + err.Error() + "]", -1
}

func step(t *testing.T, format string, args ...interface{}) {
	t.Helper()
	t.Logf("[+%4ds] %s", int(time.Since(w.started).Seconds()), fmt.Sprintf(format, args...))
}

// waitFor polls until cond is true. Every wait has a limit.
func waitFor(t *testing.T, what string, limit time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(limit)
	nextNote := time.Now().Add(30 * time.Second)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			t.Errorf("gave up after %s waiting for: %s", limit, what)
			return false
		}
		if time.Now().After(nextNote) {
			step(t, "still waiting for: %s", what)
			nextNote = time.Now().Add(30 * time.Second)
		}
		time.Sleep(2 * time.Second)
	}
}

// must is waitFor that stops the scenario on a timeout.
func must(t *testing.T, what string, limit time.Duration, cond func() bool) {
	t.Helper()
	if !waitFor(t, what, limit, cond) {
		t.FailNow()
	}
}

// ---------------------------------------------------------------- state of the device

func readJSON(path string) map[string]interface{} {
	text, err := readRootFile(path)
	if err != nil {
		return nil
	}
	var m map[string]interface{}
	if json.Unmarshal([]byte(text), &m) != nil {
		return nil
	}
	return m
}

func launcherState() map[string]interface{} {
	return readJSON(filepath.Join(lay.launcherDir, "launcher.json"))
}

func str(m map[string]interface{}, path ...string) string {
	var cur interface{} = m
	for _, p := range path {
		mm, ok := cur.(map[string]interface{})
		if !ok {
			return ""
		}
		cur = mm[p]
	}
	s, _ := cur.(string)
	return s
}

func stateName() string  { return str(launcherState(), "state") }
func lastResult() string { return str(launcherState(), "last", "state") }
func failedVersion() string {
	return str(launcherState(), "failed", "version")
}

func agentPIDs() []int    { return procPIDs("riot-agent") }
func launcherPIDs() []int { return procPIDs("riot-launcher") }

// exactlyOneOfEach requires one launcher and one agent, and that the agent is
// the one the launcher started. A killed install script leaves its helper
// `riot-launcher wait` behind, which ends about a second after the agent is
// confirmed, so a short wait is allowed. Every other process is a failure.
func exactlyOneOfEach(t *testing.T) {
	t.Helper()
	one := func() bool { return len(launcherPIDs()) == 1 && len(agentPIDs()) == 1 }
	if !one() {
		step(t, "more or fewer than one launcher and one agent; processes now:\n%s", riotCommandLines())
		if !waitFor(t, "exactly one launcher and one agent", 30*time.Second, one) {
			t.Errorf("exactly one launcher and one agent must run; launcher=%v agent=%v\n%s", launcherPIDs(), agentPIDs(), riotCommandLines())
			return
		}
	}
	running, _ := launcherState()["running"].(map[string]interface{})
	if pid, _ := running["pid"].(float64); int(pid) != firstPID(agentPIDs()) {
		t.Errorf("the running agent %v is not the one the launcher started (%v)", agentPIDs(), running["pid"])
	}
}

func firstPID(pids []int) int {
	if len(pids) == 0 {
		return 0
	}
	return pids[0]
}

// runningVersion is the version in the newest heartbeat, when it is fresh.
func runningVersion() string {
	hb, ok := w.stub.LastHeartbeat()
	if !ok || time.Since(hb.At) > 45*time.Second {
		return ""
	}
	return hb.Version
}

func waitVersion(t *testing.T, version string, limit time.Duration) {
	t.Helper()
	must(t, "the agent to report version "+version, limit, func() bool { return runningVersion() == version })
}

func waitRegistered(t *testing.T, limit time.Duration) {
	t.Helper()
	must(t, "the agent to register", limit, func() bool { return len(w.stub.Registrations()) > 0 && runningVersion() != "" })
}

// restartAgent ends the agent process; its parent starts a new one.
func restartAgent(t *testing.T) {
	t.Helper()
	old := agentPIDs()
	if len(old) == 0 {
		t.Fatal("no agent process to restart")
	}
	killPID(old[0], false)
	must(t, "a new agent process", 120*time.Second, func() bool {
		now := agentPIDs()
		return len(now) == 1 && now[0] != old[0]
	})
}

// triggerCheck restarts the agent and waits for its first automatic check,
// which the agent makes 30 seconds after start.
func triggerCheck(t *testing.T) {
	t.Helper()
	before := w.stub.UpdateChecks()
	restartAgent(t)
	must(t, "an automatic update check", 150*time.Second, func() bool { return w.stub.UpdateChecks() > before })
}

func eventCount(kind string) int { return len(w.stub.EventsOfType(kind)) }

func fileSHA(t *testing.T, path string) string {
	t.Helper()
	text, err := readRootFile(path)
	if err != nil {
		return "absent"
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func oldAgentConfig() string {
	return fmt.Sprintf(`server:
  url: "%s"
  tls_verify: true
  api_key: "%s"

agent:
  poll_interval: 60
  heartbeat_interval: 5

collectors:
  enabled:
    - system
    - os_info

commands:
  allow_reboot: false
  allow_shutdown: false
  allow_patching: false

host_terminal:
  enabled: false

docker:
  enabled: "false"
`, w.stub.URL(), stubserver.APIKey)
}

// ---------------------------------------------------------------- failure dumps

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// dumpOnFailure prints logs and state files when the scenario failed.
func dumpOnFailure(t *testing.T) {
	if !t.Failed() {
		return
	}
	t.Logf("---- failure dump ----")
	for _, name := range []string{"launcher.log", "launcher.log.1", "agent.log", "agent.log.1"} {
		if text, err := readRootFile(filepath.Join(lay.logDir, name)); err == nil {
			t.Logf("%s (last 120 lines):\n%s", name, tail(text, 120))
		}
	}
	for _, name := range []string{"launcher.json", "pending.json", "status.json", "confirm.json", "uninstall.json", "uninstall-result.json"} {
		if text, err := readRootFile(filepath.Join(lay.launcherDir, name)); err == nil {
			t.Logf("%s:\n%s", name, text)
		}
	}
	t.Logf("processes: agent=%v launcher=%v entry active=%v", agentPIDs(), launcherPIDs(), entryActive())
	t.Logf("entry definition:\n%s", entryDefinition())
	t.Logf("tree:\n%s", snapshotTree(lay.rootDir, lay.launcherDir, lay.backupDir))
	for _, e := range w.stub.Events() {
		t.Logf("event %d %s: %s", e.Seq, e.Type, e.Message)
	}
	dumpExtra(t)
}

// ---------------------------------------------------------------- building releases

type spec struct {
	version   string
	agentMode string // "" builds the real agent; "crash" or "silent" builds the fixture
	badWait   string // non-empty builds the bad launcher fixture with this wait exit code
	badCheck  string // non-empty builds the bad launcher fixture whose full check (not --before-install) exits with this code
	signWith  ed25519.PrivateKey
	label     string
}

func goBuild(t *testing.T, out, pkg string, ldflags string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", out, pkg)
	cmd.Dir = w.repo
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if o, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, o)
	}
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// buildRelease makes a release folder like the real workflow does: agent and
// launcher with the test key, the installer script stamped, checksums.txt in
// the real order (new assets last) and a signature.
func buildRelease(t *testing.T, s spec) release {
	t.Helper()
	label := s.label
	if label == "" {
		label = s.version + "-" + s.agentMode + s.badWait + "c" + s.badCheck
	}
	if r, ok := w.releases[label]; ok {
		return r
	}
	step(t, "building release %s (agent mode %q)", label, s.agentMode)
	dir := filepath.Join(w.work, "rel-"+label)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("-X main.version=%s -X %s=%s", s.version, keyPkg, w.pubB64)
	agentName := "riot-agent-" + assetSuffix() + exeExt
	if s.agentMode == "" {
		goBuild(t, filepath.Join(dir, agentName), "./cmd/riot-agent", base)
	} else {
		goBuild(t, filepath.Join(dir, agentName), "./test/e2e/badagent", fmt.Sprintf("-X main.version=%s -X main.mode=%s", s.version, s.agentMode))
	}
	local := "riot-launcher-" + osNameForGo + "-" + runtime.GOARCH + exeExt
	if runtime.GOOS == "windows" {
		local = "riot-launcher-windows-amd64.exe"
	}
	if s.badWait != "" || s.badCheck != "" {
		goBuild(t, filepath.Join(dir, local), "./test/e2e/badlauncher", fmt.Sprintf("-X main.version=%s -X main.waitExit=%s -X main.checkExit=%s", s.version, s.badWait, s.badCheck))
	} else {
		goBuild(t, filepath.Join(dir, local), "./cmd/riot-launcher", base)
	}
	// The launchers of the other architectures are only placeholders: the
	// stamp needs a file to hash, and this runner never runs them.
	for _, name := range []string{"riot-launcher-darwin-amd64", "riot-launcher-darwin-arm64", "riot-launcher-windows-amd64.exe"} {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			if err := os.WriteFile(p, []byte("placeholder "+name), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(w.repo, "scripts", scriptName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, scriptName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := filepath.ToSlash(filepath.Join(w.repo, "scripts", "stamp-installers.sh"))
	out, code := runCmd(2*time.Minute, "", bashPath(), stamp, filepath.ToSlash(dir), s.version)
	if code != 0 {
		t.Fatalf("stamp-installers.sh: exit %d\n%s", code, out)
	}
	var sums strings.Builder
	for _, name := range []string{agentName, "riot-launcher-darwin-amd64", "riot-launcher-darwin-arm64", "riot-launcher-windows-amd64.exe", scriptName} {
		fmt.Fprintf(&sums, "%s  %s\n", sha256File(t, filepath.Join(dir, name)), name)
	}
	list := []byte(sums.String())
	key := s.signWith
	if key == nil {
		key = w.priv
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt"), list, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt.sig"), []byte(releasekey.SignChecksums(key, list)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := release{Version: s.version, Dir: dir}
	w.releases[label] = r
	w.stub.Publish(s.version, dir)
	return r
}

func bashPath() string {
	if runtime.GOOS == "windows" {
		return `C:\Program Files\Git\bin\bash.exe`
	}
	return "/bin/bash"
}

// copyRelease copies a release folder so one file can be changed.
func copyRelease(t *testing.T, r release, name string) release {
	t.Helper()
	dst := filepath.Join(w.work, "copy-"+name)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(r.Dir)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(r.Dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return release{Version: r.Version, Dir: dst}
}

// flipByte changes one byte of a file in place.
func flipByte(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// ---------------------------------------------------------------- scripts

type scriptResult struct {
	out  string
	code int
}

// installArgs are the parameters of a normal run against the stub.
func installArgs(r release, extra ...string) []string {
	args := []string{"--asset-dir", r.Dir, "--server", w.stub.URL(), "--key-file", w.keyFile}
	if runtime.GOOS == "windows" {
		args = []string{"-AssetDir", r.Dir, "-Server", w.stub.URL(), "-KeyFile", w.keyFile}
	}
	return append(args, extra...)
}

func runInstall(t *testing.T, r release, args []string) scriptResult {
	t.Helper()
	script := filepath.Join(r.Dir, scriptName)
	name, argv := scriptCommand(script, args)
	step(t, "running %s %s", scriptName, r.Version)
	out, code := runCmd(14*time.Minute, r.Dir, name, argv...)
	step(t, "script exit %d", code)
	t.Logf("script output:\n%s", tail(out, 80))
	if strings.Contains(out, keyMarker) {
		t.Errorf("NFR-002: the script output contains the key")
	}
	return scriptResult{out, code}
}

// startInstall starts a script and returns before it ends; kill ends it.
func startInstall(t *testing.T, r release, args []string) *exec.Cmd {
	t.Helper()
	name, argv := scriptCommand(filepath.Join(r.Dir, scriptName), args)
	cmd := exec.Command(name, argv...)
	cmd.Dir = r.Dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func sortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// runCmdEnv is runCmd with extra environment entries (NAME=value).
func runCmdEnv(timeout time.Duration, dir string, env []string, name string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if ee, ok := err.(*exec.ExitError); ok && ctx.Err() == nil {
		return string(out), ee.ExitCode()
	}
	return string(out) + "\n[" + err.Error() + "]", -1
}

// runInstallEnv runs the script with extra environment entries.
func runInstallEnv(t *testing.T, r release, args, env []string) scriptResult {
	t.Helper()
	name, argv, cmdEnv := scriptCommandEnv(filepath.Join(r.Dir, scriptName), args, env)
	step(t, "running %s %s with %v", scriptName, r.Version, envNames(env))
	out, code := runCmdEnv(14*time.Minute, r.Dir, cmdEnv, name, argv...)
	step(t, "script exit %d", code)
	t.Logf("script output:\n%s", tail(out, 60))
	if strings.Contains(out, keyMarker) {
		t.Errorf("NFR-002: the script output contains the key")
	}
	return scriptResult{out, code}
}

func envNames(env []string) []string {
	var names []string
	for _, e := range env {
		names = append(names, strings.SplitN(e, "=", 2)[0])
	}
	return names
}
