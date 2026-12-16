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
