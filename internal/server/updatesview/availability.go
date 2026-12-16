package updatesview

import (
	"fmt"
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// CheckInterval is the shortest gap between two Check now runs on one host
// (FR-046, DR-13).
const CheckInterval = 10 * time.Minute

// Refusal codes of the host-level rules (ADD 6.3). The request-level refusals
// R8, R10, R17 and R6 depend on the request and are not decided here.
const (
	CodePatchingOff     = "refused_patching_off"   // R1
	CodeAgentTooOld     = "refused_agent_too_old"  // R2
	CodeHelperTooOld    = "refused_helper_too_old" // R3
	CodeNotApt          = "refused_not_apt"        // R4
	CodeOffline         = "refused_offline"        // R5
	CodeCheckTooSoon    = "refused_check_too_soon" // R7
	messagePatchingOff  = "Patching is turned off on this agent (commands.allow_patching: false)."
	messageAgentTooOld  = "The agent must be updated to use this action."
	messageHelperTooOld = "The maintenance helper on this host is too old. Re-run install.sh as root on this host."
	messageNotApt       = "This action is only supported on apt hosts."
	messageOffline      = "This host is offline."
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
	// LastCheckAt is when the newest Check now that ran or may run was created,
	// nil when there is none inside CheckInterval.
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
	case !supportsAction(*in.PatchActions, action):
		return refuse(CodeHelperTooOld, messageHelperTooOld)
	case in.AllowPatching != nil && !*in.AllowPatching:
		return refuse(CodePatchingOff, messagePatchingOff)
	}
	if action == models.PatchActionCheck && in.LastCheckAt != nil {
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
