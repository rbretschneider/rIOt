package models

// Result codes of the new patch actions (PATCH-DASH-001 AD-008, ADD 6.5). They
// travel in commands.step, which is stored for success and failure alike, and
// match ^[a-z0-9_]{1,64}$ (SanitizeStep). The refusal codes R1 to R19 are in
// patch_refusal.go; the agent reports a refusal as its code, never as one of
// these.
const (
	// PatchStepInstalled: packages were installed, nothing was left out.
	PatchStepInstalled = "installed"
	// PatchStepInstalledLeftOut: Security only installed packages, but some
	// security updates were left out or a list was not counted. A notice, not a
	// plain success.
	PatchStepInstalledLeftOut = "installed_left_out"
	// PatchStepNothingToDo: there was nothing to install, and that is proven.
	PatchStepNothingToDo = "nothing_to_do"
	// PatchStepSecurityLeftOut: nothing was installed, but some security updates
	// were left out or a list was not counted. A notice, not a plain success.
	PatchStepSecurityLeftOut = "security_left_out"
	// PatchStepRefreshed: Check now refreshed the lists.
	PatchStepRefreshed = "refreshed"
	// PatchStepRefreshFailed: Check now failed, or ended without a usable result.
	PatchStepRefreshFailed = "refresh_failed"
	// PatchStepDownloadFailed: the download did not finish. Nothing was installed.
	PatchStepDownloadFailed = "download_failed"
	// PatchStepInstallFailed: the install failed, was cut short or could not be run.
	// Packages may be partly installed; the text says so and names Repair package state.
	PatchStepInstallFailed = "install_failed"
	// PatchStepVerifyFailed: the result differs from the plan, or the check
	// afterwards did not pass or did not finish.
	PatchStepVerifyFailed = "verify_failed"
)

// IsPatchFailureStep reports whether step is one of the three failure codes of
// an installing action.
func IsPatchFailureStep(step string) bool {
	switch step {
	case PatchStepDownloadFailed, PatchStepInstallFailed, PatchStepVerifyFailed:
		return true
	}
	return false
}
