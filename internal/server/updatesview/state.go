// Package updatesview builds the fleet updates answer: per host a package
// state with its reasons, the outdated items, and the availability of the new
// patch actions (PATCH-DASH-001 AD-009, AD-010). It is pure: it reads no clock,
// no database and no request. Every time comes in as an argument, so the tests
// fix it.
package updatesview

import (
	"time"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// PackageState is what rIOt can say about the packages of one host.
type PackageState string

const (
	// StateKnown: the report and the package lists are recent and complete.
	StateKnown PackageState = "known"
	// StateCantTell: at least one reason says the numbers may not be true.
	StateCantTell PackageState = "cant_tell"
	// StateNotSupported: rIOt does not collect package updates on this system.
	StateNotSupported PackageState = "not_supported"
)

// Reason says why a host is in state StateCantTell (FRD Section 4, U1 to U5).
type Reason string

const (
	ReasonNoData         Reason = "no_data"          // U1
	ReasonReportOld      Reason = "report_old"       // U2
	ReasonListsStale     Reason = "lists_stale"      // U3
	ReasonListsUnknown   Reason = "lists_unknown"    // U3
	ReasonListAgeOld     Reason = "list_age_old"     // U4
	ReasonListAgeFuture  Reason = "list_age_future"  // U4
	ReasonListAgeUnknown Reason = "list_age_unknown" // U4
	ReasonCheckFailed    Reason = "check_failed"     // U5
)

// Age limits of FRD Section 4 and DR-01. A value exactly at a limit is still
// recent; one second more is not.
const (
	// MaxReportAge is U2: the oldest report that still counts as recent.
	MaxReportAge = 24 * time.Hour
	// MaxListAge is U4: the oldest list refresh that still counts as recent.
	MaxListAge = 7 * 24 * time.Hour
	// MaxListFuture is how far ahead of the server a list time may lie.
	MaxListFuture = 5 * time.Minute
)

// StateInput is what the state of one host is computed from.
type StateInput struct {
	// OSFamily is devices.os_family: "linux", "windows", "macos" or "".
	OSFamily string
	// Report is the host's newest stored updates section, nil when none is stored.
	Report *models.UpdateInfo
	// ReportAt is when that section was reported. Ignored when Report is nil.
	ReportAt time.Time
}

// State is the package state of a host with every reason that applies.
type State struct {
	Package PackageState
	Reasons []Reason
}

// ComputeState applies AD-010 at the instant now. The first matching rule of
// Not supported wins; otherwise every reason of Can't tell is collected, in the
// order of the FRD, so the dashboard can name them all (FR-008).
func ComputeState(in StateInput, now time.Time) State {
	if isNotSupported(in) {
		return State{Package: StateNotSupported, Reasons: []Reason{}}
	}
	if in.Report == nil {
		return State{Package: StateCantTell, Reasons: []Reason{ReasonNoData}}
	}

	reasons := []Reason{}
	if now.Sub(in.ReportAt) > MaxReportAge {
		reasons = append(reasons, ReasonReportOld)
	}
	if in.Report.PackageManager == "apt" {
		switch in.Report.Freshness() {
		case string(models.ListsStale):
			reasons = append(reasons, ReasonListsStale)
		case string(models.ListsFresh):
		default:
			reasons = append(reasons, ReasonListsUnknown)
		}
	}
	switch last := in.Report.LastCheckTime; {
	case last == nil || last.IsZero():
		reasons = append(reasons, ReasonListAgeUnknown)
	case last.Sub(now) > MaxListFuture:
		reasons = append(reasons, ReasonListAgeFuture)
	case now.Sub(*last) > MaxListAge:
		reasons = append(reasons, ReasonListAgeOld)
	}
	if in.Report.CheckFailed {
		reasons = append(reasons, ReasonCheckFailed)
	}
	if len(reasons) > 0 {
		return State{Package: StateCantTell, Reasons: reasons}
	}
	return State{Package: StateKnown, Reasons: reasons}
}

// isNotSupported is the Not supported rule of AD-010. The device record decides
// for Windows and macOS, so the answer survives the expiry of every report. A
// report with a package manager other than apt or dnf (an empty one included,
// which Windows and macOS agents send) covers a device whose os_family is still
// empty.
func isNotSupported(in StateInput) bool {
	if in.OSFamily == models.OSFamilyWindows || in.OSFamily == models.OSFamilyMacOS {
		return true
	}
	if in.Report == nil {
		return false
	}
	pm := in.Report.PackageManager
	return pm != "apt" && pm != "dnf"
}
