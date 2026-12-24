package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/commands"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/events"
	"github.com/DesyncTheThird/rIOt/internal/server/notify"
	"github.com/DesyncTheThird/rIOt/internal/server/oidc"
	"github.com/DesyncTheThird/rIOt/internal/server/partition"
	"github.com/DesyncTheThird/rIOt/internal/server/probes"
	"github.com/DesyncTheThird/rIOt/internal/server/quota"
	"github.com/DesyncTheThird/rIOt/internal/server/storage"
	devicesummary "github.com/DesyncTheThird/rIOt/internal/server/summary"
	"github.com/DesyncTheThird/rIOt/internal/server/updates"
	"github.com/DesyncTheThird/rIOt/internal/server/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// HandlerDeps bundles all dependencies for the Handlers constructor.
type HandlerDeps struct {
	Devices                   db.DeviceRepository
	Telemetry                 db.TelemetryRepository
	Events                    db.EventRepository
	Hub                       *websocket.Hub
	EventGen                  *events.Generator
	UpdateChecker             *updates.Checker
	AdminRepo                 db.AdminRepository
	TerminalRepo              db.TerminalRepository
	AlertRuleRepo             db.AlertRuleRepository
	NotifyRepo                db.NotifyRepository
	Dispatcher                *notify.Dispatcher
	CommandRepo               db.CommandRepository
	ProbeRepo                 db.ProbeRepository
	ProbeRunner               *probes.Runner
	LogRepo                   db.LogRepository
	DeviceLogRepo             db.DeviceLogRepository
	AutoUpdateRepo            db.AutoUpdateRepository
	ContainerLogRepo          db.ContainerLogRepository
	DockerRepo                *db.DockerRepo
	ContainerLogRetentionDays int
	StorageQuota              *quota.Manager
	PartitionManager          *partition.Manager
	StorageGuard              *storage.Guard
	ContainerMetricRepo       db.ContainerMetricRepository
	DeviceProbeRepo           db.DeviceProbeRepository
	DiskRegistryRepo          db.DiskRegistryRepository
	JWTSecret                 []byte
	AdminPasswordHash         string

	// OIDC-001
	OIDC                 *oidc.Service
	ExternalIdentityRepo db.ExternalIdentityRepository
	SetupComplete        *atomic.Bool

	// CMD-LIFECYCLE-001: Commands is built once in server.Start so it survives a
	// router rebuild; nil makes handlers.New build a default service over
	// CommandRepo. Clock is the time source (nil means time.Now).
	Commands *commands.Service
	Clock    func() time.Time
	// REG-HARDEN-001: nil unless mTLS is active; nil => certificate proof
	// unavailable for device re-registration.
	CARepo db.CARepository

	// EXPECT-001: the expected-activity tracker. nil (an unwired router) makes
	// GET /api/v1/activity answer 503 and skips the registration hook. Assign it
	// only when non-nil: a nil *expect.Tracker would be a non-nil interface.
	Activity ActivitySource

	// TIME-12H-001: the display zone of server-written text and of
	// GET /api/v1/server/time-display. nil means UTC.
	DisplayZone *time.Location
}

type Handlers struct {
	dockerOnce                sync.Once
	dockerRuntime             *dockerRuntime
	devices                   db.DeviceRepository
	telemetry                 db.TelemetryRepository
	events                    db.EventRepository
	hub                       dashboardHub
	eventGen                  *events.Generator
	updateChecker             *updates.Checker
	adminRepo                 db.AdminRepository
	terminalRepo              db.TerminalRepository
	alertRuleRepo             db.AlertRuleRepository
	notifyRepo                db.NotifyRepository
	dispatcher                *notify.Dispatcher
	commandRepo               db.CommandRepository
	probeRepo                 db.ProbeRepository
	probeRunner               *probes.Runner
	logRepo                   db.LogRepository
	deviceLogRepo             db.DeviceLogRepository
	autoUpdateRepo            db.AutoUpdateRepository
	containerLogRepo          db.ContainerLogRepository
	dockerRepo                *db.DockerRepo
	containerLogRetentionDays int
	logIngest                 *containerLogIngest
	storageQuota              *quota.Manager
	partitionManager          *partition.Manager
	storageGuard              *storage.Guard
	containerMetricRepo       db.ContainerMetricRepository
	deviceProbeRepo           db.DeviceProbeRepository
	diskRegistryRepo          db.DiskRegistryRepository
	jwtSecret                 []byte
	adminPasswordHash         string

	// OIDC-001
	oidc                 *oidc.Service
	externalIdentityRepo db.ExternalIdentityRepository
	// extraEventMu serialises the check-then-insert of extra-updater events so a
	// duplicate cannot slip between the two (EXTRA-UPD-001 SEC-005). It holds for
	// the single server process this deployment runs; replicas would need a
	// database uniqueness constraint.
	extraEventMu sync.Mutex
	// agentUpdateEventMu is the same guard for the reference-linked agent_update_*
	// events (EXPECT-007 AD-009). Single process only, like extraEventMu.
	agentUpdateEventMu sync.Mutex
	setupComplete      *atomic.Bool
	// oidcClock is the time source for external-identity audit timestamps.
	// nil (the production default) means time.Now; tests inject a fixed or
	// stepped clock so AC-010/AC-011 can assert exact first/last-login
	// timestamps deterministically rather than relying on real-clock timing.
	oidcClock func() time.Time

	// REG-HARDEN-001: CA repository used to check certificate revocation when
	// a client certificate is offered as proof of device identity at
	// re-registration. nil unless mTLS is active (see HandlerDeps.CARepo).
	caRepo db.CARepository

	// activity is the expected-activity tracker (EXPECT-001); nil when unwired.
	activity ActivitySource

	// ingestClock is the server receive-time source for telemetry and heartbeat
	// timestamp clamping (REG-HARDEN-001). nil (the production default) means
	// time.Now; tests inject a fixed clock so clamp boundaries are
	// deterministic. Never set outside tests.
	ingestClock func() time.Time
	// clampLog debounces the clamp log entries. nil is allowed (every clamp
	// logs), so struct-literal Handlers in tests need not set it.
	clampLog *clampLogLimiter

	// serverHostID tracks which device is hosting the rIOt server.
	// Detected via Docker container image or loopback connection.
	serverHostID atomic.Value // stores string

	// CMD-LIFECYCLE-001: the command service (built lazily from commandRepo when
	// not injected), the injectable clock and the agent connection registry
	// (nil means the shared default).
	commands *commands.Service
	cmdOnce  sync.Once
	now      func() time.Time
	agents   *agentRegistry

	// displayZone is the server display zone (TIME-12H-001); nil means UTC, so
	// struct-literal Handlers in tests stay valid. Read it through zone().
	displayZone *time.Location

	// async runs the detached telemetry post-work (nil means a goroutine).
	async func(func())

	// dockerAudit writes one docker_audit row. nil (the production default)
	// means dockerRepo.Audit; tests inject a recorder because DockerRepo needs
	// PostgreSQL.
	dockerAudit func(ctx context.Context, device, kind, action, subject string, data interface{}) error
}

// dashboardHub is the part of websocket.Hub the handlers use. An interface so
// tests can observe broadcasts.
type dashboardHub interface {
	BroadcastDeviceUpdate(device *models.Device)
	BroadcastHeartbeat(deviceID string, data *models.HeartbeatData, receivedAt time.Time)
	BroadcastTelemetry(deviceID string, data *models.FullTelemetryData, collectedAt, receivedAt time.Time)
	BroadcastEvent(event *models.Event)
	BroadcastDeviceRemoved(deviceID string)
	BroadcastDockerUpdate(deviceID string, data interface{})
	BroadcastCommandUpdate(u models.CommandUpdate)
	HandleWS(w http.ResponseWriter, r *http.Request)
}

var _ dashboardHub = (*websocket.Hub)(nil)

// runAsync runs the detached telemetry post-work; tests substitute a
// synchronous runner.
func (h *Handlers) runAsync(fn func()) {
	if h.async != nil {
		h.async(fn)
		return
	}
	go fn()
}

// clock returns the current UTC time from the injected clock.
func (h *Handlers) clock() time.Time {
	if h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

// zone returns the server display zone, UTC when none was injected.
func (h *Handlers) zone() *time.Location {
	if h.displayZone != nil {
		return h.displayZone
	}
	return time.UTC
}

// cmdSvc returns the command service, building a default one from the
// Handlers' own collaborators when none was injected (tests construct Handlers
// directly). Typed nils are never assigned to the service's interfaces.
func (h *Handlers) cmdSvc() *commands.Service {
	h.cmdOnce.Do(func() {
		if h.commands != nil {
			return
		}
		opts := commands.Options{Commands: h.commandRepo, Agents: agentSender{reg: h.registry()}, Now: h.now, Quota: h.storageQuota}
		if h.autoUpdateRepo != nil {
			opts.Policies = h.autoUpdateRepo
		}
		if h.telemetry != nil {
			opts.Telemetry = h.telemetry
		}
		if h.hub != nil {
			opts.Broadcaster = h.hub
		}
		if h.eventGen != nil {
			opts.Events = NewCompletionEvents(h.eventGen, h.devices)
		}
		// EXPECT-002: the repository records self-updates when it can (the real
		// and the mock command repositories both can). A typed nil never gets in.
		if su, ok := h.commandRepo.(db.SelfUpdateRepository); ok {
			opts.SelfUpdates = su
		}
		// EXPECT-008: the same for installer reinstall records.
		if ri, ok := h.commandRepo.(db.ReinstallRepository); ok {
			opts.Reinstalls = ri
		}
		h.commands = commands.New(opts)
	})
	return h.commands
}

// completionAdapter gives the command service its hostname-free
// CompletionEvents view of the event generator.
type completionAdapter struct {
	gen     *events.Generator
	devices db.DeviceRepository
}

func (a completionAdapter) CommandCompleted(ctx context.Context, deviceID, action, status, message string) {
	hostname := deviceID
	if len(hostname) > 8 {
		hostname = hostname[:8]
	}
	if a.devices != nil {
		if d, err := a.devices.GetByID(ctx, deviceID); err == nil && d != nil {
			hostname = d.Hostname
		}
	}
	a.gen.CommandCompleted(ctx, deviceID, hostname, action, status, message)
}

// NewCompletionEvents adapts the event generator for the command service. It
// returns a nil interface when gen is nil.
func NewCompletionEvents(gen *events.Generator, devices db.DeviceRepository) commands.CompletionEvents {
	if gen == nil {
		return nil
	}
	return completionAdapter{gen: gen, devices: devices}
}

func New(deps HandlerDeps) *Handlers {
	h := &Handlers{
		commands:                  deps.Commands,
		now:                       deps.Clock,
		devices:                   deps.Devices,
		telemetry:                 deps.Telemetry,
		events:                    deps.Events,
		eventGen:                  deps.EventGen,
		updateChecker:             deps.UpdateChecker,
		adminRepo:                 deps.AdminRepo,
		terminalRepo:              deps.TerminalRepo,
		alertRuleRepo:             deps.AlertRuleRepo,
		notifyRepo:                deps.NotifyRepo,
		dispatcher:                deps.Dispatcher,
		commandRepo:               deps.CommandRepo,
		probeRepo:                 deps.ProbeRepo,
		probeRunner:               deps.ProbeRunner,
		logRepo:                   deps.LogRepo,
		deviceLogRepo:             deps.DeviceLogRepo,
		autoUpdateRepo:            deps.AutoUpdateRepo,
		containerLogRepo:          deps.ContainerLogRepo,
		dockerRepo:                deps.DockerRepo,
		containerLogRetentionDays: deps.ContainerLogRetentionDays,
		logIngest:                 newContainerLogIngest(),
		storageQuota:              deps.StorageQuota,
		partitionManager:          deps.PartitionManager,
		storageGuard:              deps.StorageGuard,
		containerMetricRepo:       deps.ContainerMetricRepo,
		deviceProbeRepo:           deps.DeviceProbeRepo,
		diskRegistryRepo:          deps.DiskRegistryRepo,
		jwtSecret:                 deps.JWTSecret,
		adminPasswordHash:         deps.AdminPasswordHash,
		oidc:                      deps.OIDC,
		externalIdentityRepo:      deps.ExternalIdentityRepo,
		setupComplete:             deps.SetupComplete,
		caRepo:                    deps.CARepo,
		clampLog:                  newClampLogLimiter(),
		displayZone:               deps.DisplayZone,
	}
	// A nil *websocket.Hub must stay a nil interface (typed-nil trap).
	if deps.Hub != nil {
		h.hub = deps.Hub
	}
	h.activity = deps.Activity
	return h
}

// isSetupComplete reports the live setup-complete state via the shared
// atomic flag (OIDC-001 AD-012). Nil-safe: a mis-wired dependency yields
// "not complete", never "complete and ungated".
func (h *Handlers) isSetupComplete() bool {
	return h.setupComplete != nil && h.setupComplete.Load()
}

// registrationKeyMatches compares the presented registration key with the
// configured one without leaking content or length through timing. Both values
// are hashed to fixed-length digests first, so ConstantTimeCompare never sees
// a length mismatch (HARDEN-002 AD-010).
func registrationKeyMatches(provided, configured string) bool {
	a, b := sha256.Sum256([]byte(provided)), sha256.Sum256([]byte(configured))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (h *Handlers) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	// REG-HARDEN-001: the registration key is read once. It is no longer a
	// blanket gate at the top of the handler: it applies to new-device
	// registration (below) and, for an existing device, only as path (c) of the
	// proof decision. A device presenting its own key must re-register whether
	// or not a registration key is configured.
	regKey, _ := h.adminRepo.GetConfig(r.Context(), "registration_key")

	// The body is parsed before any credential is evaluated (the device_id picks
	// the path), so cap it: an unauthenticated caller must not be able to make
	// the server decode an unbounded payload.
	r.Body = http.MaxBytesReader(w, r.Body, maxRegistrationBodyBytes)
	var reg models.DeviceRegistration
	if err := json.NewDecoder(r.Body).Decode(&reg); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	presentedKey := r.Header.Get("X-rIOt-Key")

	now := time.Now().UTC()
	var device *models.Device

	// Check for re-registration
	if reg.DeviceID != "" {
		existing, err := h.devices.FindByDeviceUUID(r.Context(), reg.DeviceID)
		if err == nil && existing != nil {
			// Prove the caller is this device BEFORE touching anything. Nothing
			// below this decision (record update, key issue, WebSocket
			// broadcast, DeviceOnline event) may run for a rejected request.
			creds := h.collectRegCredentials(r.Context(), r, existing.ID, presentedKey, regKey)
			dec := decideReRegistration(existing.ID, creds)
			if dec.Path == regReject401 || dec.Path == regReject403 {
				status := http.StatusUnauthorized
				if dec.Path == regReject403 {
					status = http.StatusForbidden
				}
				logRegReject(r, reg.DeviceID, dec.RejectClass, status)
				writeRegReject(w, status)
				return
			}

			// A warning device is live too (EXPECT-001 C-4): only a device that
			// had gone offline comes back online.
			wasLive := models.DeviceIsLive(existing.Status)
			// Update existing device
			existing.Hostname = reg.Hostname
			existing.Arch = reg.Arch
			existing.AgentVersion = reg.AgentVersion
			existing.HardwareProfile = reg.HardwareProfile
			// AGENT-UPDATE-001: every registration overwrites the reported capability,
			// so an agent that stops reporting goes back to "not reported".
			existing.SetSelfUpdate(reg.SelfUpdate)
			existing.Status = models.DeviceStatusOnline
			if reg.Tags != nil {
				existing.Tags = reg.Tags
			}
			// EXPECT-002 AD-008 (INFO-5, X-20): a registration counts as a heartbeat.
			// The proof above is at least as strong as a heartbeat's, and the offline
			// detector then sees a fresh heartbeat as soon as the new process has
			// registered, so a fast return is not marked offline by a stale one. It
			// rides on the same UPDATE.
			regAt := h.clock()
			existing.LastHeartbeat = &regAt
			if err := h.devices.Update(r.Context(), existing); err != nil {
				slog.Error("update device", "error", err.Error())
				http.Error(w, `{"error":"failed to update device"}`, http.StatusInternalServerError)
				return
			}
			device = existing

			// A registration is evidence of life, so the tracker is told on every
			// re-registration, whether or not the device was live, and BEFORE
			// DeviceOnline below: that call reads what this one records
			// (EXPECT-001 AD-006).
			if h.activity != nil {
				h.activity.NoteRegistration(device.ID, regAt)
			}
			// EXPECT-002: an open agent self-update record moves to verifying (the
			// device reports <to>) or to failed (any other version). After the
			// tracker's NoteRegistration, before the response and DeviceOnline.
			h.cmdSvc().NoteSelfUpdateRegistration(r.Context(), device.ID, reg.Hostname, reg.AgentVersion, regAt)
			// EXPECT-008: an open installer reinstall record ends succeeded at the first
			// registration after its start. Same position: after the tracker, before the
			// response and DeviceOnline.
			h.cmdSvc().NoteReinstallRegistration(r.Context(), device.ID, regAt)

			// Issue a new key only when the proof was a certificate or the
			// registration key (device created by mTLS enrollment has no key).
			// An agent proving itself with its own key gets none.
			apiKey := ""
			if dec.MintKey {
				apiKey = generateAPIKey()
				if err := h.devices.StoreAPIKey(r.Context(), apiKey, device.ID); err != nil {
					slog.Error("store API key for enrolled device", "error", err.Error())
					http.Error(w, `{"error":"failed to store API key"}`, http.StatusInternalServerError)
					return
				}
				slog.Info("generated API key for enrolled device", "device_id", device.ID, "path", regPathName(dec.Path))
			}

			writeJSON(w, http.StatusOK, models.DeviceRegistrationResponse{
				DeviceID: device.ID,
				ShortID:  device.ShortID,
				APIKey:   apiKey,
			})
			h.hub.BroadcastDeviceUpdate(device)
			if !wasLive {
				h.eventGen.DeviceOnline(r.Context(), device.ID, device.Hostname)
			}
			return
		}
	}

	// New registration. When a registration key is configured it is required
	// (constant-time comparison). A device API key is not a registration key, so
	// it is never looked up on this path.
	if regKey != "" && !registrationKeyMatches(presentedKey, regKey) {
		logRegReject(r, reg.DeviceID, rejectNewDeviceRegKeyMismatch, http.StatusUnauthorized)
		writeRegReject(w, http.StatusUnauthorized)
		return
	}

	deviceID := uuid.New().String()
	shortID := deviceID[:8]
	deviceKey := generateAPIKey()

	device = &models.Device{
		ID:              deviceID,
		ShortID:         shortID,
		Hostname:        reg.Hostname,
		Arch:            reg.Arch,
		AgentVersion:    reg.AgentVersion,
		Status:          models.DeviceStatusOnline,
		Tags:            reg.Tags,
		HardwareProfile: reg.HardwareProfile,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if device.Tags == nil {
		device.Tags = []string{}
	}
	device.SetSelfUpdate(reg.SelfUpdate)

	if err := h.devices.Create(r.Context(), device); err != nil {
		if errors.Is(err, db.ErrDeviceLimit) {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"code": "registration_limit", "error": "Device registration limit reached"})
			return
		}
		slog.Error("create device", "error", err.Error())
		http.Error(w, `{"error":"failed to create device"}`, http.StatusInternalServerError)
		return
	}
	if err := h.devices.StoreAPIKey(r.Context(), deviceKey, deviceID); err != nil {
		slog.Error("store api key", "error", err.Error())
		http.Error(w, `{"error":"failed to store api key"}`, http.StatusInternalServerError)
		return
	}

	slog.Info("device registered", "id", deviceID, "hostname", reg.Hostname)
	h.hub.BroadcastDeviceUpdate(device)
	h.eventGen.DeviceOnline(r.Context(), deviceID, reg.Hostname)

	writeJSON(w, http.StatusCreated, models.DeviceRegistrationResponse{
		DeviceID: deviceID,
		ShortID:  shortID,
		APIKey:   deviceKey,
	})
}

func (h *Handlers) Heartbeat(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	var hb models.Heartbeat
	if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	hb.DeviceID = deviceID
	// Clamp, never reject: a timestamp beyond the skew allowance is stored as
	// the receive time; a zero timestamp defaults to it (REG-HARDEN-001).
	receivedAt := h.ingestNow()
	sentAt := hb.Timestamp
	var clamped bool
	hb.Timestamp, clamped = clampFutureTimestamp(sentAt, receivedAt)
	if clamped {
		h.noteClamp(deviceID, clampKindHeartbeat, sentAt, receivedAt)
	}

	if err := h.telemetry.StoreHeartbeat(r.Context(), &hb); err != nil {
		slog.Error("store heartbeat", "error", err.Error())
		http.Error(w, `{"error":"failed to store heartbeat"}`, http.StatusInternalServerError)
		return
	}
	h.devices.UpdateHeartbeatTime(r.Context(), deviceID, hb.Data.AgentVersion)

	// Loopback fallback: if agent connects from localhost, it's likely the server host
	if h.serverHostID.Load() == nil {
		if isLoopback(r.RemoteAddr) {
			h.serverHostID.Store(deviceID)
		}
	}

	// Look up hostname for alert scoping
	var hostname string
	if dev, err := h.devices.GetByID(r.Context(), deviceID); err == nil && dev != nil {
		hostname = dev.Hostname
	}

	// Check thresholds and generate events
	h.eventGen.CheckHeartbeatThresholds(r.Context(), deviceID, hostname, &hb.Data)

	// Broadcast heartbeat via WebSocket
	h.hub.BroadcastHeartbeat(deviceID, &hb.Data, receivedAt)

	// Include pending commands in the heartbeat response for agents without WS
	resp := map[string]interface{}{"status": "ok"}
	if h.commandRepo != nil {
		// One atomic claim: the response carries only commands this heartbeat
		// claimed, and never an expired or cancelled one (FR-026, FR-062).
		payloads, err := h.cmdSvc().ClaimForHeartbeat(r.Context(), deviceID)
		if err != nil {
			slog.Error("claim commands for heartbeat", "device_id", deviceID, "error", err.Error())
		} else if len(payloads) > 0 {
			resp["pending_commands"] = payloads
		}
	}
	// Include device probe configs for agents
	if h.deviceProbeRepo != nil {
		probes, err := h.deviceProbeRepo.ListEnabled(r.Context(), deviceID)
		if err == nil && len(probes) > 0 {
			resp["device_probes"] = probes
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handlers) Telemetry(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	var snap models.TelemetrySnapshot
	if err := json.NewDecoder(r.Body).Decode(&snap); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	snap.DeviceID = deviceID
	// Clamp, never reject (REG-HARDEN-001). This runs before the size check,
	// StoreSnapshot and the detached post-work goroutine, so container metrics
	// derived from the snapshot carry the same clamped timestamp. The clamped
	// value is also what orders snapshots and is broadcast as collected_at
	// (CMD-LIFECYCLE-001 SEC C-3), so a skewed agent clock cannot make every
	// later snapshot look stale.
	receivedAt := h.ingestNow()
	sentAt := snap.Timestamp
	var clamped bool
	snap.Timestamp, clamped = clampFutureTimestamp(sentAt, receivedAt)
	if clamped {
		h.noteClamp(deviceID, clampKindSnapshot, sentAt, receivedAt)
	}

	// The updates section is untrusted agent text: cut and clean it before the
	// size check, storage and broadcast. It never rejects the report
	// (PATCH-DASH-001 AD-011).
	limitUpdatesSection(snap.Data.Updates)

	// Extract logs BEFORE storing the snapshot so they don't bloat the JSONB blob.
	// Logs are stored in their own tables, not in the telemetry snapshot.
	deviceLogs := snap.Data.Logs
	snap.Data.Logs = nil
	containerLogs := snap.Data.ContainerLogs
	snap.Data.ContainerLogs = nil
	containerLogGaps := snap.Data.ContainerLogGaps
	snap.Data.ContainerLogGaps = nil
	containerLogs = h.prepareContainerLogs(deviceID, containerLogs, containerLogGaps, snap.Data.Docker, receivedAt)
	if h.storageQuota != nil {
		deviceLogs = h.storageQuota.FilterDeviceLogs(deviceID, deviceLogs, receivedAt)
	}
	if snap.Data.DockerInventory != nil && h.dockerRepo != nil {
		inventoryCtx, inventoryCancel := context.WithTimeout(r.Context(), 5*time.Second)
		if err := h.dockerRepo.SaveInventory(inventoryCtx, deviceID, snap.Data.DockerInventory); err != nil {
			slog.Warn("store Docker inventory failed", "device_id", deviceID)
		}
		inventoryCancel()
	}
	snap.Data.DockerInventory = nil

	// Guard against runaway collectors shipping gigantic payloads. PG's per-JSONB
	// limit is ~256MB for array element totals — a single oversized snapshot
	// would block the INSERT and cascade failures across every other ingest op.
	// We reject early and log a per-field size breakdown so the operator can
	// identify which collector to dial down.
	const maxSnapshotBytes = 20 * 1024 * 1024 // 20 MB
	if size := approxSnapshotSize(&snap.Data); size > maxSnapshotBytes {
		slog.Warn("telemetry snapshot rejected: too large",
			"device", deviceID,
			"bytes", size,
			"max_bytes", maxSnapshotBytes,
			"field_sizes", snapshotFieldSizes(&snap.Data))
		http.Error(w, `{"error":"telemetry snapshot exceeds maximum size; reduce collector payloads"}`, http.StatusRequestEntityTooLarge)
		return
	}

	// Critical path — store the snapshot and update the device's last-seen
	// timestamp. Anything slow here cascades onto the post-work because of a
	// shared context, so we keep this section as small as possible and push
	// everything else into a detached goroutine below.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// A snapshot that is not newer than the device's current state (the agent
	// flushes older buffered snapshots after a fresh one) is stored in history
	// but must not replace the current state (FR-069).
	stale := false
	if prev, ok, err := h.telemetry.LatestSnapshotTime(ctx, deviceID); err != nil {
		slog.Error("read latest snapshot time", "device_id", deviceID, "error", err.Error())
	} else {
		stale = ok && !snap.Timestamp.After(prev)
	}
	if stale {
		slog.Debug("stale telemetry stored as history only", "device_id", deviceID)
	}

	storeSnapshot, trim := true, false
	if h.storageQuota != nil {
		metricsCost := 0
		if snap.Data.Docker != nil {
			metricsCost = len(snap.Data.Docker.Containers) * 200
		}
		storeSnapshot, trim = h.storageQuota.AllowSnapshot(deviceID, int64(approxSnapshotSize(&snap.Data)+metricsCost), receivedAt)
	}
	storedSnap := snap
	if trim {
		storedSnap.Data = trimSnapshot(snap.Data)
	}
	if storeSnapshot {
		if err := h.telemetry.StoreSnapshot(ctx, &storedSnap); err != nil {
			slog.Error("store telemetry", "error", err.Error())
			http.Error(w, `{"error":"failed to store telemetry"}`, http.StatusInternalServerError)
			return
		}
	}
	if !stale && h.storageQuota != nil {
		stale = !h.storageQuota.AcceptTelemetry(deviceID, snap.Timestamp, receivedAt)
	}
	h.devices.UpdateTelemetryTime(ctx, deviceID)

	if !stale {
		// Extract and store primary IP from network telemetry
		if ip := extractPrimaryIP(&snap.Data); ip != "" {
			h.devices.UpdatePrimaryIP(ctx, deviceID, ip)
		}

		// Detect if this device hosts the rIOt server (no DB — just an atomic swap)
		if hasRiotServerContainer(&snap.Data) {
			h.serverHostID.Store(deviceID)
		}

		// Broadcast a lightweight view via WebSocket — strip heavy fields that the
		// dashboard doesn't need in real-time (it fetches full telemetry on demand).
		// This avoids serializing multi-MB JSON per device per broadcast cycle.
		// collected_at is the bounded timestamp the server stored; received_at is
		// server time, so the dashboard never uses its own clock for data.
		broadcastData := stripHeavyTelemetry(&snap.Data)
		h.hub.BroadcastTelemetry(deviceID, broadcastData, snap.Timestamp, receivedAt)
	}

	// Respond to the agent immediately so its request context isn't waiting on
	// log inserts, alert evaluation, etc.
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})

	// Detached post-processing: log inserts, container metrics, alert checks,
	// auto-update and auto-patch evaluation. These share their own independent
	// 60s budget so a slow op (or DB pool contention) on one of them can't
	// cascade into "context deadline exceeded" on the others — which was
	// silently disabling auto-updates because loadAutomationConfig would time
	// out and fall back to the default (disabled) config.
	h.runAsync(func() { h.processTelemetryPostWork(deviceID, snap, deviceLogs, containerLogs, stale, storeSnapshot) })
}

// processTelemetryPostWork runs everything that isn't on the agent's critical
// path for a telemetry push: Docker stats update, log/metric batch inserts,
// alert threshold checks, auto-update and auto-patch evaluation. Runs in its
// own context so each telemetry push has an independent deadline.
func (h *Handlers) processTelemetryPostWork(
	deviceID string,
	snap models.TelemetrySnapshot,
	deviceLogs []models.LogEntry,
	containerLogs []models.ContainerLogEntry,
	stale bool,
	storeMetrics bool,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// A stale snapshot (older than the device's current state) only contributes
	// its logs and container metrics; current-state work, alerting and the
	// auto-update/auto-patch evaluation must not run on outdated data.
	if !stale {
		h.ObserveDockerSnapshot(ctx, deviceID, &snap)
		// Track whether Docker is available on this device, plus how many of its
		// containers are covered by an enabled auto-update policy (stack-level or
		// individual). The count powers the fleet page's "Auto: X/Y" badge.
		dockerAvail := snap.Data.Docker != nil && snap.Data.Docker.Available
		var containerCount, autoUpdateCount int
		if snap.Data.Docker != nil {
			containerCount = snap.Data.Docker.TotalContainers
			if h.autoUpdateRepo != nil {
				policies, err := h.autoUpdateRepo.ListByDevice(ctx, deviceID)
				if err == nil {
					autoUpdateCount = countAutoUpdateContainers(snap.Data.Docker.Containers, policies)
				}
			}
		}
		h.devices.UpdateDockerAvailable(ctx, deviceID, dockerAvail, containerCount, autoUpdateCount)

		// An unrecognised or missing OS keeps the last known value.
		if family := snap.Data.OS.Family(); family != "" {
			if err := h.devices.UpdateOS(ctx, deviceID, family, snap.Data.OS.DisplayName()); err != nil {
				slog.Warn("store device OS", "device_id", deviceID, "error", err.Error())
			}
		}
	}

	// Store device logs in their dedicated table
	if len(deviceLogs) > 0 && h.deviceLogRepo != nil {
		if err := h.deviceLogRepo.InsertBatch(ctx, deviceID, deviceLogs); err != nil {
			slog.Error("store device logs", "error", err.Error())
		}
	}

	// Store container logs in their dedicated table
	if len(containerLogs) > 0 && h.containerLogRepo != nil {
		if h.partitionManager != nil {
			guardCtx, guardCancel := context.WithTimeout(ctx, 12*time.Second)
			if err := h.partitionManager.GuardLogRows(guardCtx, containerLogs, h.clock()); err != nil {
				slog.Warn("container log partition guard failed", "device_id", deviceID)
				guardCancel()
				containerLogs = nil
			} else {
				guardCancel()
			}
		}
		if err := h.containerLogRepo.InsertBatch(ctx, deviceID, containerLogs); err != nil {
			slog.Error("store container logs", "error", err.Error())
		}
	}

	// Extract and store per-container metrics
	if storeMetrics && snap.Data.Docker != nil && snap.Data.Docker.Available && h.containerMetricRepo != nil {
		var metrics []models.ContainerMetric
		for _, c := range snap.Data.Docker.Containers {
			if c.State != "running" {
				continue
			}
			metrics = append(metrics, models.ContainerMetric{
				ContainerName: c.Name,
				ContainerID:   c.ID,
				Timestamp:     snap.Timestamp,
				CPUPercent:    c.CPUPercent,
				MemUsage:      c.MemUsage,
				MemLimit:      c.MemLimit,
				CPULimit:      c.CPULimit,
			})
		}
		if len(metrics) > 0 {
			if err := h.containerMetricRepo.StoreBatch(ctx, deviceID, metrics); err != nil {
				slog.Error("store container metrics", "error", err.Error())
			}
		}
	}

	if stale {
		return
	}

	// Check thresholds (alert evaluation)
	var telHostname string
	if snap.Data.System != nil {
		telHostname = snap.Data.System.Hostname
	}
	h.eventGen.CheckTelemetryThresholds(ctx, deviceID, telHostname, &snap.Data)

	// Set device status to "warning" if UPS is on battery power
	if snap.Data.UPS != nil && snap.Data.UPS.OnBattery {
		h.devices.SetStatus(ctx, deviceID, models.DeviceStatusWarning)
	}

	// Check auto-update policies (Docker containers)
	h.checkAutoUpdates(ctx, deviceID, &snap.Data)

	// Check auto-patch (OS updates)
	h.checkAutoPatch(ctx, deviceID, &snap.Data)
}

func (h *Handlers) ListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := h.devices.List(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to list devices"}`, http.StatusInternalServerError)
		return
	}
	if devices == nil {
		devices = []models.Device{}
	}
	// Check whether each device has any enabled auto-update policy — drives the
	// plain "Auto" badge for devices that don't report Docker telemetry yet but
	// still have policies configured.
	hasAny := make(map[string]bool)
	if h.autoUpdateRepo != nil {
		for _, d := range devices {
			policies, err := h.autoUpdateRepo.ListByDevice(r.Context(), d.ID)
			if err != nil {
				continue
			}
			for _, p := range policies {
				if p.Enabled {
					hasAny[d.ID] = true
					break
				}
			}
		}
	}

	type deviceWithConn struct {
		models.Device
		AgentConnected bool `json:"agent_connected"`
		HasAutoUpdate  bool `json:"has_auto_update"`
	}
	result := make([]deviceWithConn, len(devices))
	for i, d := range devices {
		result[i] = deviceWithConn{
			Device:         d,
			AgentConnected: h.registry().connected(d.ID),
			HasAutoUpdate:  hasAny[d.ID],
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handlers) GetDevice(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	device, err := h.devices.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, `{"error":"device not found"}`, http.StatusNotFound)
		return
	}

	// Include latest telemetry
	latest, _ := h.telemetry.GetLatestSnapshot(r.Context(), id)

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"device":           device,
		"latest_telemetry": latest,
		"agent_connected":  h.registry().connected(id),
	})
}

func (h *Handlers) GetDeviceHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit == 0 {
		limit = 50
	}

	snapshots, err := h.telemetry.GetHistory(r.Context(), id, limit, offset)
	if err != nil {
		http.Error(w, `{"error":"failed to fetch history"}`, http.StatusInternalServerError)
		return
	}
	if snapshots == nil {
		snapshots = []models.TelemetrySnapshot{}
	}
	writeJSON(w, http.StatusOK, snapshots)
}

func (h *Handlers) GetHeartbeatHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}
	since := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	heartbeats, err := h.telemetry.GetHeartbeatHistory(r.Context(), id, since)
	if err != nil {
		http.Error(w, `{"error":"failed to fetch heartbeat history"}`, http.StatusInternalServerError)
		return
	}
	if heartbeats == nil {
		heartbeats = []models.Heartbeat{}
	}
	writeJSON(w, http.StatusOK, heartbeats)
}

func (h *Handlers) GetDeviceLogs(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	priority, _ := strconv.Atoi(r.URL.Query().Get("priority"))
	if priority <= 0 {
		priority = 7
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	exact := r.URL.Query().Get("exact") == "1"
	entries, err := h.deviceLogRepo.List(r.Context(), id, priority, limit, exact)
	if err != nil {
		http.Error(w, `{"error":"failed to fetch logs"}`, http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []models.LogEntry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

// ReceiveDeviceLogs accepts log entries pushed by the agent (e.g. via fetch_logs command).
func (h *Handlers) ReceiveDeviceLogs(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	var entries []models.LogEntry
	if err := json.NewDecoder(r.Body).Decode(&entries); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if len(entries) == 0 {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if h.storageQuota != nil {
		entries = h.storageQuota.FilterDeviceLogs(deviceID, entries, h.clock())
	}
	if h.deviceLogRepo == nil {
		http.Error(w, `{"error":"device log storage not available"}`, http.StatusServiceUnavailable)
		return
	}
	if err := h.deviceLogRepo.InsertBatch(r.Context(), deviceID, entries); err != nil {
		slog.Error("receive device logs", "device", deviceID, "error", err.Error())
		http.Error(w, `{"error":"failed to store logs"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "count": strconv.Itoa(len(entries))})
}

func (h *Handlers) GetDeviceAlertRules(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	device, err := h.devices.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, `{"error":"device not found"}`, http.StatusNotFound)
		return
	}
	rules, err := h.alertRuleRepo.List(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to fetch alert rules"}`, http.StatusInternalServerError)
		return
	}
	var matching []models.AlertRule
	for _, rule := range rules {
		if events.MatchesDeviceScope(rule.IncludeDevices, rule.ExcludeDevices, id, device.Hostname, device.Tags) {
			matching = append(matching, rule)
		}
	}
	if matching == nil {
		matching = []models.AlertRule{}
	}
	writeJSON(w, http.StatusOK, matching)
}

func (h *Handlers) UpdateDeviceLocation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body struct {
		Location string `json:"location"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if err := h.devices.UpdateLocation(r.Context(), id, body.Location); err != nil {
		http.Error(w, `{"error":"failed to update location"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"location": body.Location})
}

func (h *Handlers) UpdateDeviceTags(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if body.Tags == nil {
		body.Tags = []string{}
	}
	if err := h.devices.UpdateTags(r.Context(), id, body.Tags); err != nil {
		http.Error(w, `{"error":"failed to update tags"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"tags": body.Tags})
}

func (h *Handlers) DeleteDevice(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	uninstall := r.URL.Query().Get("uninstall") == "true"
	if h.dockerRepo != nil {
		device, err := h.devices.GetByID(r.Context(), id)
		if err != nil || device == nil {
			dockerError(w, 404, "device_not_found")
			return
		}
		auth, sub, name := dockerActor(r)
		if err = h.dockerRepo.Audit(r.Context(), id, "device_delete", "requested", sub, map[string]interface{}{"hostname": device.Hostname, "uninstall": uninstall, "actor_auth": auth, "actor_name": name}); err != nil {
			dockerError(w, 500, "internal")
			return
		}
	}

	// If uninstall requested, try to send uninstall command to connected agent
	if uninstall {
		if ac := h.registry().get(id); ac != nil {
			payload := models.CommandPayload{
				CommandID: uuid.New().String(),
				Action:    "agent_uninstall",
			}
			payloadJSON, _ := json.Marshal(payload)
			ac.Send(agentWSMessage{
				Type: "command",
				Data: payloadJSON,
			})
		}
	}

	if err := h.devices.Delete(r.Context(), id); err != nil {
		slog.Error("failed to delete device", "id", id, "error", err.Error())
		http.Error(w, fmt.Sprintf(`{"error":"failed to delete device: %s"}`, err), http.StatusInternalServerError)
		return
	}
	h.hub.BroadcastDeviceRemoved(id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (h *Handlers) Summary(w http.ResponseWriter, r *http.Request) {
	summary, err := h.devices.Summary(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to get summary"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (h *Handlers) ListEvents(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if limit == 0 {
		limit = 100
	}

	evts, err := h.events.ListAll(r.Context(), limit, offset)
	if err != nil {
		http.Error(w, `{"error":"failed to list events"}`, http.StatusInternalServerError)
		return
	}
	if evts == nil {
		evts = []models.Event{}
	}
	writeJSON(w, http.StatusOK, evts)
}

func (h *Handlers) WebSocket(w http.ResponseWriter, r *http.Request) {
	h.hub.HandleWS(w, r)
}

// GetDeviceContainers returns Docker containers from the latest telemetry.
func (h *Handlers) GetDeviceContainers(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	latest, err := h.telemetry.GetLatestSnapshot(r.Context(), id)
	if err != nil || latest == nil {
		writeJSON(w, http.StatusOK, []models.ContainerInfo{})
		return
	}
	if latest.Data.Docker == nil || !latest.Data.Docker.Available {
		writeJSON(w, http.StatusOK, []models.ContainerInfo{})
		return
	}
	containers := latest.Data.Docker.Containers
	if containers == nil {
		containers = []models.ContainerInfo{}
	}
	writeJSON(w, http.StatusOK, containers)
}

// GetContainerDetail returns a single container from the latest telemetry.
func (h *Handlers) GetContainerDetail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	cid := chi.URLParam(r, "cid")
	latest, err := h.telemetry.GetLatestSnapshot(r.Context(), id)
	if err != nil || latest == nil || latest.Data.Docker == nil {
		http.Error(w, `{"error":"container not found"}`, http.StatusNotFound)
		return
	}
	for _, c := range latest.Data.Docker.Containers {
		if c.ID == cid || c.ShortID == cid {
			writeJSON(w, http.StatusOK, c)
			return
		}
	}
	http.Error(w, `{"error":"container not found"}`, http.StatusNotFound)
}

// GetContainerMetricHistory returns historical CPU/memory metrics for a container.
func (h *Handlers) GetContainerMetricHistory(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	containerName := chi.URLParam(r, "cname")
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = 24
	}
	if hours > 168 {
		hours = 168
	}
	since := time.Now().UTC().Add(-time.Duration(hours) * time.Hour)
	metrics, err := h.containerMetricRepo.GetHistory(r.Context(), deviceID, containerName, since)
	if err != nil {
		http.Error(w, `{"error":"failed to fetch container metrics"}`, http.StatusInternalServerError)
		return
	}
	if metrics == nil {
		metrics = []models.ContainerMetric{}
	}
	writeJSON(w, http.StatusOK, metrics)
}

// GetContainerLogs returns stored log lines for a container.
func (h *Handlers) GetContainerLogs(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	containerID := chi.URLParam(r, "cid")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	if limit > 2000 {
		limit = 2000
	}
	stream := r.URL.Query().Get("stream") // "", "stdout", or "stderr"

	var since *time.Time
	if s := r.URL.Query().Get("since"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			since = &t
		}
	}

	if h.containerLogRepo == nil {
		http.Error(w, `{"error":"container log storage not available"}`, http.StatusServiceUnavailable)
		return
	}

	entries, err := h.containerLogRepo.List(r.Context(), deviceID, containerID, limit, stream, since)
	if err != nil {
		slog.Error("get container logs", "error", err.Error())
		http.Error(w, `{"error":"failed to fetch container logs"}`, http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []models.ContainerLogEntry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

// ReceiveAgentEvent handles self-reported events from agents (e.g. auto-update
// status) and the installer's reinstall notice. The accepted types and replies
// are documented in the README under "Agent events".
func (h *Handlers) ReceiveAgentEvent(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	var agentEvt models.AgentEvent
	if err := json.NewDecoder(r.Body).Decode(&agentEvt); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	// Validate event type
	switch agentEvt.Type {
	case models.EventAgentUpdateAvail, models.EventAgentUpdateStarted,
		models.EventAgentUpdateCompleted, models.EventAgentUpdateFailed:
		// allowed
	case models.EventExtraUpdaterStarted, models.EventExtraUpdaterFinished:
		h.receiveExtraUpdaterEvent(w, r, deviceID, agentEvt)
		return
	case models.EventAgentReinstallStarted:
		// EXPECT-008: the installer's notice. It opens a reinstall record and is never
		// stored as an event. The two server-written reinstall types are not accepted
		// here: they fall to the default and get 400.
		h.receiveReinstallNotice(w, r, deviceID)
		return
	default:
		http.Error(w, `{"error":"unsupported event type"}`, http.StatusBadRequest)
		return
	}

	// EXPECT-002: the server clock is injected, an unknown severity of an
	// agent_update_* event is clamped (AD-015), and a start, completion or failure
	// of this device's own authenticated agent is recognised and attributed before
	// the event is stored (AD-002, AD-004). Since EXPECT-007 (AD-011) the agent's
	// command_id, attempt_id and versions are read for these types, only inside
	// that gate and only as input the Service validates; a repeat of a
	// reference-linked event is answered "duplicate" and not stored (AD-009).
	at := h.clock()
	link := h.linkAgentUpdateEvent(r, deviceID, agentEvt, at)
	e := &models.Event{
		DeviceID:    deviceID,
		Type:        agentEvt.Type,
		Severity:    models.ClampAgentUpdateSeverity(agentEvt.Type, agentEvt.Severity),
		Message:     agentEvt.Message,
		CreatedAt:   at,
		CommandID:   link.CommandID,
		CommandAttr: link.CommandAttr,
	}
	duplicate, err := h.storeAgentUpdateEvent(r, e, link)
	if err != nil {
		slog.Error("create agent event", "error", err.Error())
		http.Error(w, `{"error":"failed to create event"}`, http.StatusInternalServerError)
		return
	}
	if duplicate {
		// EXPECT-007 FR-035: a repeat of a reference-linked event is answered with
		// success and neither stored nor broadcast again.
		writeJSON(w, http.StatusOK, map[string]string{"status": "duplicate"})
		return
	}
	h.hub.BroadcastEvent(e)
	for i := range link.Events {
		h.hub.BroadcastEvent(&link.Events[i])
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ReceiveDockerEvent handles Docker events pushed from agents.
func (h *Handlers) ReceiveDockerEvent(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	var dockerEvt models.DockerEvent
	if err := json.NewDecoder(r.Body).Decode(&dockerEvt); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if !h.dockerEventAllowed(deviceID, &dockerEvt) {
		h.dockerEventResponse(w)
		return
	}
	// Look up hostname for alert scoping
	var dockerHostname string
	if dev, err := h.devices.GetByID(r.Context(), deviceID); err == nil && dev != nil {
		dockerHostname = dev.Hostname
	}

	h.validateDockerEventCommand(r, &dockerEvt)
	// Generate appropriate event
	h.eventGen.CheckDockerEvent(r.Context(), deviceID, dockerHostname, &dockerEvt)

	// Broadcast docker update via WebSocket so dashboards refresh
	h.hub.BroadcastDockerUpdate(deviceID, &dockerEvt)

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(sanitizeDockerOutput(v))
}

// AgentUpdateCheck returns update info for an agent.
// Query params: version, os, arch, arm (optional).
func (h *Handlers) AgentUpdateCheck(w http.ResponseWriter, r *http.Request) {
	agentVer := r.URL.Query().Get("version")
	goos := r.URL.Query().Get("os")
	goarch := r.URL.Query().Get("arch")
	goarm := r.URL.Query().Get("arm")

	if agentVer == "" {
		agentVer = "unknown"
	}
	if goos == "" {
		goos = "linux"
	}
	if goarch == "" {
		goarch = "amd64"
	}

	info := h.updateChecker.AgentUpdateInfo(agentVer, goos, goarch, goarm)
	writeJSON(w, http.StatusOK, info)
}

// ServerUpdateCheck returns update info for the server (dashboard use).
func (h *Handlers) ServerUpdateCheck(w http.ResponseWriter, r *http.Request) {
	info := h.updateChecker.ServerUpdateInfo()
	// Wrap with server host device ID
	resp := struct {
		*updates.UpdateInfo
		ServerHostDeviceID string `json:"server_host_device_id,omitempty"`
	}{UpdateInfo: info}
	if v := h.serverHostID.Load(); v != nil {
		resp.ServerHostDeviceID = v.(string)
	}
	writeJSON(w, http.StatusOK, resp)
}

// extractPrimaryIP finds the first non-loopback IPv4 address from telemetry.
func extractPrimaryIP(data *models.FullTelemetryData) string {
	if data.Network == nil {
		return ""
	}
	for _, iface := range data.Network.Interfaces {
		if iface.State != "UP" || iface.Name == "lo" {
			continue
		}
		for _, ip := range iface.IPv4 {
			if ip == "" {
				continue
			}
			// Strip CIDR suffix for comparison and storage
			bare := ip
			if idx := strings.Index(ip, "/"); idx != -1 {
				bare = ip[:idx]
			}
			parsed := net.ParseIP(bare)
			if parsed == nil || parsed.To4() == nil || parsed.IsLoopback() || parsed.IsUnspecified() {
				continue
			}
			return parsed.String()
		}
	}
	return ""
}

// hasRiotServerContainer checks if telemetry includes a Docker container
// running the rIOt server image.
func hasRiotServerContainer(data *models.FullTelemetryData) bool {
	if data.Docker == nil {
		return false
	}
	for _, c := range data.Docker.Containers {
		img := strings.ToLower(c.Image)
		if strings.Contains(img, "riot-server") {
			return true
		}
	}
	return false
}

// approxSnapshotSize returns the JSON-encoded byte size of the telemetry body.
// Only used to reject obviously-oversized payloads; we intentionally marshal
// the same shape PG will see so the number matches what the INSERT would try
// to ship.
func approxSnapshotSize(data *models.FullTelemetryData) int {
	b, err := json.Marshal(data)
	if err != nil {
		return 0
	}
	return len(b)
}

// snapshotFieldSizes returns the JSON-encoded size of each top-level field so
// the operator can tell which collector blew up. Cheap to compute relative to
// the cost of actually shipping the snapshot.
func snapshotFieldSizes(data *models.FullTelemetryData) map[string]int {
	sizes := map[string]int{}
	add := func(name string, v interface{}) {
		if v == nil {
			return
		}
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		if len(b) > 2 { // skip "null" / "{}"
			sizes[name] = len(b)
		}
	}
	add("system", data.System)
	add("os", data.OS)
	add("cpu", data.CPU)
	add("memory", data.Memory)
	add("disks", data.Disks)
	add("network", data.Network)
	add("updates", data.Updates)
	add("services", data.Services)
	add("processes", data.Procs)
	add("docker", data.Docker)
	add("security", data.Security)
	add("ups", data.UPS)
	add("web_servers", data.WebServers)
	add("usb", data.USB)
	add("hardware", data.Hardware)
	add("cron_jobs", data.CronJobs)
	add("gpu_telemetry", data.GPUTelemetry)
	return sizes
}

// countAutoUpdateContainers reports how many of the given containers are
// covered by at least one enabled auto-update policy — either a stack-level
// policy matching the container's compose project or an individual policy
// matching the container's name. Powers the fleet badge denominator.
func countAutoUpdateContainers(containers []models.ContainerInfo, policies []models.AutoUpdatePolicy) int {
	stacks := make(map[string]struct{})
	names := make(map[string]struct{})
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		key := strings.ToLower(strings.TrimPrefix(p.Target, "/"))
		if p.IsStack {
			stacks[key] = struct{}{}
		} else {
			names[key] = struct{}{}
		}
	}
	if len(stacks) == 0 && len(names) == 0 {
		return 0
	}
	count := 0
	for _, c := range containers {
		if c.Riot != nil && c.Riot.Hide {
			continue
		}
		if proj := strings.ToLower(c.Labels["com.docker.compose.project"]); proj != "" {
			if _, ok := stacks[proj]; ok {
				count++
				continue
			}
		}
		if _, ok := names[strings.ToLower(strings.TrimPrefix(c.Name, "/"))]; ok {
			count++
		}
	}
	return count
}

// isLoopback checks if a remote address is a loopback address.
func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// stripHeavyTelemetry returns a shallow copy of the telemetry data with
// expensive fields removed. The dashboard only needs live metrics (CPU, memory,
// disk usage, service status, container state) for real-time updates — it
// fetches full details on demand. This cuts broadcast JSON from multi-MB to ~KB.
func stripHeavyTelemetry(data *models.FullTelemetryData) *models.FullTelemetryData {
	light := *data // shallow copy

	// Strip fields the dashboard doesn't need in real-time broadcasts
	light.Hardware = nil   // PCI devices, disk drives, serial ports, GPUs (static inventory)
	light.WebServers = nil // Full proxy configs, certs, sites, upstreams
	light.CronJobs = nil   // Cron jobs and systemd timers
	light.Procs = nil      // Process lists (top by CPU/mem)
	light.USB = nil        // USB device inventory

	// Strip per-container heavy fields by creating a slim container list
	if light.Docker != nil && len(light.Docker.Containers) > 0 {
		dockerCopy := *light.Docker
		slimContainers := make([]models.ContainerInfo, len(dockerCopy.Containers))
		for i, c := range dockerCopy.Containers {
			slimContainers[i] = models.ContainerInfo{
				ID:              c.ID,
				ShortID:         c.ShortID,
				Name:            c.Name,
				Image:           c.Image,
				State:           c.State,
				Status:          c.Status,
				Created:         c.Created,
				CPUPercent:      c.CPUPercent,
				MemUsage:        c.MemUsage,
				MemLimit:        c.MemLimit,
				CPULimit:        c.CPULimit,
				HealthStatus:    c.HealthStatus,
				RestartCount:    c.RestartCount,
				RestartPolicy:   c.RestartPolicy,
				Ports:           c.Ports,
				NetworkMode:     c.NetworkMode,
				Labels:          c.Labels,
				UpdateAvailable: c.UpdateAvailable,
				Riot:            c.Riot,
			}
		}
		dockerCopy.Containers = slimContainers
		light.Docker = &dockerCopy
	}

	return sanitizeDockerTelemetry(&light)
}

// RotateKey handles POST /api/v1/devices/{id}/rotate-key.
func (h *Handlers) RotateKey(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	device, err := h.devices.GetByID(r.Context(), id)
	if err != nil || device == nil {
		http.Error(w, `{"error":"device not found"}`, http.StatusNotFound)
		return
	}

	// Delete old keys
	if err := h.devices.DeleteAPIKeysByDevice(r.Context(), id); err != nil {
		slog.Error("rotate key: delete old keys", "error", err.Error())
		http.Error(w, `{"error":"failed to rotate key"}`, http.StatusInternalServerError)
		return
	}

	// Generate and store new key
	newKey := generateAPIKey()
	if err := h.devices.StoreAPIKey(r.Context(), newKey, id); err != nil {
		slog.Error("rotate key: store new key", "error", err.Error())
		http.Error(w, `{"error":"failed to store new key"}`, http.StatusInternalServerError)
		return
	}

	slog.Info("api key rotated", "device", id)
	writeJSON(w, http.StatusOK, map[string]string{
		"api_key":   newKey,
		"device_id": id,
	})
}

func generateAPIKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return "riot_" + hex.EncodeToString(b)
}

// ServerCert returns the server's public TLS certificate and fingerprint.
// Only has content when TLS mode is self-signed.
func (h *Handlers) ServerCert(w http.ResponseWriter, r *http.Request) {
	tlsMode, _ := h.adminRepo.GetConfig(r.Context(), "tls_mode")
	if tlsMode != "self-signed" {
		writeJSON(w, http.StatusOK, map[string]string{
			"cert_pem":    "",
			"fingerprint": "",
		})
		return
	}

	certPEM, _, err := h.adminRepo.GetServerTLSCert(r.Context())
	if err != nil || certPEM == "" {
		writeJSON(w, http.StatusOK, map[string]string{
			"cert_pem":    "",
			"fingerprint": "",
		})
		return
	}

	// Compute SHA256 fingerprint of the DER certificate
	block, _ := pem.Decode([]byte(certPEM))
	fingerprint := ""
	if block != nil {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err == nil {
			hash := sha256.Sum256(cert.Raw)
			fingerprint = fmt.Sprintf("SHA256:%s", hex.EncodeToString(hash[:]))
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"cert_pem":    certPEM,
		"fingerprint": fingerprint,
	})
}

// GetRegistrationKey returns the current registration key setting.
func (h *Handlers) GetRegistrationKey(w http.ResponseWriter, r *http.Request) {
	key, _ := h.adminRepo.GetConfig(r.Context(), "registration_key")
	writeJSON(w, http.StatusOK, map[string]string{
		"registration_key": key,
	})
}

// SetRegistrationKey updates the registration key (empty = open registration).
func (h *Handlers) SetRegistrationKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RegistrationKey string `json:"registration_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if err := h.adminRepo.SetConfig(r.Context(), "registration_key", body.RegistrationKey); err != nil {
		slog.Error("set registration key", "error", err.Error())
		http.Error(w, `{"error":"failed to save registration key"}`, http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// DeviceSummary generates and returns a Markdown inventory summary for the given device.
// It uses the most recent telemetry snapshot available for the device.
//
// GET /api/v1/devices/{id}/summary
// Responses:
//
//	200 OK — text/markdown; charset=utf-8 with Content-Disposition attachment header
//	404 Not Found — device not found or no telemetry data available
//	500 Internal Server Error — template rendering failure
func (h *Handlers) DeviceSummary(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	device, err := h.devices.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, `{"error":"device not found"}`, http.StatusNotFound)
		return
	}

	snapshot, err := h.telemetry.GetLatestSnapshot(r.Context(), id)
	if err != nil {
		http.Error(w, `{"error":"no telemetry data available"}`, http.StatusNotFound)
		return
	}

	if snapshot != nil {
		copy := *snapshot
		copy.Data = *sanitizeDockerTelemetry(&snapshot.Data)
		snapshot = &copy
	}
	generated := h.clock()
	markdown, err := devicesummary.Render(device, snapshot, generated, h.zone())
	if err != nil {
		slog.Error("render device summary", "device_id", id, "error", err.Error())
		http.Error(w, `{"error":"failed to generate summary"}`, http.StatusInternalServerError)
		return
	}

	// SEC-001: Sanitize hostname for Content-Disposition — only ASCII alphanumeric,
	// hyphens, and underscores. Replace any other character with underscore.
	safeHostname := sanitizeFilename(device.Hostname)
	dateStr := models.FormatDisplayDate(generated, h.zone())
	filename := fmt.Sprintf("%s-summary-%s.md", safeHostname, dateStr)

	// Quote the filename per RFC 6266 to handle any edge cases.
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, markdown)
}

// sanitizeFilename replaces any character that is not ASCII alphanumeric, a hyphen,
// or an underscore with an underscore, then trims any leading/trailing underscores.
// If the result is empty (e.g., all-special-char hostname), returns "device" as a
// safe fallback. This prevents Content-Disposition header injection via hostile
// hostnames (SEC-001).
func sanitizeFilename(name string) string {
	var b strings.Builder
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteRune(c)
		} else {
			b.WriteRune('_')
		}
	}
	result := strings.Trim(b.String(), "_")
	if result == "" {
		return "device"
	}
	return result
}
