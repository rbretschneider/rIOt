package models

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRefusalMessage_PD_AC039_CheckTooSoonWording(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		want    string
	}{{1, "Checked recently. Try again in 1 minute."}, {7, "Checked recently. Try again in 7 minutes."}, {0, "Checked recently. Try again in 1 minute."}} {
		if got := RefusalMessage(RefusedCheckTooSoon, tc.minutes, nil); got != tc.want {
			t.Errorf("[AC-039] %d minutes: got %q, want %q", tc.minutes, got, tc.want)
		}
	}
}

func TestRefusalMessage_PD_AC065_RunLimitWording(t *testing.T) {
	got := RefusalMessage(RefusedRunLimit, 42, nil)
	want := "Too many maintenance runs on this host in the last hour. Try again in 42 minutes."
	if got != want {
		t.Errorf("[AC-065] got %q, want %q", got, want)
	}
}

func TestRefusalMessage_PD_AC026_FrdTextsOfTheHostRefusals(t *testing.T) {
	want := map[string]string{
		RefusedPatchingOff:  "Patching is turned off on this agent (commands.allow_patching: false).",
		RefusedAgentTooOld:  "The agent must be updated to use this action.",
		RefusedHelperTooOld: "The maintenance helper on this host is too old. Re-run install.sh as root on this host.",
		RefusedOffline:      "This host is offline.",
	}
	for code, text := range want {
		if got := RefusalMessage(code, 0, nil); got != text {
			t.Errorf("[AC-026] %s: got %q, want %q", code, got, text)
		}
		if !IsRefusalCode(code) {
			t.Errorf("[AC-026] %s must be a known refusal code", code)
		}
	}
	if got := RefusalMessage(RefusedNotApt, 0, nil); !strings.HasPrefix(got, "This action is only supported on") || !IsRefusalCode(RefusedNotApt) {
		t.Errorf("[AC-026] R4 text: %q", got)
	}
}

func TestListNames_PD_AC026_TenNamesThenAndNMore(t *testing.T) {
	var names []string
	for i := 0; i < 13; i++ {
		names = append(names, fmt.Sprintf("p%d", i))
	}
	got := ListNames(names)
	if !strings.HasSuffix(got, "p9 and 3 more") || strings.Contains(got, "p10") {
		t.Errorf("[AC-026] got %q, want ten names then 'and 3 more'", got)
	}
	if got := ListNames(names[:10]); strings.Contains(got, "more") {
		t.Errorf("[AC-026] exactly ten names must not say 'more': %q", got)
	}
}

func TestRefusalCodes_PD_AC026_AllStepsMatchTheStepPattern(t *testing.T) {
	for _, code := range []string{RefusedPatchingOff, RefusedAgentTooOld, RefusedHelperTooOld, RefusedNotApt, RefusedOffline, RefusedBusy,
		RefusedCheckTooSoon, RefusedInvalidSelection, RefusedNotUpgradable, RefusedHeldOrRebootClass, RefusedNeedsOthers,
		RefusedRemovalDowngrade, RefusedSecurityUnknown, RefusedPackageStateBroke, RefusedRefreshFailed, RefusedPlanUnverified,
		RefusedIncompleteFamily, RefusedRunLimit} {
		if SanitizeStep(code) != code || !strings.HasPrefix(code, "refused_") || !IsRefusalCode(code) {
			t.Errorf("[AC-026] %q must be a refused_ code that survives SanitizeStep", code)
		}
	}
	if IsRefusalCode("refused_whatever") || IsRefusalCode("") {
		t.Error("[AC-026] unknown codes are not refusal codes")
	}
}

func TestCheckNowPolicy_PD_AC039_HostActionInTheDefaultClass(t *testing.T) {
	if !IsHostAction(ActionOSCheckUpdates) || len(HostTargetKeys(ActionOSCheckUpdates)) != 1 {
		t.Error("[AC-039] Check now must hold the host key")
	}
	if ActionClass(ActionOSCheckUpdates) != ClassOther {
		t.Error("[AC-039] Check now is in the default class")
	}
	if QueuedTTL(ActionOSCheckUpdates) != 30*time.Minute || ExecDeadline(ActionOSCheckUpdates, 0) != 15*time.Minute || AgentHardMax(ActionOSCheckUpdates, 0) != 9*time.Minute {
		t.Error("[AC-039] Check now: 30 min queue, 15 min server deadline, 9 min agent limit")
	}
	if !IsDedupeCriticalAction(ActionOSCheckUpdates) {
		t.Error("[AC-051] Check now runs at most once, so it needs the durable seen store")
	}
}
