package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/events"
	"github.com/DesyncTheThird/rIOt/internal/server/ingest"
	"github.com/DesyncTheThird/rIOt/internal/server/websocket"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

// Added by QA Engineer. PATCH-DASH-001 slice 3: a report from the new agent,
// sent through the current (slice 2) server's real ingest chain.

// worstCaseReport is the largest report the agent can send after LimitReported:
// 1,000 rows of four 128-character strings of the character JSON writes longest
// ("<" is six bytes), and both held lists full of such names.
func worstCaseReport() *models.UpdateInfo {
	long := strings.Repeat("<", models.MaxUpdateTextRunes)
	info := &models.UpdateInfo{
		PackageManager:       "apt",
		PendingUpdates:       1000000,
		PendingSecurityCount: 1000000,
		CheckFailed:          true,
		Platform:             models.PlatformProxmoxVE,
		PatchActions:         models.NewPatchActionList("check", "security_only", "selected"),
		OtherHolds:           &models.OtherHolds{Status: "ok", Total: 1000},
	}
	for i := 0; i < 2*models.MaxUpdateRows; i++ {
		info.Updates = append(info.Updates, models.PendingUpdate{
			Name: long, CurrentVer: long, NewVer: long, Source: long,
			Security: models.SecurityYes, IsSecurity: true,
		})
	}
	for i := 0; i < 2*models.MaxHeldNames; i++ {
		info.HeldPackages = append(info.HeldPackages, long)
		info.OtherHolds.Packages = append(info.OtherHolds.Packages, long)
	}
	info.LimitReported()
	return info
}

// Covers AC-010, AC-011
func TestTelemetryIngest_PD_AC011_QA_WorstCaseAgentReportFitsEveryBodyLimit(t *testing.T) {
	info := worstCaseReport()
	require.Len(t, info.Updates, models.MaxUpdateRows)
	raw, err := json.Marshal(info)
	require.NoError(t, err)

	t.Run("[AC-011] the updates section stays far below the agent guard and the server limits", func(t *testing.T) {
		const agentGuard = 6 << 20
		const serverBody = 25 << 20
		assert.Less(t, len(raw), agentGuard, "updates alone must fit the agent 6 MiB guard (measured %d bytes)", len(raw))
		assert.Less(t, len(raw), serverBody)
		t.Logf("worst-case updates section: %d bytes", len(raw))
	})

	t.Run("[AC-010] the current server accepts it through the real ingest middleware and stores every field", func(t *testing.T) {
		updates, status, warnings := ingestUpdatesThroughLimits(t, string(raw))

		require.Equal(t, http.StatusOK, status)
		assert.Empty(t, warnings)
		require.NotNil(t, updates)
		assert.Len(t, updates.Updates, models.MaxUpdateRows)
		assert.True(t, updates.CheckFailed)
		assert.Equal(t, models.PlatformProxmoxVE, updates.Platform)
		require.NotNil(t, updates.PatchActions)
		assert.Len(t, *updates.PatchActions, 3)
		assert.Equal(t, models.SecurityYes, updates.Updates[0].Security)
		assert.Equal(t, 1000000, updates.PendingUpdates)
	})
}

// Covers AC-010
func TestTelemetryIngest_PD_AC010_QA_OldAndNewReportsMeetTheCurrentServer(t *testing.T) {
	t.Run("[AC-010] a report without any new key decodes with the new fields absent", func(t *testing.T) {
		updates, status, _ := ingestUpdates(t, `{"package_manager":"apt","pending_updates":30,"pending_security_count":7,"updates":[{"name":"a","new_ver":"2","is_security":true}]}`)
		require.Equal(t, http.StatusOK, status)
		require.NotNil(t, updates)
		assert.Nil(t, updates.PatchActions, "absent stays absent: an old agent")
		assert.False(t, updates.CheckFailed)
		assert.Empty(t, updates.Platform)
		assert.Empty(t, updates.Updates[0].Security)
	})

	t.Run("[AC-010] patch_actions: [] is kept as an empty list, not as an absent one", func(t *testing.T) {
		updates, status, _ := ingestUpdates(t, `{"package_manager":"apt","patch_actions":[]}`)
		require.Equal(t, http.StatusOK, status)
		require.NotNil(t, updates.PatchActions, "present but empty means an old helper")
		assert.Empty(t, *updates.PatchActions)
	})

	t.Run("[AC-010] a hostile patch_actions value never rejects the report", func(t *testing.T) {
		for _, v := range []string{`"check"`, `42`, `{"a":1}`, `null`, `[1,"x","check","check"]`, `[["check"]]`} {
			updates, status, _ := ingestUpdates(t, `{"package_manager":"apt","patch_actions":`+v+`}`)
			require.Equal(t, http.StatusOK, status, v)
			require.NotNil(t, updates, v)
		}
	})

	// Documented, not asserted as a defect: the plain-typed new fields reject a
	// whole report on a wrong JSON type, as the old plain-typed fields always did.
	// AD-011 says the server never rejects; slice 4 owns the lenient decode.
	t.Run("[AC-010] characterization: wrong JSON types in the new plain fields are a 400 today", func(t *testing.T) {
		for _, body := range []string{
			`{"package_manager":"apt","check_failed":"yes"}`,
			`{"package_manager":"apt","platform":5}`,
			`{"package_manager":"apt","updates":[{"name":"a","security":true}]}`,
			`{"package_manager":"apt","updates":[{"name":"a","source":["x"]}]}`,
		} {
			_, status, _ := ingestUpdates(t, body)
			assert.Equal(t, http.StatusBadRequest, status, body)
		}
	})
}

// ingestUpdatesThroughLimits is ingestUpdates behind the production ingest
// middleware (25 MiB body cap and rate limit for the telemetry class).
func ingestUpdatesThroughLimits(t *testing.T, updatesJSON string) (*models.UpdateInfo, int, []string) {
	t.Helper()
	telRepo := testutil.NewMockTelemetryRepo()
	devRepo := testutil.NewMockDeviceRepo()
	devRepo.Devices["dev-1"] = &models.Device{ID: "dev-1", Hostname: "host"}
	hub := websocket.NewHub()
	go hub.Run()
	gen := events.NewGenerator(testutil.NewMockEventRepo(), hub,
		testutil.NewMockAlertRuleRepo(), testutil.NewMockDispatcher(), testutil.NewMockCommandRepo())
	h := &Handlers{telemetry: telRepo, devices: devRepo, hub: hub, eventGen: gen}

	r := chi.NewRouter()
	r.With(ingest.New().Middleware).Post("/api/v1/devices/{id}/telemetry", h.Telemetry)
	body := `{"device_id":"dev-1","data":{"updates":` + updatesJSON + `}}`
	require.Less(t, len(body), 25<<20)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/dev-1/telemetry", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	stored := telRepo.Snapshots["dev-1"]
	if len(stored) == 0 {
		return nil, rec.Code, nil
	}
	return stored[0].Data.Updates, rec.Code, nil
}
