package launcher

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
	"github.com/DesyncTheThird/rIOt/internal/trustpath"
)

// ---- genuine executables with an embedded version, built once per version ----

var (
	buildMu    sync.Mutex
	buildCache = map[string][]byte{}
)

// agentBytes returns a real executable of the host system whose recorded
// -ldflags carry main.version=version ("" builds without any ldflags).
func agentBytes(t testing.TB, version string) []byte {
	t.Helper()
	buildMu.Lock()
	defer buildMu.Unlock()
	if b, ok := buildCache[version]; ok {
		return b
	}
	out := filepath.Join(os.TempDir(), "riot-launcher-fixture-"+hex.EncodeToString([]byte(version))+"-"+launchproto.NewID()+".bin")
	args := []string{"build", "-o", out}
	if version != "" {
		args = append(args, "-ldflags", "-X main.version="+version)
	}
	args = append(args, "./testdata/fixture")
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the fixture failed: %v\n%s", err, msg)
	}
	defer os.Remove(out)
	b, err := os.ReadFile(out)
	require.NoError(t, err)
	buildCache[version] = b
	return b
}

// ---- fake clock and processes ----

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type fakeProc struct {
	pid   int
	code  int
	done  bool
	stops int
}

func (p *fakeProc) PID() int            { return p.pid }
func (p *fakeProc) Exited() (int, bool) { return p.code, p.done }
func (p *fakeProc) Stop()               { p.stops++; p.done = true }
func (p *fakeProc) exit(code int)       { p.code, p.done = code, true }

// ---- harness ----

type harness struct {
	t       *testing.T
	root    string
	layout  launchproto.Layout
	cfg     Config
	clock   *fakeClock
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
	eng     *Engine
	procs   []*fakeProc
	specs   []ProcSpec
	nextPID int

	trustErr    error
	startErr    error
	entryErr    error
	removed     int
	exitCode    int
	exited      bool
	onStart     func(h *harness, spec ProcSpec, p *fakeProc)
	pubOverride ed25519.PublicKey
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	h := &harness{t: t, root: root, nextPID: 100, exitCode: -1,
		clock: &fakeClock{now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)}}
	h.layout = launchproto.LayoutIn(runtime.GOOS, root)
	pubB, privB, err := releasekey.GenerateKeyPair()
	require.NoError(t, err)
	pubRaw, _ := base64.StdEncoding.DecodeString(pubB)
	privRaw, _ := base64.StdEncoding.DecodeString(privB)
	h.pub, h.priv = ed25519.PublicKey(pubRaw), ed25519.PrivateKey(privRaw)
	for _, d := range []string{h.layout.ProgramDir, h.layout.LauncherDir, h.layout.LogDir, filepath.Dir(h.layout.OldAgentPath)} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}
	h.cfg = ProductionConfig(h.layout, "9.0.0")
	h.cfg.RenameWait = 0
	h.newEngine()
	return h
}

func (h *harness) deps() Deps {
	return Deps{
		Clock: h.clock,
		Start: func(spec ProcSpec) (Process, error) {
			if h.startErr != nil {
				return nil, h.startErr
			}
			h.nextPID++
			p := &fakeProc{pid: h.nextPID}
			h.procs = append(h.procs, p)
			h.specs = append(h.specs, spec)
			if h.onStart != nil {
				h.onStart(h, spec, p)
			}
			return p, nil
		},
		PublicKey: func() (ed25519.PublicKey, error) {
			if h.pubOverride != nil {
				return h.pubOverride, nil
			}
			return h.pub, nil
		},
		Trust:       func(trustpath.Options) error { return h.trustErr },
		TrustFile:   func(string) error { return h.trustErr },
		Sleep:       func(d time.Duration) { h.clock.Advance(d) },
		RemoveEntry: func() error { h.removed++; return h.entryErr },
		Bootout:     func() error { return nil },
		Exit:        func(c int) { h.exited, h.exitCode = true, c },
		Log:         slog.New(slog.NewTextHandler(discard{}, nil)),
	}
}

// newEngine builds a fresh engine on the same folders: the launcher process
// started again.
func (h *harness) newEngine() *Engine {
	h.eng = NewEngine(h.cfg, h.deps())
	return h.eng
}

func (h *harness) writeCurrent(version string) string {
	b := agentBytes(h.t, version)
	require.NoError(h.t, os.WriteFile(h.layout.AgentPath, b, 0o755))
	return sha(b)
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// release describes one staged release.
type release struct {
	version string
	origin  string
	// tweak changes the staged files after signing.
	signKey  ed25519.PrivateKey
	noSig    bool
	noList   bool
	asset    string
	changeBy bool
}

// stage writes the three staged files and then pending.json (the agent's order).
func (h *harness) stage(r release) launchproto.Pending {
	t := h.t
	t.Helper()
	bin := agentBytes(t, r.version)
	asset := r.asset
	if asset == "" {
		asset = AssetName(h.cfg.GOOS, h.cfg.GOARCH)
	}
	list := []byte(sha(bin) + "  " + asset + "\n" + strings.Repeat("0", 64) + "  riot-launcher-x\n")
	key := h.priv
	if r.signKey != nil {
		key = r.signKey
	}
	sig := releasekey.SignChecksums(key, list)
	staged := bin
	if r.changeBy {
		staged = append([]byte(nil), bin...)
		staged[len(staged)/2] ^= 0xff
	}
	require.NoError(t, os.MkdirAll(h.layout.StagedDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(h.layout.StagedDir, filepath.Base(h.layout.AgentPath)), staged, 0o600))
	if !r.noList {
		require.NoError(t, os.WriteFile(filepath.Join(h.layout.StagedDir, launchproto.FileChecksums), list, 0o600))
	}
	if !r.noSig {
		require.NoError(t, os.WriteFile(filepath.Join(h.layout.StagedDir, launchproto.FileSignature), []byte(sig), 0o600))
	}
	origin := r.origin
	if origin == "" {
		origin = launchproto.OriginAuto
	}
	p := launchproto.Pending{Version: 1, ID: launchproto.NewID(), Origin: origin, TargetVersion: r.version,
		FromVersion: "1.0.0", SHA256: sha(bin), ConfirmSeconds: 300, RequestedAt: h.clock.now}
	require.NoError(t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FilePending), p))
	return p
}

func (h *harness) state() launchproto.State {
	var st launchproto.State
	require.NoError(h.t, launchproto.ReadJSON(h.layout.StatePath(launchproto.FileLauncher), &st))
	return st
}

func (h *harness) status() (state, msg string) {
	var s struct {
		Version   int       `json:"version"`
		State     string    `json:"state"`
		SHA256    string    `json:"sha256"`
		Message   string    `json:"message,omitempty"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	if err := launchproto.ReadJSON(h.layout.StatePath(launchproto.FileStatus), &s); err != nil {
		return "", ""
	}
	return s.State, s.Message
}

func (h *harness) tick() {
	h.t.Helper()
	require.NoError(h.t, h.eng.Tick())
}

// tickFor ticks once a second for d.
func (h *harness) tickFor(d time.Duration) {
	h.t.Helper()
	for end := h.clock.now.Add(d); h.clock.now.Before(end); {
		h.clock.Advance(time.Second)
		h.tick()
	}
}

func (h *harness) lastProc() *fakeProc { return h.procs[len(h.procs)-1] }

// confirm writes confirm.json for the newest start, as the agent does.
func (h *harness) confirm(version string) {
	spec := h.specs[len(h.specs)-1]
	writeConfirm(h.t, h.layout, envValue(spec.Env, launchproto.EnvLaunchID), h.lastProc().pid, version)
}

func writeConfirm(t *testing.T, l launchproto.Layout, launchID string, pid int, version string) {
	t.Helper()
	require.NoError(t, launchproto.WriteJSON(l.StatePath(launchproto.FileConfirm), launchproto.Confirm{
		Version: 1, LaunchID: launchID, PID: pid, AgentVersion: version, ConfirmedAt: time.Now().UTC()}))
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// startOld recovers, starts the idle agent and returns its process.
func (h *harness) startOld() *fakeProc {
	require.NoError(h.t, h.eng.Recover())
	h.tick()
	require.NotEmpty(h.t, h.procs, "the idle agent must be started")
	return h.lastProc()
}

// driveGood runs ticks until the update ends; every started process confirms
// its own embedded version (a good agent).
func (h *harness) autoConfirmStarts() {
	h.onStart = func(h *harness, spec ProcSpec, p *fakeProc) {
		b, err := os.ReadFile(spec.Path)
		if err != nil {
			return
		}
		v, err := EmbeddedVersion(b)
		if err != nil {
			return
		}
		writeConfirm(h.t, h.layout, envValue(spec.Env, launchproto.EnvLaunchID), p.pid, v)
	}
}

func (h *harness) listDir(dir string) []string {
	es, err := os.ReadDir(dir)
	require.NoError(h.t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// crashNew makes every start of the new version exit with code 1 at once.
func (h *harness) crashNew() {
	h.onStart = func(h *harness, spec ProcSpec, p *fakeProc) {
		if b, err := os.ReadFile(spec.Path); err == nil {
			if v, _ := EmbeddedVersion(b); v == newV {
				p.exit(1)
			}
		}
	}
}
