package updatesview

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

func boolRef(b bool) *bool { return &b }

// readyInput is a host on which every new action is available.
func readyInput() ActionInput {
	return ActionInput{
		DeviceStatus:   string(models.DeviceStatusOnline),
		PackageManager: "apt",
		PatchActions:   models.NewPatchActionList(models.PatchActionCheck, models.PatchActionSecurityOnly, models.PatchActionSelected),
		AllowPatching:  boolRef(true),
	}
}

func TestComputeActions_PD_AC026_RefusalsInTheOrderOfTheDesign(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ActionInput)
		code   string
	}{
		{"R5 offline", func(in *ActionInput) { in.DeviceStatus = "offline" }, CodeOffline},
		{"R4 not apt", func(in *ActionInput) { in.PackageManager = "dnf" }, CodeNotApt},
		{"R4 no report", func(in *ActionInput) { in.PackageManager = "" }, CodeNotApt},
		{"R2 old agent", func(in *ActionInput) { in.PatchActions = nil }, CodeAgentTooOld},
		{"R3 old helper", func(in *ActionInput) { in.PatchActions = models.NewPatchActionList() }, CodeHelperTooOld},
		{"R1 patching off", func(in *ActionInput) { in.AllowPatching = boolRef(false) }, CodePatchingOff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := readyInput()
			tc.mutate(&in)
			got := ComputeActions(in, fixedNow)
			for name, a := range map[string]Action{"security_only": got.SecurityOnly, "selected": got.Selected, "check": got.Check} {
				assert.False(t, a.Available, "[AC-026] %s must be refused", name)
				assert.Equal(t, tc.code, a.Code, "[AC-026] %s refusal code", name)
				assert.NotEmpty(t, a.Message, "[AC-026] %s must say why", name)
			}
		})
	}
}

func TestComputeActions_PD_AC026_OfflineComesBeforeEverythingElse(t *testing.T) {
	in := ActionInput{DeviceStatus: "offline", PackageManager: "dnf", AllowPatching: boolRef(false)}
	got := ComputeActions(in, fixedNow)
	assert.Equal(t, CodeOffline, got.Check.Code, "[AC-026] offline is the first thing to fix, so it is tested first (ADD 6.3)")
}

func TestComputeActions_PD_AC026_AllowedWhenNothingRefuses(t *testing.T) {
	got := ComputeActions(readyInput(), fixedNow)
	for name, a := range map[string]Action{"security_only": got.SecurityOnly, "selected": got.Selected, "check": got.Check} {
		assert.True(t, a.Available, "[AC-026] %s must be available on a ready host", name)
		assert.Empty(t, a.Code, "[AC-026] an available action carries no code")
	}
}

func TestComputeActions_PD_AC026_WarningStatusPasses(t *testing.T) {
	in := readyInput()
	in.DeviceStatus = string(models.DeviceStatusWarning)
	assert.True(t, ComputeActions(in, fixedNow).Check.Available, "[AC-026] R5 means status offline only; warning passes (ADD 6.3)")
}

func TestComputeActions_PD_AC035_HelperThatKnowsOnlySomeActions(t *testing.T) {
	in := readyInput()
	in.PatchActions = models.NewPatchActionList(models.PatchActionCheck)
	got := ComputeActions(in, fixedNow)
	assert.True(t, got.Check.Available, "[AC-035] check is supported")
	assert.Equal(t, CodeHelperTooOld, got.SecurityOnly.Code, "[AC-035] R3 applies to each action on its own")
	assert.Equal(t, CodeHelperTooOld, got.Selected.Code, "[AC-035] R3 applies to each action on its own")
}

func TestComputeActions_PD_AC039_CheckNowEveryTenMinutes(t *testing.T) {
	cases := []struct {
		name      string
		age       time.Duration
		available bool
		retry     int
		message   string
	}{
		{"at 9:59", 9*time.Minute + 59*time.Second, false, 1, "Checked recently. Try again in 1 minutes."},
		{"at 10:00", 10 * time.Minute, true, 0, ""},
		{"at 0:00", 0, false, 600, "Checked recently. Try again in 10 minutes."},
		{"at 4:01", 4*time.Minute + time.Second, false, 359, "Checked recently. Try again in 6 minutes."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := readyInput()
			in.LastCheckAt = ptrTime(fixedNow.Add(-tc.age))
			got := ComputeActions(in, fixedNow).Check
			assert.Equal(t, tc.available, got.Available, "[AC-039] check age %s", tc.age)
			assert.Equal(t, tc.retry, got.RetryAfterS, "[AC-039] seconds to wait")
			assert.Equal(t, tc.message, got.Message, "[AC-039] message")
			if !tc.available {
				assert.Equal(t, CodeCheckTooSoon, got.Code, "[AC-039] R7 code")
			}
		})
	}
}

func TestComputeActions_PD_AC039_RecentCheckLimitsOnlyCheck(t *testing.T) {
	in := readyInput()
	in.LastCheckAt = ptrTime(fixedNow.Add(-time.Minute))
	got := ComputeActions(in, fixedNow)
	assert.True(t, got.SecurityOnly.Available, "[AC-039] R7 belongs to Check now alone")
	assert.True(t, got.Selected.Available, "[AC-039] R7 belongs to Check now alone")
}
