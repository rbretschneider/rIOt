package maintenance

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// The request and record of the new actions (PATCH-DASH-001 AD-001, AD-006,
// section 5). They have types of their own: Request, Record and ProtocolVersion
// (1) do not change, so an old type can never hold a new version, and the
// records live in a directory that old code never opens. Slice 6 knows one mode,
// check. Slices 9 and 10 add security_only (version 4) and selected (version 5).
const (
	// PlanStateDir is the directory of the records of the new actions. It lies
	// beside StateDir, not inside it, because an older helper refuses any entry
	// of StateDir that it does not know (SEC-005).
	PlanStateDir = "/var/lib/riot-maintenance-plan"
	// PlanRunningName is the record of an unfinished new run.
	PlanRunningName = "running.json"

	// PlanVersionCheck is the request and record version of Check now.
	PlanVersionCheck = 3
	// PlanModeCheck is the mode of Check now.
	PlanModeCheck = "check"

	// PlanVersionSecurityOnly is the request and record version of Security only
	// (slice 9); PlanModeSecurityOnly is its mode.
	PlanVersionSecurityOnly = 4
	PlanModeSecurityOnly    = "security_only"

	// MaxPlanRecordBytes is the largest record of a new action; a record of a run
	// that provably did nothing may be MaxPlanQuietRecordBytes at most.
	MaxPlanRecordBytes      = 1 << 20
	MaxPlanQuietRecordBytes = 192 << 10

	planSummaryBytes = 4096
	planPhaseBytes   = 64
)

// What the history of PlanStateDir may hold when a run starts (AD-006). After a
// run at most PlanHistoryRecordsAfterRun records and PlanHistoryBytesAfterRun
// bytes remain: 15 + 12 retained, the run's own record and running.json.
const (
	PlanHistoryPatchRecords = 15
	PlanHistoryPatchBytes   = 4 << 20
	PlanHistoryQuietRecords = 12
	PlanHistoryQuietBytes   = 2<<20 + 512<<10 // 2.5 MiB

	PlanHistoryRecordsAfterRun = PlanHistoryPatchRecords + PlanHistoryQuietRecords + 2
	PlanHistoryBytesAfterRun   = 8 << 20
)

// Results of a record of a new action. Check now ends in refreshed, refused or
// failed; Security only (and, in slice 10, Patch selected) in installed, nothing,
// refused or failed.
const (
	PlanResultRefreshed = "refreshed"
	PlanResultRefused   = "refused"
	PlanResultFailed    = "failed"
	PlanResultInstalled = "installed"
	PlanResultNothing   = "nothing"
)

// Bounds of the lists of a record (ADD 5.3, AD-003).
const (
	// MaxPlanItems is the most packages of the plan of a record.
	MaxPlanItems = 500
	// MaxPlanDifference is the most packages of the difference of a record.
	MaxPlanDifference = 100
	// MaxLeftOutNames is the most left-out names a record keeps; the count is complete.
	MaxLeftOutNames = 100
	// maxPlanCount bounds the three counts of a record.
	maxPlanCount = 1 << 20
)

// Phases of a check record.
const (
	planPhaseAccepted = "accepted"
	planPhaseRefresh  = "refresh"
	planPhaseFinished = "finished"
)

// planModeVersions is the closed table of modes this helper accepts, with the
// one request version each has.
var planModeVersions = map[string]int{PlanModeCheck: PlanVersionCheck, PlanModeSecurityOnly: PlanVersionSecurityOnly}

// PlanRequest is the closed inbox request of a new action. Version 3 (check) has
// exactly three fields.
type PlanRequest struct {
	Version   int    `json:"version"`
	CommandID string `json:"command_id"`
	Mode      string `json:"mode"`
}

// ValidatePlanRequest checks version, command ID and mode against the closed table.
func ValidatePlanRequest(r PlanRequest) error {
	if !ValidCommandID(r.CommandID) {
		return errors.New("invalid maintenance command UUID")
	}
	want, ok := planModeVersions[r.Mode]
	if !ok || r.Version != want {
		return errors.New("unsupported plan request version or mode")
	}
	return nil
}

// ParsePlanRequest requires exactly the fields version, command_id and mode.
// Duplicates, null, unknown fields and trailing data are rejected, as in v1 and v2.
func ParsePlanRequest(data []byte) (PlanRequest, error) {
	var r PlanRequest
	if len(data) == 0 || len(data) > MaxRequestBytes || !utf8.Valid(data) {
		return r, errors.New("invalid maintenance request size or encoding")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return r, errors.New("maintenance request must be one object")
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return r, err
		}
		key, ok := t.(string)
		if !ok || seen[key] {
			return r, errors.New("duplicate maintenance field")
		}
		seen[key] = true
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return r, err
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return r, errors.New("null maintenance field")
		}
		switch key {
		case "version":
			err = json.Unmarshal(raw, &r.Version)
		case "command_id":
			err = json.Unmarshal(raw, &r.CommandID)
		case "mode":
			err = json.Unmarshal(raw, &r.Mode)
		default:
			return r, fmt.Errorf("unknown maintenance field %q", abbreviate([]byte(key)))
		}
		if err != nil {
			return r, err
		}
	}
	if _, err := d.Token(); err != nil {
		return r, err
	}
	if _, err := d.Token(); err != io.EOF {
		return r, errors.New("trailing maintenance JSON")
	}
	if len(seen) != 3 {
		return r, errors.New("a plan request requires exactly 3 explicit fields")
	}
	return r, ValidatePlanRequest(r)
}

// Inbox is a parsed inbox request: exactly one of the two is set.
type Inbox struct {
	Request *Request
	Plan    *PlanRequest
}

// ParseInbox reads the version number first and parses with the matching closed
// type (AD-001). Versions 3 (Check now) and 4 (Security only) are plan requests;
// everything else goes to ParseRequest unchanged, so versions 1 and 2 behave byte
// for byte as before and any other version, 5 included until slice 10, ends as
// today: no record, no package command.
func ParseInbox(data []byte) (Inbox, error) {
	if v := peekVersion(data); v == PlanVersionCheck || v == PlanVersionSecurityOnly {
		p, err := ParsePlanRequest(data)
		if err != nil {
			return Inbox{}, err
		}
		return Inbox{Plan: &p}, nil
	}
	r, err := ParseRequest(data)
	if err != nil {
		return Inbox{}, err
	}
	return Inbox{Request: &r}, nil
}

// peekVersion returns the top-level version number of data, or 0. It only picks
// the strict parser; the strict parser checks everything again.
func peekVersion(data []byte) int {
	var head struct {
		Version json.RawMessage `json:"version"`
	}
	if len(data) == 0 || len(data) > MaxRequestBytes || json.Unmarshal(data, &head) != nil {
		return 0
	}
	var v int
	if json.Unmarshal(head.Version, &v) != nil {
		return 0
	}
	return v
}

// PlanRecord is the record of a new action. Slice 6 holds what Check now needs;
// later slices add the plan, the difference and the counts of section 5.3.
type PlanRecord struct {
	Version    int        `json:"version"`
	CommandID  string     `json:"command_id"`
	Mode       string     `json:"mode"`
	StartedAt  time.Time  `json:"started_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Phase      string     `json:"phase"`
	// Outcome is running, success, error or interrupted.
	Outcome string `json:"outcome"`
	// Result is refreshed, refused or failed once the run ended with success or
	// error, and empty while it runs or after it was interrupted.
	Result   string `json:"result,omitempty"`
	Refusal  string `json:"refusal,omitempty"`
	ExitCode int    `json:"exit_code"`
	Summary  string `json:"summary,omitempty"`
	Output   string `json:"output,omitempty"`

	// The fields below belong to the installing modes (version 4 and later). A
	// record of Check now never carries them, so its bytes are as they were.

	// Step is the code of a failed run: download_failed, install_failed or
	// verify_failed. It is the one field the design's section 5.3 does not list; the
	// agent needs it to report a failed run without reading text (S9 deviation).
	Step string `json:"step,omitempty"`
	// Plan is T, saved before the download. Difference is what the result had apart
	// from the plan, named after a failed verification.
	Plan       []PlanItem `json:"plan,omitempty"`
	Difference []PlanItem `json:"difference,omitempty"`
	// LeftOut counts the security updates that were not installed, LeftOutNames
	// keeps at most MaxLeftOutNames of their names, ListsDropped counts the lists
	// that matched the archive but did not count, and NotCompared the installed
	// packages rebuilt by the Raspberry Pi repository that the lists cannot be
	// compared with.
	LeftOutCount int      `json:"left_out,omitempty"`
	LeftOutNames []string `json:"left_out_names,omitempty"`
	ListsDropped int      `json:"lists_dropped,omitempty"`
	NotCompared  int      `json:"not_compared,omitempty"`
}

// PlanItem is one package of a plan or of a difference. A plan item names the
// package and the version it ends at (a new package has no Before); a difference
// item may name the package alone.
type PlanItem struct {
	Token  string `json:"token"`
	Arch   string `json:"arch,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// Terminal reports whether the run has ended.
func (r PlanRecord) Terminal() bool { return r.Outcome != "running" && r.FinishedAt != nil }

// Quiet reports whether the run provably did nothing to the host (class N of
// AD-006). Check now can only end that way; a refusal of any mode does too, and so
// does a run that found nothing to install. Everything else, a failed or
// interrupted run included, is class P: it may have changed packages.
func (r PlanRecord) Quiet() bool {
	return r.Mode == PlanModeCheck || r.Result == PlanResultRefused || r.Result == PlanResultNothing
}

// OutputLimit is the longest output the record may carry.
func (r PlanRecord) OutputLimit() int {
	if r.Quiet() {
		return PlanQuietOutputBytes
	}
	return PlanOutputBytes
}

// RecordLimit is the largest encoded size of the record.
func (r PlanRecord) RecordLimit() int {
	if r.Quiet() {
		return MaxPlanQuietRecordBytes
	}
	return MaxPlanRecordBytes
}

// Validate is the closed check of a record of a new action.
func (r PlanRecord) Validate() error {
	if err := ValidatePlanRequest(PlanRequest{Version: r.Version, CommandID: r.CommandID, Mode: r.Mode}); err != nil {
		return err
	}
	phase := strings.TrimSpace(r.Phase)
	if r.StartedAt.IsZero() || r.UpdatedAt.Before(r.StartedAt) || phase == "" || len(r.Phase) > planPhaseBytes ||
		len(r.Summary) > planSummaryBytes || len(r.Output) > r.OutputLimit() {
		return errors.New("invalid plan record")
	}
	if !utf8.ValidString(r.Summary) || !utf8.ValidString(r.Output) {
		return errors.New("invalid plan record text")
	}
	if err := r.validateInstallFields(); err != nil {
		return err
	}
	switch r.Outcome {
	case "running":
		if r.FinishedAt != nil || r.Result != "" || r.Refusal != "" {
			return errors.New("running plan record is finished")
		}
		return nil
	case "success", "error", "interrupted":
		if r.FinishedAt == nil || r.FinishedAt.Before(r.StartedAt) {
			return errors.New("terminal plan record lacks a valid finish time")
		}
	default:
		return errors.New("invalid plan outcome")
	}
	switch {
	case r.Outcome == "interrupted":
		if r.Result != "" || r.Refusal != "" || r.Step != "" {
			return errors.New("interrupted plan record has a result")
		}
	case r.Outcome == "success":
		if r.Refusal != "" || r.ExitCode != 0 || r.Step != "" {
			return errors.New("inconsistent plan success record")
		}
		switch {
		case r.Mode == PlanModeCheck && r.Result == PlanResultRefreshed:
		case r.Mode == PlanModeSecurityOnly && r.Result == PlanResultInstalled:
			// An install that succeeded names what it changed, and nothing differs.
			if len(r.Plan) == 0 || len(r.Difference) != 0 {
				return errors.New("an installed plan record needs its plan and no difference")
			}
		case r.Mode == PlanModeSecurityOnly && r.Result == PlanResultNothing:
			if len(r.Plan) != 0 || len(r.Difference) != 0 {
				return errors.New("a plan record that installed nothing carries a plan")
			}
		default:
			return errors.New("inconsistent plan success record")
		}
	case r.Result == PlanResultRefused:
		if !models.IsRefusalCode(r.Refusal) || r.Step != "" {
			return errors.New("refused plan record without a known refusal code")
		}
		if len(r.Plan) != 0 || len(r.Difference) != 0 {
			return errors.New("a refused plan record carries a plan")
		}
	case r.Result == PlanResultFailed:
		if r.Refusal != "" {
			return errors.New("failed plan record carries a refusal")
		}
		if r.Mode == PlanModeSecurityOnly {
			if !models.IsPatchFailureStep(r.Step) {
				return errors.New("failed plan record without a known failure step")
			}
		} else if r.Step != "" {
			return errors.New("failed plan record carries a step")
		}
	default:
		return errors.New("invalid plan result")
	}
	return nil
}


func parsePlanRecord(data []byte) (PlanRecord, error) {
	var r PlanRecord
	if len(data) > MaxPlanRecordBytes || !utf8.Valid(data) {
		return r, errors.New("invalid plan record encoding or size")
	}
	if err := rejectDuplicateKeys(data); err != nil {
		return r, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	if d.Decode(new(any)) != io.EOF {
		return r, errors.New("trailing plan record JSON")
	}
	return r, r.Validate()
}

// ClassifyPlanRecord is the class of a finished record for rotation: quiet when
// the run provably did nothing, else patch.
func ClassifyPlanRecord(r PlanRecord) HistoryClass {
	if r.Quiet() {
		return ClassQuiet
	}
	return ClassPatch
}

// PlanLimits are the rotation limits of PlanStateDir.
func PlanHistoryLimits() RotationLimits {
	return RotationLimits{PatchRecords: PlanHistoryPatchRecords, PatchBytes: PlanHistoryPatchBytes,
		QuietRecords: PlanHistoryQuietRecords, QuietBytes: PlanHistoryQuietBytes}
}

// PlanRunning is what the agent learns about the unfinished record of a new run.
type PlanRunning struct {
	// Present is false when there is no running.json (or no directory).
	Present bool
	// Parsed is true when the file is a valid record; Record is then set.
	Parsed bool
	Record PlanRecord
	// Start is the record's start, or the file time when it cannot be parsed.
	Start time.Time
}
