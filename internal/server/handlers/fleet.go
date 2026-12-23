package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/commands"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
)

// PatchStatus handles GET /api/v1/fleet/patch-status.
// Returns pending update details per device from latest telemetry.
// Use ?detail=true to include the full package list per device.
// Use ?all=true to return one row for every registered device, including
// fully patched and offline ones; without it only devices with pending updates
// or a reboot requirement are returned. Each row carries the per-host patch
// badge when the device is registered.
func (h *Handlers) PatchStatus(w http.ResponseWriter, r *http.Request) {
	summaries, err := h.telemetry.GetAllLatestSummaries(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to get telemetry"}`, http.StatusInternalServerError)
		return
	}

	all := r.URL.Query().Get("all") == "true"
	detail := r.URL.Query().Get("detail") == "true"

	// Registered devices: hostname and the per-device auto-patch flag.
	devices, devicesErr := h.devices.List(r.Context())
	if devicesErr != nil && all {
		http.Error(w, `{"error":"failed to list devices"}`, http.StatusInternalServerError)
		return
	}
	registered := make(map[string]models.Device, len(devices))
	for _, d := range devices {
		registered[d.ID] = d
	}

	type devicePatchInfo struct {
		DeviceID         string                 `json:"device_id"`
		Hostname         string                 `json:"hostname"`
		PendingUpdates   int                    `json:"pending_updates"`
		SecurityCount    int                    `json:"security_count"`
		RebootClassCount int                    `json:"reboot_class_count"`
		RebootRequired   bool                   `json:"reboot_required"`
		PackageManager   string                 `json:"package_manager,omitempty"`
		Updates          []models.PendingUpdate `json:"updates,omitempty"`
		// REBOOT-ETA-001 additive fields. The first three are server-wide
		// (identical on every row); AllowReboot is the device's self-reported
		// flag and is display-only (never read by any dispatch/gating path).
		OSPatchMode     string     `json:"os_patch_mode,omitempty"`
		NextWindowStart *time.Time `json:"next_window_start,omitempty"`
		CooldownMinutes int        `json:"os_patch_cooldown_minutes,omitempty"`
		AllowReboot     *bool      `json:"allow_reboot,omitempty"`
		// UpdatesAt is when the update data on this row was reported.
		UpdatesAt *time.Time `json:"updates_at,omitempty"`
		// PatchBadge is the display-only per-host badge; see computePatchBadge.
		PatchBadge *patchBadge `json:"patch_badge,omitempty"`
		// ListsFreshness is the normalized apt package-list freshness (fresh,
		// stale or unknown), always present. Display-only (PATCH-FLOW-001 AD-011).
		ListsFreshness string `json:"lists_freshness"`
		// ExtraUpdaters are the entries with an update waiting, at most eight
		// (EXTRA-UPD-001 FR-053). Absent when none is pending. Display-only.
		ExtraUpdaters []models.ExtraUpdater `json:"extra_updaters,omitempty"`
	}

	// Computed once per request, not per device. time.Now() lives here at the
	// composition root; the window computation itself takes an injected clock.
	cfg := h.loadAutomationConfig(r.Context())
	now := h.clock()
	var nextStart *time.Time
	if t, ok := nextMaintenanceWindowStart(cfg.OSPatch, now); ok {
		nextStart = &t
	}

	// Latest finished os_update per device, in one query. A missing repository
	// or a failing query means no outcomes; the badge still renders.
	var lastRuns map[string]models.Command
	if h.commandRepo != nil {
		if lastRuns, err = h.commandRepo.LatestFinishedOSUpdates(r.Context()); err != nil {
			slog.Warn("patch-status: latest os_update outcomes unavailable", "error", err.Error())
			lastRuns = nil
		}
	}

	build := func(deviceID string, s *db.SnapshotSummary) devicePatchInfo {
		info := devicePatchInfo{
			DeviceID:        deviceID,
			Hostname:        registered[deviceID].Hostname,
			OSPatchMode:     cfg.OSPatch.Mode,
			NextWindowStart: nextStart,
			CooldownMinutes: cfg.OSPatch.CooldownMinutes,
		}
		var updates *models.UpdateInfo
		if s != nil {
			updates = s.Updates
		}
		info.ListsFreshness = updates.Freshness()
		if updates != nil {
			info.PendingUpdates = updates.PendingUpdates
			info.SecurityCount = updates.PendingSecurityCount
			info.RebootClassCount = updates.PendingRebootClassCount
			info.RebootRequired = updates.RebootRequired
			info.AllowReboot = updates.AllowReboot
			info.UpdatesAt = s.UpdatesAt
			info.ExtraUpdaters = pendingExtraUpdaters(updates)
			if detail {
				info.PackageManager = updates.PackageManager
				info.Updates = updates.Updates
			}
		}
		if dev, ok := registered[deviceID]; ok {
			in := patchBadgeInput{
				AutoPatch:            dev.AutoPatch,
				OSPatch:              cfg.OSPatch,
				Updates:              updates,
				UpdatesAt:            info.UpdatesAt,
				AgentFactsMinVersion: patchFactsMinAgentVersion,
				Zone:                 h.zone(),
			}
			if run, ok := lastRuns[deviceID]; ok {
				in.LastRun = &run
			}
			badge := computePatchBadge(in, now)
			info.PatchBadge = &badge
		}
		return info
	}

	result := make([]devicePatchInfo, 0, len(summaries))
	if all {
		byDevice := make(map[string]*db.SnapshotSummary, len(summaries))
		for i := range summaries {
			byDevice[summaries[i].DeviceID] = &summaries[i]
		}
		ids := make([]string, 0, len(registered))
		for id := range registered {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			hi, hj := strings.ToLower(registered[ids[i]].Hostname), strings.ToLower(registered[ids[j]].Hostname)
			if hi != hj {
				return hi < hj
			}
			return ids[i] < ids[j]
		})
		for _, id := range ids {
			result = append(result, build(id, byDevice[id]))
		}
		writeJSON(w, http.StatusOK, result)
		return
	}

	for i := range summaries {
		s := &summaries[i]
		// Include a device when it has pending packages OR a standing reboot
		// requirement. A fully-patched device awaiting only a reboot has
		// PendingUpdates == 0 but RebootRequired == true; without this it was
		// dropped entirely, so the fleet reboot indicator and its ETA tooltip
		// never rendered (REBOOT-ETA-001 follow-up).
		// A host whose only waiting update is an extra updater (DietPi) is listed
		// too (EXTRA-UPD-001 FR-053).
		if s.Updates != nil && (s.Updates.PendingUpdates > 0 || s.Updates.RebootRequired || len(pendingExtraUpdaters(s.Updates)) > 0) {
			result = append(result, build(s.DeviceID, s))
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// pendingExtraUpdaters returns the extra-updater entries that have an update
// waiting. The decoder already bounded the list to eight entries.
func pendingExtraUpdaters(u *models.UpdateInfo) []models.ExtraUpdater {
	if u == nil {
		return nil
	}
	var out []models.ExtraUpdater
	for _, e := range u.ExtraUpdaters {
		if e.Pending() && len(out) < models.MaxExtraUpdaters {
			out = append(out, e)
		}
	}
	return out
}

// AgentVersionSummary handles GET /api/v1/fleet/agent-versions.
func (h *Handlers) AgentVersionSummary(w http.ResponseWriter, r *http.Request) {
	versions, err := h.devices.AgentVersionSummary(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to get version summary"}`, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, versions)
}

// BulkUpdateAgents handles POST /api/v1/fleet/bulk-update.
// Sends agent_update command to all online devices with a specific version.
// Devices that already have an in-flight host action are counted in conflicts.
func (h *Handlers) BulkUpdateAgents(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.Version == "" {
		http.Error(w, `{"error":"version is required"}`, http.StatusBadRequest)
		return
	}

	devices, err := h.devices.ListByVersion(r.Context(), req.Version)
	if err != nil {
		http.Error(w, `{"error":"failed to list devices"}`, http.StatusInternalServerError)
		return
	}

	var tally dispatchTally
	manual := 0
	for _, d := range devices {
		// AGENT-UPDATE-001: a manual device gets no command, online or not, and is
		// counted here instead of in skipped.
		if d.ManualUpdate {
			manual++
			continue
		}
		if d.Status != models.DeviceStatusOnline {
			tally.skipped++
			continue
		}
		// The command records the logged-in operator, so the dashboard and the
		// events can say who started it (EXPECT-001 AD-016, FR-018).
		tally.dispatch(r.Context(), h,
			dockerDispatchRequest(r, d.ID, models.ActionAgentUpdate, map[string]interface{}{}),
			"bulk update: dispatch command")
	}

	slog.Info("bulk agent update", "version", req.Version, "sent", tally.sent, "queued", tally.queued,
		"skipped", tally.skipped, "conflicts", tally.conflicts, "manual", manual)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"sent":      tally.sent,
		"queued":    tally.queued,
		"skipped":   tally.skipped,
		"conflicts": tally.conflicts,
		"total":     len(devices),
		"manual":    manual,
	})
}

// dispatchTally counts the outcomes of a fleet-wide dispatch loop.
type dispatchTally struct {
	sent, queued, skipped, conflicts int
}

// dispatch creates one command through the command service and counts it as
// sent (delivered over the agent WebSocket), queued, a conflict (the device
// already has an in-flight command on that target) or skipped (error).
func (t *dispatchTally) dispatch(ctx context.Context, h *Handlers, req commands.DispatchRequest, errMsg string) {
	res, err := h.cmdSvc().Dispatch(ctx, req)
	switch {
	case err != nil:
		slog.Error(errMsg, "device", req.DeviceID, "error", err.Error())
		t.skipped++
	case res.Conflict != nil:
		t.conflicts++
	case models.CommandState(res.Command.Status) == models.CommandDispatched:
		t.sent++
	default:
		t.queued++
	}
}

// maxBulkPatchBody bounds the bulk-patch body, whose largest valid form is one
// short key and value.
const maxBulkPatchBody = 4 << 10

// bulkPatchMode reads the body of bulk-patch (PATCH-DASH-001 AD-008, SEC-019).
// The only valid bodies are an empty object, which means full, and an object
// whose one key is exactly mode with a known string value. A misspelt key, an
// extra key, null, or a mode that is not a string from the list is refused, so
// a typo can never patch the whole fleet. An empty mode means full. The whole
// body is parsed, so text after the object is refused too.
func bulkPatchMode(body io.Reader) (string, bool) {
	data, err := io.ReadAll(body)
	if err != nil {
		return "", false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return "", false
	}
	if len(fields) == 0 {
		return models.OSUpdateModeFull, true
	}
	raw, ok := fields[models.ParamMode]
	if !ok || len(fields) != 1 {
		return "", false
	}
	var value interface{}
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	mode, isString := value.(string)
	if !isString {
		return "", false
	}
	if mode == "" {
		return models.OSUpdateModeFull, true
	}
	if !models.IsOSUpdateMode(mode) || models.IsNewOSUpdateMode(mode) {
		return "", false
	}
	return mode, true
}

// BulkPatchDevices handles POST /api/v1/fleet/bulk-patch.
// Sends os_update command to online devices that have pending OS patches.
func (h *Handlers) BulkPatchDevices(w http.ResponseWriter, r *http.Request) {
	mode, ok := bulkPatchMode(http.MaxBytesReader(w, r.Body, maxBulkPatchBody))
	if !ok {
		dockerError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	// Get lightweight telemetry summaries to find devices with pending patches
	summaries, err := h.telemetry.GetAllLatestSummaries(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to get telemetry"}`, http.StatusInternalServerError)
		return
	}
	needsPatch := make(map[string]bool, len(summaries))
	for _, s := range summaries {
		// Apt updates, or an extra updater that would really be applied (status
		// update_available and readiness enabled; EXTRA-UPD-001 D-7). The command
		// service stamps the extended budget itself.
		if s.Updates != nil && (s.Updates.PendingUpdates > 0 || hasEnabledPendingExtra(s.Updates)) {
			needsPatch[s.DeviceID] = true
		}
	}

	devices, err := h.devices.List(r.Context())
	if err != nil {
		http.Error(w, `{"error":"failed to list devices"}`, http.StatusInternalServerError)
		return
	}

	var tally dispatchTally
	for _, d := range devices {
		if !needsPatch[d.ID] || d.Status != models.DeviceStatusOnline {
			tally.skipped++
			continue
		}
		tally.dispatch(r.Context(), h,
			dockerDispatchRequest(r, d.ID, models.ActionOSUpdate, map[string]interface{}{"mode": mode}),
			"bulk patch: dispatch command")
	}

	slog.Info("bulk patch", "mode", mode, "sent", tally.sent, "queued", tally.queued,
		"skipped", tally.skipped, "conflicts", tally.conflicts)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"sent":      tally.sent,
		"queued":    tally.queued,
		"skipped":   tally.skipped,
		"conflicts": tally.conflicts,
		"total":     len(devices),
	})
}
