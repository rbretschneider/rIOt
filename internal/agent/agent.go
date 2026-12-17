package agent

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/agent/collectors"
	"github.com/DesyncTheThird/rIOt/internal/launchproto"
	"github.com/DesyncTheThird/rIOt/internal/logbudget"
	"github.com/DesyncTheThird/rIOt/internal/maintenance"
	"github.com/DesyncTheThird/rIOt/internal/models"
)

type Agent struct {
	removalFactory func() (dockerRemovalAPI, error)
	dockerEvents   dockerEventBus
	stacks         agentStackRegistry

	config     *Config
	configPath string
	version    string
	registry   *collectors.Registry
	buffer     *Buffer
	client     *HTTPClient
	wsClient   *agentWSClient
	logErrors  atomic.Int64

	// holdMgr enforces OS-level reboot-class package holds (PATCH-GATE).
	// Shared with the updates collector via Registry.SetHoldManager.
	holdMgr *collectors.HoldManager

	// runner overrides external command execution in tests; nil = real exec.
	runner            collectors.CommandRunner
	maintenanceClient *maintenanceClient
	// extra caches the root-side facts extra-updater readiness is computed from
	// (EXTRA-UPD-001); its zero value is ready to use.
	extra              extraState
	updateStatusReader func() (maintenance.UpdateStatus, error)
	updateDigestReader func() (string, error)
	// rebootDelay is the pause between sending an os_update result and the
	// post-run auto-reboot; zero means the 2s default (test override).
	rebootDelay      time.Duration
	rebootIntentPath string
	rebootIntentMu   sync.Mutex

	// PATCH-FLOW-001 test seams. rebootRequiredCheck nil = the shared FR-002
	// evaluator; rebootReportWait zero = defaultRebootReportWait.
	rebootRequiredCheck func(ctx context.Context, packageManager string) bool
	rebootReportWait    time.Duration

	// REBOOT-DPKG-001 / SHUTDOWN-DPKG-001: dpkgLockProbe is the test seam for the
	// dpkg lock check (nil = the real /proc based probe). powerPermitSeq mints the
	// single-use permits awaitPowerClearance hands to execReboot and execShutdown;
	// powerPermitLive holds the one permit that has not been used yet (0 = none).
	dpkgLockProbe   func() dpkgLockStatus
	powerPermitSeq  atomic.Uint64
	powerPermitLive atomic.Uint64
	// poweroffRunning is true while a poweroff child is alive: at most one per
	// agent, so a hung poweroff command cannot pile up children (SHUTDOWN-DPKG-001
	// AD-009).
	poweroffRunning atomic.Bool

	// telemetryNow signals the telemetry loop to send immediately
	// (e.g. after a docker update so the dashboard reflects new state).
	telemetryNow chan struct{}

	// CMD-LIFECYCLE-001 command system (command_lifecycle.go). Built by
	// setupCommandSystem before any loop starts.
	clk      clock
	tr       cmdTransport
	out      *outbox
	seen     *seenStore
	inflight *inflightStore
	locks    *targetLocks
	notify   *notifier
	// cmdCtx is the context commands run under; it outlives the loops' context
	// so commands can finish inside the shutdown grace period.
	cmdCtx    context.Context
	cmdCancel context.CancelFunc
	// cmdWG counts executing commands; shuttingDown is set on SIGTERM and makes
	// submitCommand refuse new work (SEC C-4d).
	cmdWG        sync.WaitGroup
	shuttingDown atomic.Bool
	// executor overrides executeAction in tests; nil = real execution.
	executor func(cr *cmdRun) commandExecResult

	// EXPECT-007 (update_events.go). updateRetry is the retry policy of the
	// agent_update_* events; nil means one attempt (the pre-EXPECT-007
	// behaviour), and Run sets defaultUpdateEventRetry(). updateEventSink sends
	// one attempt; nil means the HTTP client. updateEventSlots holds one
	// retrying sender per event type and updateEventSingles one single-shot
	// sender per type, so a process has at most six sender goroutines (AD-010).
	updateRetry        *updateEventRetry
	updateEventSink    func(ctx context.Context, evt *models.AgentEvent) error
	updateEventSlots   [updateEventTypes]atomic.Bool
	updateEventSingles [updateEventTypes]atomic.Bool
	// updateApply replaces performUpdate in handleTriggerUpdate and restartHook
	// replaces restartSelf after a command-path update; both nil in production.
	updateApply updateFunc
	restartHook func()

	// Test seams for the Docker paths; nil = the real Docker client, a real
	// child process, a real wait and the collector's freshness cache.
	dockerFactory func() (dockerAPI, error)
	procFactory   func(name string, env []string, args ...string) limitedProcess
	pause         func(ctx context.Context, d time.Duration) bool
	freshness     freshnessInvalidator

	// AUTOUPD-HARDEN-001 test seams for the compose trust check: nil/empty means
	// the real filesystem and runtime.GOOS.
	trustFS       trustFS
	trustPlatform string

	// Identity persistence seams (GROWTH-001 AD-018); zero values mean the real
	// file system and the default ID path.
	fsys   stateFS
	idPath string
	// fatalCh carries an unrecoverable identity error from a background loop to
	// Run, which exits non-zero.
	fatalCh chan error

	// Disk I/O tracking for delta computation between heartbeats.
	// owned by heartbeatLoop only — no concurrent access
	prevDiskIO     map[string]diskIOSnapshot
	prevDiskIOTime time.Time

	// Network I/O tracking for delta computation between heartbeats.
	// owned by heartbeatLoop only — no concurrent access
	prevNetCounters     map[string]netIOSnapshot
	prevNetCountersTime time.Time

	// su is the AGENT-UPDATE-001 state (launcher_mode.go); its launcher is nil on
	// Linux and in every process that did not run initLauncherMode.
	su selfUpdateState
}

type diskIOSnapshot struct {
	ReadBytes  uint64
	WriteBytes uint64
	IoTime     uint64 // milliseconds spent doing I/O
}

type netIOSnapshot struct {
	BytesRecv uint64
	BytesSent uint64
}

func New(configPath, version string) (*Agent, error) {
	cfg, err := LoadConfig(configPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	registry := collectors.NewRegistry()
	checkUpdates := cfg.Docker.CheckUpdates == nil || *cfg.Docker.CheckUpdates
	registry.RegisterDefaultsWithDocker(collectors.DockerOptions{
		CollectStats:         cfg.Docker.CollectStats,
		ContainerLogMaxLines: cfg.Limits().ContainerLogMaxLines, ContainerLogMaxBytes: cfg.Limits().ContainerLogMaxBytes,
		SocketPath:   cfg.Docker.SocketPath,
		CheckUpdates: checkUpdates,
		CachePath:    FreshnessCachePath(),
	})
	if cfg.Collector.SMARTInterval > 0 {
		registry.SetSMARTInterval(time.Duration(cfg.Collector.SMARTInterval) * time.Second)
	}
	limits := cfg.Limits()
	registry.SetContainerLogLimits(limits.ContainerLogMaxLines, limits.ContainerLogMaxBytes, limits.ContainerLogMaxLineBytes)
	registry.SetJournalLimits(limits.JournalMaxEntries, limits.JournalMaxLineBytes)

	// Reboot-class hold enforcement (PATCH-GATE AD-003): one HoldManager
	// shared by the updates collector (per-cycle reconcile + telemetry) and
	// the os_update command path (release/re-apply around a run).
	holdMgr := collectors.NewHoldManager(cfg.Commands.HoldRebootClass, HoldStatePath(), DNFHoldsStagedPath())
	registry.SetHoldManager(holdMgr)

	a := &Agent{
		config:       cfg,
		configPath:   configPath,
		version:      version,
		registry:     registry,
		holdMgr:      holdMgr,
		telemetryNow: make(chan struct{}, 1),
	}
	holdMgr.SetMaintenanceGuard(a.holdMaintenanceBusy)
	return a, nil
}

func (a *Agent) Run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logger := slog.New(logbudget.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}), 1000))
	slog.SetDefault(logger)
	a.initLauncherMode(runtime.GOOS, os.Getenv, launchproto.DefaultLayout)
	a.startStdinWatch()

	// Auto-detect HTTP→HTTPS upgrade: if server is running TLS but config has http://,
	// upgrade the URL automatically so TOFU and registration work.
	if strings.HasPrefix(a.config.Server.URL, "http://") {
		if a.detectHTTPS() {
			a.config.Server.URL = "https://" + strings.TrimPrefix(a.config.Server.URL, "http://")
			slog.Info("server is running HTTPS, upgraded URL", "url", a.config.Server.URL)
			if err := a.config.Save(a.configPath); err != nil {
				slog.Warn("failed to save upgraded URL to config", "error", err)
			}
		}
	}

	// TOFU: pin server cert on first HTTPS connection (must happen before enrollment)
	if strings.HasPrefix(a.config.Server.URL, "https://") {
		if err := a.trustServerCert(); err != nil {
			slog.Warn("TOFU cert pinning failed, continuing with current TLS settings", "error", err)
		}
	}

	// mTLS enrollment: if no client cert exists but a bootstrap key is set, enroll now
	// (runs after TOFU so the enrollment request trusts the server's certificate)
	if a.config.Server.ClientCert == "" && a.config.Server.BootstrapKey != "" {
		if err := a.enroll(); err != nil {
			return fmt.Errorf("mTLS enrollment failed: %w", err)
		}
	}

	// mTLS renewal: if client cert exists and is expiring within 30 days, renew
	if a.config.Server.ClientCert != "" {
		if err := a.renewCertIfNeeded(); err != nil {
			slog.Warn("certificate renewal failed, continuing with current cert", "error", err)
		}
	}

	// Initialize HTTP client
	if a.config.Server.ClientCert != "" || a.config.Server.CACertFile != "" || !a.config.Server.TLSVerify {
		a.client = NewHTTPClientWithTLS(a.config.Server)
	} else {
		a.client = NewHTTPClient(a.config.Server.URL, a.config.Server.APIKey)
	}

	// Remove staged self-update files an interrupted update left behind
	// (GROWTH-001 AD-020).
	sweepStaleStaging(a.newUpdatePipeline().paths, time.Now(), staleStagingAge)

	// Initialize offline buffer
	buf, err := NewBufferWithLimit(BufferPath(), a.config.Limits().BufferMaxBytes())
	if err != nil {
		slog.Warn("failed to init offline buffer, continuing without", "error", err)
	} else {
		a.buffer = buf
		defer a.buffer.Close()
	}

	// Register with server. An identity that cannot be written is fatal: the
	// agent must not run under an ID it would forget on restart (FR-057).
	a.fatalCh = make(chan error, 1)
	if err := a.register(ctx); err != nil {
		if errors.Is(err, errIdentityNotPersistable) {
			return a.exitUnpersistableIdentity(ctx, err)
		}
		slog.Error("registration failed, will retry", "error", err)
	}

	// Filter collectors by config
	a.registry.FilterEnabled(a.config.Collector.Enabled)

	// Configure nginx access log path if webservers collector is enabled and path is set.
	if a.config.Collector.Webservers.Nginx.AccessLog != "" {
		a.registry.SetNginxAccessLog(a.config.Collector.Webservers.Nginx.AccessLog)
	}

	// SEC-002 deferred: emit a startup log line so operators can correlate
	// agent restart windows against the first-push-zero blind window (AD-001,
	// FR-005). This line is informational only; it does not change behavior.
	slog.Info("auth failure detector initialized", "note", "first interval reports zero regardless of journal backfill")

	// Construct every component before any loop starts so no loop reads a
	// field that Run is still assigning (a.wsClient raced heartbeatLoop).
	a.wsClient = newAgentWSClient(a)
	a.cmdCtx, a.cmdCancel = context.WithCancel(context.Background())
	defer a.cmdCancel()
	a.setupCommandSystem(a.cmdCtx, a.defaultCommandDeps())
	// EXPECT-007 AD-010: production retries update events within a fixed bound.
	// An Agent built without Run keeps a nil policy, which is one attempt.
	a.updateRetry = defaultUpdateEventRetry()
	a.reserveMaintenanceHost(ctx)

	// Report commands that were executing when the agent last stopped, before
	// any loop can accept new work (FR-019, SEC C-4).
	a.recoverInterruptedCommands(ctx)
	a.recoverAutomaticSignedHandoff()

	// Reconciliation starts only after host reservations and command locks
	// exist, so it cannot race an independently running maintenance worker.
	if runtime.GOOS == "linux" && a.holdMgr != nil {
		go func() {
			reconcileCtx, reconcileCancel := context.WithTimeout(ctx, 2*time.Minute)
			defer reconcileCancel()
			a.holdMgr.ReconcileStartup(reconcileCtx)
		}()
	}

	// Start loops
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.out.Run(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.heartbeatLoop(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.telemetryLoop(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.updateCheckLoop(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		a.reregisterLoop(ctx)
	}()

	// Start Docker event watcher if Docker is available
	if shouldEnableDocker(a.config.Docker) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slog.Info("starting Docker event watcher")
			a.dockerEventLoop(ctx)
		}()
	}

	// Always start agent WebSocket client (for commands + terminal relay)
	wg.Add(1)
	go func() {
		defer wg.Done()
		slog.Info("starting agent WebSocket client")
		a.wsClient.run(ctx)
	}()

	// Start dead man's switch if configured
	if a.config.DeadMan.Enabled && a.config.DeadMan.URL != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slog.Info("starting dead man's switch", "url", a.config.DeadMan.URL)
			a.deadManLoop(ctx)
		}()
	}

	// Graceful shutdown
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	var fatal error
	select {
	case <-a.stdinEnded():
		slog.Info("the launcher closed its pipe; stopping")
	case <-done:
	case fatal = <-a.fatalCh:
	}
	slog.Info("shutting down agent")
	a.shuttingDown.Store(true)
	cancel()
	a.waitForCommands(models.AgentShutdownGrace)
	wg.Wait()
	slog.Info("agent stopped")
	if fatal != nil {
		return a.exitUnpersistableIdentity(context.Background(), fatal)
	}
	return nil
}

// exitUnpersistableIdentity logs the path and the error, waits identityExitDelay
// so a restart loop cannot spin, and returns err so the process exits non-zero.
func (a *Agent) exitUnpersistableIdentity(ctx context.Context, err error) error {
	var pe *identityPersistError
	if errors.As(err, &pe) {
		slog.Error("cannot persist the device identity; exiting", "path", pe.Path, "error", pe.Err)
	} else {
		slog.Error("cannot persist the device identity; exiting", "error", err)
	}
	a.pauseFor(ctx, identityExitDelay)
	return err
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	interval := time.Duration(a.config.Agent.HeartbeatInterval) * time.Second
	if interval == 0 {
		interval = 15 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Send first heartbeat immediately
	a.sendHeartbeat(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.sendHeartbeat(ctx)
		}
	}
}

func (a *Agent) telemetryLoop(ctx context.Context) {
	interval := time.Duration(a.config.Agent.PollInterval) * time.Second
	if interval == 0 {
		interval = 60 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Send first telemetry immediately
	a.sendTelemetry(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.sendTelemetry(ctx)
		case <-a.telemetryNow:
			a.sendTelemetry(ctx)
			ticker.Reset(interval) // reset ticker so we don't double-send
		}
	}
}

// reregisterLoop refreshes the hardware profile on the server once a day.
// Hardware (CPU, RAM, board) only changes across boots, so the agent restart
// path already covers most cases — this catches long-running agents whose
// host hardware was changed without restarting the service.
func (a *Agent) reregisterLoop(ctx context.Context) {
	const interval = 24 * time.Hour
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if a.reregister(ctx) {
				return
			}
		}
	}
}

// reregister is one periodic registration. It reports true when the error is
// fatal and has been handed to Run: only an ID mismatch that cannot be saved
// fails hard (GROWTH-001 AD-018). Any other failure is just logged.
func (a *Agent) reregister(ctx context.Context) (fatal bool) {
	err := a.register(ctx)
	if err == nil {
		return false
	}
	if errors.Is(err, errIdentityNotPersistable) {
		select {
		case a.fatalCh <- err:
		default:
		}
		return true
	}
	slog.Warn("periodic re-registration failed", "error", err)
	return false
}

// detectHTTPS probes the server with a plain HTTP request. If it gets back the
// "Client sent an HTTP request to an HTTPS server" error, the server is running
// TLS and we should upgrade our URL.
func (a *Agent) detectHTTPS() bool {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(a.config.Server.URL + "/health")
	if err != nil {
		// Connection error could also indicate HTTPS — check the error string
		if strings.Contains(err.Error(), "HTTP request to an HTTPS server") ||
			strings.Contains(err.Error(), "tls:") ||
			strings.Contains(err.Error(), "first record does not look like a TLS handshake") {
			return true
		}
		return false
	}
	defer resp.Body.Close()
	// 400 with the specific "Client sent an HTTP request to an HTTPS server" body
	if resp.StatusCode == http.StatusBadRequest {
		body := make([]byte, 256)
		n, _ := resp.Body.Read(body)
		if strings.Contains(string(body[:n]), "HTTPS") {
			return true
		}
	}
	return false
}

// trustServerCert implements SSH-like TOFU for the server's TLS certificate.
// If a pinned cert already exists on disk, use it. Otherwise, fetch from
// the server's /api/v1/server-cert endpoint and pin it.
func (a *Agent) trustServerCert() error {
	certPath := ServerCertPath()

	// Already have a pinned cert — use it
	if _, err := os.Stat(certPath); err == nil {
		a.config.Server.CACertFile = certPath
		a.config.Server.TLSVerify = true
		slog.Info("using pinned server certificate", "path", certPath)
		return nil
	}

	// Fetch server cert via insecure one-shot client
	slog.Info("no pinned server certificate found, performing TOFU", "url", a.config.Server.URL)

	insecureClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	resp, err := insecureClient.Get(a.config.Server.URL + "/api/v1/server-cert")
	if err != nil {
		return fmt.Errorf("fetch server cert: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server-cert endpoint returned %d", resp.StatusCode)
	}

	// Check content type — if the server is old and doesn't have this endpoint,
	// the SPA catch-all serves HTML instead of JSON
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		return fmt.Errorf("server-cert endpoint returned %s (server may need updating)", ct)
	}

	var certResp struct {
		CertPEM     string `json:"cert_pem"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&certResp); err != nil {
		return fmt.Errorf("decode server cert response: %w", err)
	}

	if certResp.CertPEM == "" {
		slog.Info("server has no self-signed cert to pin (not in self-signed mode)")
		return nil
	}

	// Verify fingerprint if we have a pin configured
	if a.config.Server.ServerCertPin != "" {
		if certResp.Fingerprint != a.config.Server.ServerCertPin {
			return fmt.Errorf("server cert fingerprint mismatch: expected %s, got %s",
				a.config.Server.ServerCertPin, certResp.Fingerprint)
		}
		slog.Info("server cert fingerprint verified", "fingerprint", certResp.Fingerprint)
	}

	// Verify the PEM is a valid certificate
	block, _ := pem.Decode([]byte(certResp.CertPEM))
	if block == nil {
		return fmt.Errorf("invalid PEM data from server")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return fmt.Errorf("parse server cert: %w", err)
	}

	// Compute fingerprint for logging and config
	hash := sha256.Sum256(cert.Raw)
	fingerprint := fmt.Sprintf("SHA256:%s", hex.EncodeToString(hash[:]))

	// Save cert to disk
	if err := os.WriteFile(certPath, []byte(certResp.CertPEM), 0644); err != nil {
		return fmt.Errorf("write pinned cert: %w", err)
	}

	// Update config with fingerprint and save
	a.config.Server.ServerCertPin = fingerprint
	a.config.Server.CACertFile = certPath
	a.config.Server.TLSVerify = true
	if err := a.config.Save(a.configPath); err != nil {
		slog.Warn("failed to save config with cert pin", "error", err)
	}

	slog.Info("TOFU: pinned server certificate", "fingerprint", fingerprint, "path", certPath)
	return nil
}
