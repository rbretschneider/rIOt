package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/updatesview"
)

// errNoSuchDevice is returned by checkNowRefusal for a device the server does not
// know.
var errNoSuchDevice = errors.New("device not found")

// refusalStatus is the HTTP status of each host-level refusal (ADD 6.3).
func refusalStatus(code string) int {
	switch code {
	case models.RefusedPatchingOff:
		return http.StatusForbidden
	case models.RefusedCheckTooSoon:
		return http.StatusTooManyRequests
	default:
		return http.StatusUnprocessableEntity
	}
}

// writeRefusal answers a refused patch action: {"error":"<message>","code":"<code>"}
// and, for R7, a Retry-After header in whole seconds.
func writeRefusal(w http.ResponseWriter, a updatesview.Action) {
	if a.RetryAfterS > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(a.RetryAfterS))
	}
	writeJSON(w, refusalStatus(a.Code), map[string]string{"error": a.Message, "code": a.Code})
}

// checkNowRefusal decides Check now for one device with the same function that
// builds the page (updatesview.ComputeActions through ActionInputFor), so the
// button and the endpoint cannot disagree. It returns nil when the action may be
// started, errNoSuchDevice for an unknown device, and any read error as is: a
// fault answers 500, it never lets a command through unchecked.
func (h *Handlers) checkNowRefusal(ctx context.Context, deviceID string) (*updatesview.Action, error) {
	return h.actionRefusal(ctx, deviceID, func(a updatesview.Actions) updatesview.Action { return a.Check })
}

// securityOnlyRefusal is checkNowRefusal for Security only.
func (h *Handlers) securityOnlyRefusal(ctx context.Context, deviceID string) (*updatesview.Action, error) {
	return h.actionRefusal(ctx, deviceID, func(a updatesview.Actions) updatesview.Action { return a.SecurityOnly })
}

func (h *Handlers) actionRefusal(ctx context.Context, deviceID string, pick func(updatesview.Actions) updatesview.Action) (*updatesview.Action, error) {
	ctx, cancel := context.WithTimeout(ctx, fleetUpdatesTimeout)
	defer cancel()
	now := h.clock()
	inputs, err := h.telemetry.GetFleetUpdateInputs(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, errNoSuchDevice
	}
	in := inputs[0]
	host := updatesview.HostInput{DeviceID: in.DeviceID, Status: in.Status, UpdatesAt: in.UpdatesAt, Updates: in.Updates}
	if h.commandRepo != nil {
		var facts map[string]db.UpdateCommandFacts
		if facts, err = h.commandRepo.RecentUpdateCommands(ctx, now); err != nil {
			return nil, err
		}
		if f, ok := facts[in.DeviceID]; ok {
			host.LastCheckAt = f.CheckAt
		}
	}
	decided := pick(updatesview.ComputeActions(updatesview.ActionInputFor(host), now))
	if decided.Available {
		return nil, nil
	}
	return &decided, nil
}

// vetCheckNow handles everything a Check now request needs before it is
// dispatched. It writes the answer and returns false when the request ends here.
// The body has exactly the keys action, params and confirm_host and no
// parameters; the host-level refusals follow in the order of ADD 6.3.
func (h *Handlers) vetCheckNow(w http.ResponseWriter, r *http.Request, deviceID string, body []byte, params map[string]interface{}) bool {
	if !exactTopLevelKeys(body) || len(params) != 0 {
		dockerError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	refusal, err := h.checkNowRefusal(r.Context(), deviceID)
	switch {
	case errors.Is(err, errNoSuchDevice):
		dockerError(w, http.StatusNotFound, "device_not_found")
		return false
	case err != nil:
		slog.Error("check now: cannot decide", "device_id", deviceID, "error", err.Error())
		http.Error(w, `{"error":"failed to create command"}`, http.StatusInternalServerError)
		return false
	case refusal != nil:
		writeRefusal(w, *refusal)
		return false
	}
	return true
}

// vetSecurityOnly handles everything a Security only request needs before it is
// dispatched, as vetCheckNow does for Check now. The body has exactly the keys
// action, params and confirm_host, and the params are exactly {"mode":"security_only"}:
// no reboot, extra-updater or package key (the agent refuses them too).
func (h *Handlers) vetSecurityOnly(w http.ResponseWriter, r *http.Request, deviceID string, body []byte, params map[string]interface{}) bool {
	if !exactTopLevelKeys(body) || len(params) != 1 || params[models.ParamMode] != models.OSUpdateModeSecurityOnly {
		dockerError(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	refusal, err := h.securityOnlyRefusal(r.Context(), deviceID)
	switch {
	case errors.Is(err, errNoSuchDevice):
		dockerError(w, http.StatusNotFound, "device_not_found")
		return false
	case err != nil:
		slog.Error("security only: cannot decide", "device_id", deviceID, "error", err.Error())
		http.Error(w, `{"error":"failed to create command"}`, http.StatusInternalServerError)
		return false
	case refusal != nil:
		writeRefusal(w, *refusal)
		return false
	}
	return true
}
