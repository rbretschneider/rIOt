package models

// SelfUpdateReport is what an agent says in its registration about updating
// itself (AGENT-UPDATE-001 FR-023). Linux agents omit it. It is untrusted input:
// the server accepts only the reasons it knows.
type SelfUpdateReport struct {
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

// Reasons why an agent cannot update itself (AGENT-UPDATE-001 ADD Section 5).
const (
	SelfUpdateReasonNoLauncher     = "no_launcher"
	SelfUpdateReasonLauncherTooOld = "launcher_too_old"
	SelfUpdateReasonUnsafeFolder   = "unsafe_folder"
	SelfUpdateReasonUnknown        = "unknown"
)

// Stored values of devices.self_update (AGENT-UPDATE-001 AD-012).
const (
	SelfUpdateNotReported = ""
	SelfUpdateYes         = "yes"
	SelfUpdateNo          = "no"

	// maxSelfUpdateReasonLen is the longest reason the server looks at; a longer
	// one is not one of ours.
	maxSelfUpdateReasonLen = 64
)

// IsSelfUpdateReason reports whether r is one of the reasons an agent may send.
func IsSelfUpdateReason(r string) bool {
	switch r {
	case SelfUpdateReasonNoLauncher, SelfUpdateReasonLauncherTooOld,
		SelfUpdateReasonUnsafeFolder, SelfUpdateReasonUnknown:
		return true
	}
	return false
}

// StoredSelfUpdate turns an untrusted registration field into the two stored
// values. A missing report is "not reported". "supported" stores no reason. An
// unsupported report with a reason that is empty, too long or not in the list
// stores "unknown".
func StoredSelfUpdate(r *SelfUpdateReport) (state, reason string) {
	if r == nil {
		return SelfUpdateNotReported, ""
	}
	if r.Supported {
		return SelfUpdateYes, ""
	}
	if len(r.Reason) > maxSelfUpdateReasonLen || !IsSelfUpdateReason(r.Reason) {
		return SelfUpdateNo, SelfUpdateReasonUnknown
	}
	return SelfUpdateNo, r.Reason
}

// ManualUpdate is the one decision rule: "yes" is automatic, "no" is manual, and
// an agent that reports nothing is manual only on macOS and Windows, because
// only an agent from before this story can run there without a launcher. Linux
// and an unknown system stay automatic.
func ManualUpdate(state, osFamily string) bool {
	switch state {
	case SelfUpdateYes:
		return false
	case SelfUpdateNo:
		return true
	}
	return osFamily == OSFamilyMacOS || osFamily == OSFamilyWindows
}

// ManualUpdateReason is the reason shown for a manual device: the stored reason,
// or empty when the agent reported nothing or the device is not manual.
func ManualUpdateReason(state, reason, osFamily string) string {
	if !ManualUpdate(state, osFamily) {
		return ""
	}
	return reason
}

// SetSelfUpdate stores what the agent reported and refreshes the computed fields.
func (d *Device) SetSelfUpdate(r *SelfUpdateReport) {
	d.SelfUpdate, d.SelfUpdateReason = StoredSelfUpdate(r)
	d.ComputeManualUpdate()
}

// ComputeManualUpdate fills ManualUpdate and ManualUpdateReason from the stored
// capability and OSFamily. Every place that reads a device row calls it.
func (d *Device) ComputeManualUpdate() {
	d.ManualUpdate = ManualUpdate(d.SelfUpdate, d.OSFamily)
	d.ManualUpdateReason = ManualUpdateReason(d.SelfUpdate, d.SelfUpdateReason, d.OSFamily)
}
