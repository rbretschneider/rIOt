package maintenance

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/DesyncTheThird/rIOt/internal/models"
)

// Added by QA Engineer (PATCH-DASH-001 slice 6). The request parser of version 3 is the one place
// where root reads text that the agent wrote. It had no direct test: these cover FR-053 for the
// request of Check now (closed fields, no duplicates, no null, no trailing data, size, encoding)
// and the routing of ParseInbox by version.

const reviewCheckID = "3db2d182-61f4-4a4a-b515-243000a43d34"

func TestParsePlanRequest_PD_AC043_AcceptsExactlyTheClosedRequest(t *testing.T) {
	good := `{"version":3,"command_id":"` + reviewCheckID + `","mode":"check"}`
	r, err := ParsePlanRequest([]byte(good))
	if err != nil || r.Version != 3 || r.CommandID != reviewCheckID || r.Mode != "check" {
		t.Fatalf("[AC-043] the closed request must be accepted: %+v %v", r, err)
	}
	reordered := `{"mode":"check","command_id":"` + reviewCheckID + `","version":3}`
	if _, err = ParsePlanRequest([]byte(reordered)); err != nil {
		t.Errorf("[AC-043] field order is free: %v", err)
	}
	if _, err = ParsePlanRequest([]byte(" \n" + good + "\n")); err != nil {
		t.Errorf("[AC-043] white space around the object is free: %v", err)
	}
}

func TestParsePlanRequest_PD_AC043_RejectsEverythingElse(t *testing.T) {
	id := `"command_id":"` + reviewCheckID + `"`
	long := `{"version":3,` + id + `,"mode":"check","x":"` + strings.Repeat("a", MaxRequestBytes) + `"}`
	for name, body := range map[string]string{
		"duplicate version":        `{"version":3,"version":3,` + id + `,"mode":"check"}`,
		"duplicate mode":           `{"version":3,` + id + `,"mode":"check","mode":"check"}`,
		"unknown field":            `{"version":3,` + id + `,"mode":"check","packages":["curl"]}`,
		"a version field of a pkg": `{"version":3,` + id + `,"mode":"check","reboot_if_required":true}`,
		"null version":             `{"version":null,` + id + `,"mode":"check"}`,
		"null mode":                `{"version":3,` + id + `,"mode":null}`,
		"null id":                  `{"version":3,"command_id":null,"mode":"check"}`,
		"missing mode":             `{"version":3,` + id + `}`,
		"missing id":               `{"version":3,"mode":"check"}`,
		"missing version":          `{` + id + `,"mode":"check"}`,
		"trailing object":          `{"version":3,` + id + `,"mode":"check"}{}`,
		"trailing garbage":         `{"version":3,` + id + `,"mode":"check"} x`,
		"an array":                 `[3]`,
		"a string":                 `"check"`,
		"empty":                    ``,
		"empty object":             `{}`,
		"mode full":                `{"version":3,` + id + `,"mode":"full"}`,
		"mode upper case":          `{"version":3,` + id + `,"mode":"CHECK"}`,
		"mode with a space":        `{"version":3,` + id + `,"mode":"check "}`,
		"version as string":        `{"version":"3",` + id + `,"mode":"check"}`,
		"version as float":         `{"version":3.0,` + id + `,"mode":"check"}`,
		"version 4 with mode":      `{"version":4,` + id + `,"mode":"check"}`,
		"version 2 with mode":      `{"version":2,` + id + `,"mode":"check"}`,
		"id not a uuid":            `{"version":3,"command_id":"../../etc/passwd","mode":"check"}`,
		"id upper case":            `{"version":3,"command_id":"` + strings.ToUpper(reviewCheckID) + `","mode":"check"}`,
		"invalid utf-8":            "{\"version\":3," + id + ",\"mode\":\"che\xffck\"}",
		"over the size limit":      long,
		"keys differing in case":   `{"Version":3,` + id + `,"mode":"check"}`,
	} {
		if _, err := ParsePlanRequest([]byte(body)); err == nil {
			t.Errorf("[AC-043] %s must be rejected: %.80s", name, body)
		}
	}
}

func TestParseInbox_PD_AC043_RoutesByVersionAndStaysClosed(t *testing.T) {
	v1, _ := json.Marshal(Request{Version: 1, CommandID: reviewCheckID, Mode: "full"})
	in, err := ParseInbox(v1)
	if err != nil || in.Request == nil || in.Plan != nil {
		t.Fatalf("[AC-052] a version 1 request goes to the old parser unchanged: %+v %v", in, err)
	}
	in, err = ParseInbox([]byte(`{"version":3,"command_id":"` + reviewCheckID + `","mode":"check"}`))
	if err != nil || in.Plan == nil || in.Request != nil {
		t.Fatalf("[AC-038] a version 3 request goes to the plan parser: %+v %v", in, err)
	}
	in, err = ParseInbox([]byte(`{"version":4,"command_id":"` + reviewCheckID + `","mode":"security_only"}`))
	if err != nil || in.Plan == nil || in.Request != nil {
		t.Fatalf("[PATCH-DASH-001 slice 9] a version 4 security_only request goes to the plan parser: %+v %v", in, err)
	}
	for name, body := range map[string]string{
		"version 4 with the check mode": `{"version":4,"command_id":"` + reviewCheckID + `","mode":"check"}`,
		"version 5 (not built yet)": `{"version":5,"command_id":"` + reviewCheckID + `","mode":"selected"}`,
		"version 0":                 `{"version":0,"command_id":"` + reviewCheckID + `","mode":"check"}`,
		"version 3 with old mode":   `{"version":3,"command_id":"` + reviewCheckID + `","mode":"full"}`,
		"version 1 with check mode": `{"version":1,"command_id":"` + reviewCheckID + `","mode":"check"}`,
		"version 2 with check mode": `{"version":2,"command_id":"` + reviewCheckID + `","mode":"check"}`,
		"version 3 with old fields": `{"version":3,"command_id":"` + reviewCheckID + `","mode":"check","include_reboot_class":true}`,
		"no version":                `{"command_id":"` + reviewCheckID + `","mode":"check"}`,
	} {
		in, err := ParseInbox([]byte(body))
		if err == nil {
			t.Errorf("[AC-043] %s must end with an error, got %+v", name, in)
		}
	}
}

func TestPlanRecord_PD_AC038_ValidateIsClosed(t *testing.T) {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	base := func() PlanRecord {
		return PlanRecord{Version: 3, CommandID: uuid.NewString(), Mode: "check", StartedAt: start, UpdatedAt: end, FinishedAt: &end,
			Phase: "finished", Outcome: "success", Result: "refreshed", Summary: "s"}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	refused := func() PlanRecord {
		r := base()
		r.Outcome, r.Result, r.Refusal, r.ExitCode = "error", "refused", models.RefusedCheckTooSoon, 1
		return r
	}
	failed := func() PlanRecord {
		r := base()
		r.Outcome, r.Result, r.ExitCode = "error", "failed", 100
		return r
	}
	running := func() PlanRecord {
		r := base()
		r.Outcome, r.Result, r.FinishedAt, r.Phase = "running", "", nil, "refresh"
		return r
	}
	for _, ok := range map[string]PlanRecord{"refused": refused(), "failed": failed(), "running": running()} {
		if err := ok.Validate(); err != nil {
			t.Errorf("[AC-038] a valid record is refused: %v", err)
		}
	}
	mut := map[string]func() PlanRecord{
		"success with another result": func() PlanRecord { r := base(); r.Result = "failed"; return r },
		"success with exit code":      func() PlanRecord { r := base(); r.ExitCode = 1; return r },
		"success with a refusal":      func() PlanRecord { r := base(); r.Refusal = models.RefusedBusy; return r },
		"refused without a code":      func() PlanRecord { r := refused(); r.Refusal = ""; return r },
		"refused with an unknown code": func() PlanRecord {
			r := refused()
			r.Refusal = "refused_made_up"
			return r
		},
		"failed with a refusal":        func() PlanRecord { r := failed(); r.Refusal = models.RefusedBusy; return r },
		"error without a result":       func() PlanRecord { r := failed(); r.Result = ""; return r },
		"running with a finish time":   func() PlanRecord { r := running(); r.FinishedAt = &end; return r },
		"running with a result":        func() PlanRecord { r := running(); r.Result = "refreshed"; return r },
		"running with a refusal":       func() PlanRecord { r := running(); r.Refusal = models.RefusedBusy; return r },
		"terminal without a finish":    func() PlanRecord { r := base(); r.FinishedAt = nil; return r },
		"finish before start":          func() PlanRecord { r := base(); e := start.Add(-time.Second); r.FinishedAt = &e; return r },
		"updated before start":         func() PlanRecord { r := base(); r.UpdatedAt = start.Add(-time.Second); return r },
		"zero start":                   func() PlanRecord { r := base(); r.StartedAt = time.Time{}; return r },
		"interrupted with a result":    func() PlanRecord { r := base(); r.Outcome = "interrupted"; return r },
		"unknown outcome":              func() PlanRecord { r := base(); r.Outcome = "done"; return r },
		"empty phase":                  func() PlanRecord { r := base(); r.Phase = "  "; return r },
		"phase too long":               func() PlanRecord { r := base(); r.Phase = strings.Repeat("p", 65); return r },
		"summary too long":             func() PlanRecord { r := base(); r.Summary = strings.Repeat("s", 4097); return r },
		"output over the quiet limit":  func() PlanRecord { r := base(); r.Output = strings.Repeat("o", PlanQuietOutputBytes+1); return r },
		"invalid utf-8 in the summary": func() PlanRecord { r := base(); r.Summary = "a\xffb"; return r },
		"invalid utf-8 in the output":  func() PlanRecord { r := base(); r.Output = "a\xffb"; return r },
		"another mode":                 func() PlanRecord { r := base(); r.Mode = "full"; return r },
		"another version":              func() PlanRecord { r := base(); r.Version = 2; return r },
		"bad command id":               func() PlanRecord { r := base(); r.CommandID = "x"; return r },
	}
	for name, f := range mut {
		if err := f().Validate(); err == nil {
			t.Errorf("[AC-038] %s must not validate", name)
		}
	}
}

func TestPlanRecord_PD_AC081_ClassAndLimitsOfARecord(t *testing.T) {
	check := PlanRecord{Mode: PlanModeCheck}
	refusedOther := PlanRecord{Mode: "security_only", Result: PlanResultRefused}
	patch := PlanRecord{Mode: "security_only", Result: "installed"}
	if ClassifyPlanRecord(check) != ClassQuiet || ClassifyPlanRecord(refusedOther) != ClassQuiet || ClassifyPlanRecord(patch) != ClassPatch {
		t.Errorf("[AC-081] a Check now and any refusal are quiet, anything else is a patch record")
	}
	if check.OutputLimit() != PlanQuietOutputBytes || patch.OutputLimit() != PlanOutputBytes {
		t.Errorf("[AC-081] output limits: %d %d", check.OutputLimit(), patch.OutputLimit())
	}
	if check.RecordLimit() != MaxPlanQuietRecordBytes || patch.RecordLimit() != MaxPlanRecordBytes {
		t.Errorf("[AC-081] record limits: %d %d", check.RecordLimit(), patch.RecordLimit())
	}
	if l := PlanHistoryLimits(); l.PatchRecords != 15 || l.QuietRecords != 12 || l.PatchBytes != 4<<20 || l.QuietBytes != 2<<20+512<<10 {
		t.Errorf("[AC-081] history limits drifted: %+v", l)
	}
}

// Covers AC-078 (damage is found, not read through): a record that has a duplicate key, a field that
// this version does not know, or data after the object is damaged. The reader of the helper and the
// agent must refuse all three; a tolerant reader would let a damaged file pass as history.
func TestParsePlanRecord_PD_AC078_IsStrict(t *testing.T) {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	rec := PlanRecord{Version: 3, CommandID: reviewCheckID, Mode: "check", StartedAt: start, UpdatedAt: end, FinishedAt: &end,
		Phase: "finished", Outcome: "success", Result: "refreshed", Summary: "s"}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parsePlanRecord(data); err != nil {
		t.Fatalf("setup: the valid record must parse: %v", err)
	}
	s := string(data)
	for name, bad := range map[string]string{
		"duplicate key": strings.Replace(s, `"phase":"finished"`, `"phase":"finished","phase":"finished"`, 1),
		"unknown field": strings.Replace(s, `{`, `{"packages":["curl"],`, 1),
		"trailing data": s + `{"x":1}`,
		"trailing text": s + ` junk`,
		"not an object": `[` + s + `]`,
		"empty":         ``,
	} {
		if _, err := parsePlanRecord([]byte(bad)); err == nil {
			t.Errorf("[AC-078] a record with %s must be refused", name)
		}
	}
}

// Covers AC-070, NFR-005: the root budget of a Check now is 6 minutes, below the agent's 9.
func TestPlanBudget_PD_AC070_TheBudgetsAreOrdered(t *testing.T) {
	if !(CheckRefreshLimit < CheckBudget && CheckBudget < 9*time.Minute) {
		t.Errorf("[AC-070] refresh %v < root budget %v < agent limit 9m is the design", CheckRefreshLimit, CheckBudget)
	}
	if CheckBudget != 6*time.Minute || CheckRefreshLimit != 5*time.Minute {
		t.Errorf("[AC-070] budgets drifted: %v %v", CheckBudget, CheckRefreshLimit)
	}
}
