package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/releasekey"
)

// mgdHarness is an agent under a fake launcher, with a stub update server. It
// touches only its own temp folder and starts no process.
type mgdHarness struct {
	t      *testing.T
	a      *Agent
	srv    *httptest.Server
	layout launchproto.Layout
	pub    ed25519.PublicKey
	priv   ed25519.PrivateKey
	other  ed25519.PrivateKey

	mu       sync.Mutex
	events   []models.AgentEvent
	checks   int
	latest   string
	binary   []byte // what the download serves
	listFor  []byte // what the signed list claims
	noSig    bool
	noList   bool
	badKey   bool
	asset    string
	hugeBody bool

	// answer is what the fake launcher writes when it sees pending.json.
	answer   func(p launchproto.Pending) *maintenance.UpdateStatus
	restarts chan struct{}
}

func newMgdHarness(t *testing.T) *mgdHarness {
	t.Helper()
	h := &mgdHarness{t: t, latest: "2.0.0", binary: []byte("new agent bytes"), restarts: make(chan struct{}, 8)}
	root := t.TempDir()
	h.layout = launchproto.LayoutIn(runtime.GOOS, root)
	require.NoError(t, os.MkdirAll(h.layout.LauncherDir, 0o700))
	require.NoError(t, os.MkdirAll(h.layout.ProgramDir, 0o700))
	pubB, privB, err := releasekey.GenerateKeyPair()
	require.NoError(t, err)
	pubRaw, _ := base64.StdEncoding.DecodeString(pubB)
	privRaw, _ := base64.StdEncoding.DecodeString(privB)
	h.pub, h.priv = ed25519.PublicKey(pubRaw), ed25519.PrivateKey(privRaw)
	_, o, _ := ed25519.GenerateKey(nil)
	h.other = o
	h.asset = releaseAssetName(platformSuffix(""))
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	h.listFor = nil

	cfg := &Config{}
	cfg.Agent.DeviceID = "device-1"
	h.a = &Agent{config: cfg, version: "1.0.0", configPath: filepath.Join(root, "agent.yaml")}
	h.a.client = NewHTTPClient(h.srv.URL, "key")
	h.a.inflight = newInflightStore(filepath.Join(root, "inflight.json"), osStateFS{})
	h.a.su.launcher = &launcherMode{managed: true, selfUpdate: true, layout: h.layout,
		launchID: launchproto.NewID(), version: "1.0.0"}
	h.a.su.publicKey = func() (ed25519.PublicKey, error) { return h.pub, nil }
	h.a.updateStatusReader = func() (maintenance.UpdateStatus, error) { return readLauncherStatus(h.layout) }
	h.a.updateDigestReader = func() (string, error) { return sum(h.binary), nil }
	h.a.pause = func(ctx context.Context, d time.Duration) bool {
		h.launcherStep()
		return ctx.Err() == nil
	}
	h.a.restartHook = func() { h.restarts <- struct{}{} }
	h.answer = func(p launchproto.Pending) *maintenance.UpdateStatus {
		return &maintenance.UpdateStatus{Version: 1, State: "accepted", SHA256: p.SHA256, UpdatedAt: p.RequestedAt}
	}
	return h
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func (h *mgdHarness) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/v1/update/check":
		h.mu.Lock()
		h.checks++
		h.mu.Unlock()
		resp := UpdateCheckResponse{CurrentVersion: "1.0.0", LatestVersion: h.latest, UpdateAvail: true,
			Assets: map[string]string{platformSuffix(""): h.srv.URL + "/dl/agent"}}
		if !h.noList {
			resp.ChecksumURL = h.srv.URL + "/dl/sums"
		}
		if !h.noSig {
			resp.SignatureURL = h.srv.URL + "/dl/sig"
		}
		_ = json.NewEncoder(w).Encode(resp)
	case r.URL.Path == "/dl/agent":
		if h.hugeBody {
			w.Header().Set("Content-Length", "99999999999")
			return
		}
		_, _ = w.Write(h.binary)
	case r.URL.Path == "/dl/sums":
		_, _ = w.Write(h.list())
	case r.URL.Path == "/dl/sig":
		key := h.priv
		if h.badKey {
			key = h.other
		}
		_, _ = w.Write([]byte(releasekey.SignChecksums(key, h.list())))
	case r.Method == http.MethodPost:
		var e models.AgentEvent
		if json.NewDecoder(r.Body).Decode(&e) == nil && e.Type != "" {
			h.mu.Lock()
			h.events = append(h.events, e)
			h.mu.Unlock()
		}
		_, _ = w.Write([]byte("{}"))
	default:
		http.NotFound(w, r)
	}
}

func (h *mgdHarness) list() []byte {
	if h.listFor != nil {
		return h.listFor
	}
	return []byte(sum(h.binary) + "  " + h.asset + "\n")
}

// launcherStep is the fake launcher: it answers a request it finds.
func (h *mgdHarness) launcherStep() {
	var p launchproto.Pending
	if launchproto.ReadJSON(h.layout.StatePath(launchproto.FilePending), &p) != nil || h.answer == nil {
		return
	}
	if s := h.answer(p); s != nil {
		if s.UpdatedAt.Before(p.RequestedAt) {
			s.UpdatedAt = p.RequestedAt
		}
		require.NoError(h.t, launchproto.WriteJSON(h.layout.StatePath(launchproto.FileStatus), s))
	}
}

func (h *mgdHarness) failedEvents() []models.AgentEvent {
	h.a.cmdWG.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []models.AgentEvent
	for _, e := range h.events {
		if e.Type == models.EventAgentUpdateFailed {
			out = append(out, e)
		}
	}
	return out
}

func (h *mgdHarness) eventTypes() []models.EventType {
	h.a.cmdWG.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []models.EventType
	for _, e := range h.events {
		out = append(out, e.Type)
	}
	return out
}

func (h *mgdHarness) checksCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.checks
}

func (h *mgdHarness) runCheck() (restarted bool) {
	h.t.Helper()
	h.a.runUpdateCheck(context.Background(), nil, func() { h.restarts <- struct{}{} })
	select {
	case <-h.restarts:
		return true
	default:
		return false
	}
}

func (h *mgdHarness) pendingExists() bool {
	_, err := os.Lstat(h.layout.StatePath(launchproto.FilePending))
	return err == nil
}

func hasAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

func errNoSpace() error { return syscall.ENOSPC }
