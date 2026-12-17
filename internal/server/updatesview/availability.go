package updatesview

import (
	"fmt"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// CheckInterval is the shortest gap between two Check now runs on one host; root
// enforces the same number (maintenance.CheckInterval, tested equal)
// (FR-046, DR-13).
const CheckInterval = 10 * time.Minute

// Refusal codes of the host-level rules (ADD 6.3). They are the models constants,
// so the server, the agent and the dashboard cannot drift apart. The
// request-level refusals R8, R10, R17 and R6 depend on the request and are not
// decided here.
const (
	CodePatchingOff  = models.RefusedPatchingOff  // R1
	CodeAgentTooOld  = models.RefusedAgentTooOld  // R2
	CodeHelperTooOld = models.RefusedHelperTooOld // R3
	CodeNotApt       = models.RefusedNotApt       // R4
	CodeOffline      = models.RefusedOffline      // R5
	CodeCheckTooSoon = models.RefusedCheckTooSoon // R7
)

var (
	messagePatchingOff  = models.RefusalMessage(models.RefusedPatchingOff, 0, nil)
	messageAgentTooOld  = models.RefusalMessage(models.RefusedAgentTooOld, 0, nil)
	messageHelperTooOld = models.RefusalMessage(models.RefusedHelperTooOld, 0, nil)
	messageNotApt       = models.RefusalMessage(models.RefusedNotApt, 0, nil)
	messageOffline      = models.RefusalMessage(models.RefusedOffline, 0, nil)
)

// Action is whether one new patch action may be started on a host right now,
// and if not, why. Code and Message are set exactly when Available is false.
type Action struct {
	Available   bool   `json:"available"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
	RetryAfterS int    `json:"retry_after_s,omitempty"`
}

// Actions is the availability of the three new patch actions of one host.
type Actions struct {
	SecurityOnly Action `json:"security_only"`
	Selected     Action `json:"selected"`
	Check        Action `json:"check"`
}

// ActionInput is what the host-level refusals are decided from.
type ActionInput struct {
	// DeviceStatus is the device record's status; only "offline" refuses (R5).
	DeviceStatus string
	// PackageManager is the last known one, "" when no report is stored.
	PackageManager string
	// PatchActions is updates.patch_actions of the last report: nil for an old
	// agent (R2), a list for a new one (R3 for each action not in it).
	PatchActions *models.PatchActionList
	// AllowPatching is the agent's own commands.allow_patching, nil when it does
	// not report it. Only an explicit false refuses (R1).
	AllowPatching *bool
	// LastCheckAt is when the newest Check now that ran or may run ended (now for an unfinished one),
	// nil when there is none in the lookback window.
	LastCheckAt *time.Time
}

// ComputeActions applies the host-level refusals in the order of ADD 6.3: R5,
// R4, R2, R3, R1, and for Check now R7. The same function is what the command
// endpoint uses to refuse, so a button and the API cannot disagree.
func ComputeActions(in ActionInput, now time.Time) Actions {
	return Actions{
		SecurityOnly: actionFor(in, models.PatchActionSecurityOnly, now),
		Selected:     actionFor(in, models.PatchActionSelected, now),
		Check:        actionFor(in, models.PatchActionCheck, now),
	}
}

func actionFor(in ActionInput, action string, now time.Time) Action {
	refuse := func(code, message string) Action { return Action{Code: code, Message: message} }
	switch {
	case in.DeviceStatus == string(models.DeviceStatusOffline):
		return refuse(CodeOffline, messageOffline)
	case in.PackageManager != "apt":
		return refuse(CodeNotApt, messageNotApt)
	case in.PatchActions == nil:
		return refuse(CodeAgentTooOld, messageAgentTooOld)
	case !supportsAction(*in.PatchActions, action) && agentLacksAction(*in.PatchActions, action):
		return refuse(CodeAgentTooOld, messageAgentTooOld)
	case !supportsAction(*in.PatchActions, action):
		return refuse(CodeHelperTooOld, messageHelperTooOld)
	case in.AllowPatching != nil && !*in.AllowPatching:
		return refuse(CodePatchingOff, messagePatchingOff)
	}
	// A last end that lies CheckInterval or more ahead of this clock comes from a clock that was
	// set back; it must not block for hours. Root enforces its own rule either way (AD-007).
	if action == models.PatchActionCheck && in.LastCheckAt != nil && in.LastCheckAt.Sub(now) < CheckInterval {
		if wait := in.LastCheckAt.Add(CheckInterval).Sub(now); wait > 0 {
			seconds := int((wait + time.Second - 1) / time.Second)
			minutes := (seconds + 59) / 60
			unit := "minutes"
			if minutes == 1 {
				unit = "minute"
			}
			refused := refuse(CodeCheckTooSoon, fmt.Sprintf("Checked recently. Try again in %d %s.", minutes, unit))
			refused.RetryAfterS = seconds
			return refused
		}
	}
	return Action{Available: true}
}

func supportsAction(list models.PatchActionList, action string) bool {
	for _, a := range list {
		if a == action {
			return true
		}
	}
	return false
}

// agentLacksAction tells an agent that does not have the code for Security only from
// a helper that does not accept it (PATCH-DASH-001 slice 9). A new agent whose helper
// answered with other actions adds the marker agent_security_only; a slice 6 agent
// lists only check and has no marker. An empty list stays "old helper", as before.
func agentLacksAction(list models.PatchActionList, action string) bool {
	if action != models.PatchActionSecurityOnly || len(list) == 0 {
		return false
	}
	return !supportsAction(list, models.PatchActionAgentSecurityOnly)
}
