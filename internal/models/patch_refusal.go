package models

import (
	"fmt"
	"strings"
)

// Refusal codes and messages of the new patch actions (PATCH-DASH-001 ADD 6.3,
// FRD section 6). A code travels in commands.step as "refused_<reason>"; the
// message is what the owner reads. Slice 8 defines the codes that only root
// decides in internal/maintenance (aptplan.go); a test there compares them with
// these strings once both slices are merged.
const (
	RefusedPatchingOff       = "refused_patching_off"         // R1
	RefusedAgentTooOld       = "refused_agent_too_old"        // R2
	RefusedHelperTooOld      = "refused_helper_too_old"       // R3
	RefusedNotApt            = "refused_not_apt"              // R4
	RefusedOffline           = "refused_offline"              // R5
	RefusedBusy              = "refused_busy"                 // R6 from root
	RefusedCheckTooSoon      = "refused_check_too_soon"       // R7
	RefusedInvalidSelection  = "refused_invalid_selection"    // R8
	RefusedNotUpgradable     = "refused_not_upgradable"       // R9
	RefusedHeldOrRebootClass = "refused_held_or_reboot_class" // R10
	RefusedNeedsOthers       = "refused_needs_other_packages" // R11
	RefusedRemovalDowngrade  = "refused_removal_or_downgrade" // R12
	RefusedSecurityUnknown   = "refused_security_set_unknown" // R13
	RefusedPackageStateBroke = "refused_package_state_broken" // R14
	RefusedRefreshFailed     = "refused_refresh_failed"       // R15
	RefusedPlanUnverified    = "refused_plan_unverified"      // R16
	RefusedIncompleteFamily  = "refused_incomplete_family"    // R17
	RefusedRunLimit          = "refused_run_limit"            // R18
)

// MaxRefusalNames is how many names a message lists before "and N more".
const MaxRefusalNames = 10

var refusalMessages = map[string]string{
	RefusedPatchingOff:       "Patching is turned off on this agent (commands.allow_patching: false).",
	RefusedAgentTooOld:       "The agent must be updated to use this action.",
	RefusedHelperTooOld:      "The maintenance helper on this host is too old. Re-run install.sh as root on this host.",
	RefusedNotApt:            "This action is only supported on apt hosts.",
	RefusedOffline:           "This host is offline.",
	RefusedBusy:              "Nothing was installed. Another package operation is running on this host.",
	RefusedInvalidSelection:  "The package selection is not valid.",
	RefusedNotUpgradable:     "Nothing was installed. Not upgradable right now: %s. Refresh the page and select again.",
	RefusedHeldOrRebootClass: "Nothing was installed. Held or kernel/GPU packages cannot be selected: %s.",
	RefusedNeedsOthers:       "Nothing was installed. This also needs: %s. Select them too, or use Patch everything.",
	RefusedRemovalDowngrade:  "Nothing was installed. The change would remove or downgrade: %s.",
	RefusedSecurityUnknown:   "Nothing was installed. rIOt could not prove which updates are security updates on this host.",
	RefusedPackageStateBroke: "Nothing was installed. The package state needs repair. Use Repair package state first. If that is not enough, use Patch everything.",
	RefusedRefreshFailed:     "Nothing was installed. The package lists could not be refreshed.",
	RefusedPlanUnverified:    "Nothing was installed. The planned change could not be verified.",
	RefusedIncompleteFamily:  "Nothing was installed. %s packages must be upgraded together. Use Patch everything.",
}

// IsRefusalCode reports whether code is one of the closed refusal codes.
func IsRefusalCode(code string) bool {
	switch code {
	case RefusedCheckTooSoon, RefusedRunLimit:
		return true
	}
	_, ok := refusalMessages[code]
	return ok
}

// MinutesWord renders "N minute" or "N minutes" for n of at least 1.
func MinutesWord(n int) string {
	if n < 1 {
		n = 1
	}
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// RefusalMessage is the FRD text of a code. minutes is used by the two codes
// that wait (R7, R18); names by the codes that list packages. Both are ignored
// by the others. An unknown code gives a generic text, never the code itself
// as free text.
func RefusalMessage(code string, minutes int, names []string) string {
	switch code {
	case RefusedCheckTooSoon:
		return "Checked recently. Try again in " + MinutesWord(minutes) + "."
	case RefusedRunLimit:
		return "Too many maintenance runs on this host in the last hour. Try again in " + MinutesWord(minutes) + "."
	}
	msg, ok := refusalMessages[code]
	if !ok {
		return "The action was refused."
	}
	if strings.Contains(msg, "%s") {
		return fmt.Sprintf(msg, ListNames(names))
	}
	return msg
}

// RefusalMessageSecurityOnly is RefusalMessage for a Security only run. There is
// nothing to select there, so R11 ends with "Use Patch everything." only (FRD
// section 6, QA DEF-5).
func RefusalMessageSecurityOnly(code string, minutes int, names []string) string {
	if code == RefusedNeedsOthers {
		return "Nothing was installed. This also needs: " + ListNames(names) + ". Use Patch everything."
	}
	return RefusalMessage(code, minutes, names)
}

// ListNames joins at most MaxRefusalNames names, then "and N more".
func ListNames(names []string) string {
	if len(names) <= MaxRefusalNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:MaxRefusalNames], ", "), len(names)-MaxRefusalNames)
}
