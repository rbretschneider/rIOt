package models

import (
	"errors"
	"fmt"
)

// PATCH-DASH-001 AD-008: the parameters of an os_update are a closed set. The
// server and the agent apply this one function, so the two cannot drift.

// ParamMode and ParamPackages are the other os_update parameter names.
const (
	ParamMode     = "mode"
	ParamPackages = "packages"
)

// OS update modes. The list grows with the slices that add modes.
const (
	OSUpdateModeFull     = "full"
	OSUpdateModeSecurity = "security"
	OSUpdateModeRepair   = "repair"
)

// OSUpdateModes is the closed list of values of the mode parameter.
var OSUpdateModes = []string{OSUpdateModeFull, OSUpdateModeSecurity, OSUpdateModeRepair}

// OSUpdateModeSecurityOnly and OSUpdateModeSelected are the modes of later
// slices. They are named here because the badge and cooldown queries single
// them out. Selected is the only mode that may carry packages. No slice has
// added it to OSUpdateModes yet, so a packages key is refused today.
const (
	OSUpdateModeSecurityOnly = "security_only"
	OSUpdateModeSelected     = "selected"
)

// ErrOSUpdateParams is returned for an os_update whose parameters are outside
// the closed set. The wrapped text names the rule, never the offending value.
var ErrOSUpdateParams = errors.New("invalid os_update parameters")

// IsOSUpdateMode reports whether mode is in the closed list.
func IsOSUpdateMode(mode string) bool {
	for _, known := range OSUpdateModes {
		if mode == known {
			return true
		}
	}
	return false
}

// CheckOSUpdateParams applies the closed-set rules to the params of an
// os_update:
//   - every key is spelt exactly as one of mode, packages, reboot_if_required
//     and exclude_extra_updaters; a case variant or any other key is refused;
//   - the two server-owned keys include_reboot_class and extra_updater_budget
//     are accepted only when serverOwned is set. The server strips them from a
//     client request first; the agent receives them from the server;
//   - mode, when present, is a string from OSUpdateModes. A missing mode keeps
//     meaning full for older clients;
//   - packages comes only with mode selected.
//
// The types of the two boolean keys are checked where they are used.
func CheckOSUpdateParams(params map[string]interface{}, serverOwned bool) error {
	for key := range params {
		switch key {
		case ParamMode, ParamPackages, ParamRebootIfRequired, ParamExcludeExtraUpdaters:
		case ParamIncludeRebootClass, ParamExtraUpdaterBudget:
			if !serverOwned {
				return fmt.Errorf("%w: %s is set by the server", ErrOSUpdateParams, key)
			}
		default:
			return fmt.Errorf("%w: unknown parameter", ErrOSUpdateParams)
		}
	}
	mode := OSUpdateModeFull
	if value, present := params[ParamMode]; present {
		text, isString := value.(string)
		if !isString {
			return fmt.Errorf("%w: mode must be a string", ErrOSUpdateParams)
		}
		if !IsOSUpdateMode(text) {
			return fmt.Errorf("%w: unknown mode", ErrOSUpdateParams)
		}
		mode = text
	}
	if _, present := params[ParamPackages]; present && mode != OSUpdateModeSelected {
		return fmt.Errorf("%w: packages needs mode %s", ErrOSUpdateParams, OSUpdateModeSelected)
	}
	return nil
}
