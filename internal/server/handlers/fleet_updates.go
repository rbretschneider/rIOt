package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/updatesview"
)

// fleetUpdatesTimeout is the budget of one GET /api/v1/fleet/updates request
// (PATCH-DASH-001 AD-009).
const fleetUpdatesTimeout = 5 * time.Second

// FleetUpdates handles GET /api/v1/fleet/updates: every host with its package
// state, the reasons for it, its action availability and its outdated items.
// ?device=<id> limits it to one host; an unknown ID is 404.
//
// Two statements serve it: GetFleetUpdateInputs reads the device rows and the
// allowlisted parts of the newest updates and Docker sections, and
// RecentUpdateCommands reads the newest os_update and Check now facts. The
// numbers are built by updatesview.Build alone, so the tiles and the table of
// the dashboard, which sum the same items, cannot disagree (AD-009). Any
// failure answers 500: there are no partial numbers.
//
// IMPORTANT: This handler MUST NOT call GetAllLatestSnapshots or
// GetAllLatestSummaries; the projected GetFleetUpdateInputs is the only
// telemetry read (spy test in fleet_updates_test.go).
func (h *Handlers) FleetUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), fleetUpdatesTimeout)
	defer cancel()
	now := h.clock()
	deviceID := r.URL.Query().Get("device")

	inputs, err := h.telemetry.GetFleetUpdateInputs(ctx, deviceID)
	if err != nil {
		slog.Error("fleet updates: read inputs", slog.String("err", err.Error()))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to get updates"})
		return
	}
	if deviceID != "" && len(inputs) == 0 {
		dockerError(w, http.StatusNotFound, "device_not_found")
		return
	}

	var facts map[string]db.UpdateCommandFacts
	if h.commandRepo != nil {
		if facts, err = h.commandRepo.RecentUpdateCommands(ctx, now.Add(-updatesview.CheckInterval)); err != nil {
			slog.Error("fleet updates: read recent commands", slog.String("err", err.Error()))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to get updates"})
			return
		}
	}

	hosts := make([]updatesview.HostInput, 0, len(inputs))
	for _, in := range inputs {
		host := updatesview.HostInput{
			DeviceID: in.DeviceID, Hostname: in.Hostname, Status: in.Status,
			OSFamily: in.OSFamily, OSName: in.OSName, AgentVersion: in.AgentVersion, AutoPatch: in.AutoPatch,
			UpdatesAt: in.UpdatesAt, Updates: in.Updates,
			Containers: updatesview.Containers{
				OutdatedTotal: in.Containers.OutdatedTotal, Unchecked: in.Containers.Unchecked,
			},
		}
		for _, c := range in.Containers.Outdated {
			host.Containers.Outdated = append(host.Containers.Outdated, updatesview.Container{ID: c.ID, Name: c.Name, Image: c.Image})
		}
		if f, ok := facts[in.DeviceID]; ok {
			host.LastCheckAt = f.CheckAt
			if f.Run != nil {
				host.Run = &updatesview.RunFact{Mode: f.Run.Mode, Status: f.Run.Status, Step: f.Run.Step}
			}
		}
		hosts = append(hosts, host)
	}

	opts := updatesview.Options{AutoPatchOn: h.autoPatchOn(ctx)}
	if h.updateChecker != nil {
		opts.LatestAgent = func(agentVersion string) (string, bool) {
			info := h.updateChecker.AgentUpdateInfo(agentVersion, "", "", "")
			return info.LatestVersion, info.UpdateAvail && info.LatestVersion != ""
		}
	}
	writeJSON(w, http.StatusOK, updatesview.Build(now, hosts, opts))
}

// autoPatchOn reports whether the server's automatic OS patching is switched
// on. A configuration that cannot be read counts as off, as in the automation
// code itself.
func (h *Handlers) autoPatchOn(ctx context.Context) bool {
	mode := h.loadAutomationConfig(ctx).OSPatch.Mode
	return mode == "anytime" || mode == "window"
}
