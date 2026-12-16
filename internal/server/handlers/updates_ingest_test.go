package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/events"
	"github.com/DesyncTheThird/rIOt/internal/server/websocket"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

// PATCH-DASH-001 AD-011: the updates section is cleaned right after decoding,
// before the size check, storage and broadcast, and never rejects a report.

func mustJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func TestUpdatesIngest_PD_AC011_HugeReportIsCutAndStillAccepted(t *testing.T) {
	long := strings.Repeat("x", 10000)
	rows := make([]models.PendingUpdate, 5000)
	for i := range rows {
		rows[i] = models.PendingUpdate{Name: fmt.Sprintf("%s-%d", long, i), CurrentVer: long, NewVer: long, Source: long, Security: models.SecurityNo}
	}
	body := mustJSON(t, map[string]interface{}{"package_manager": "apt", "pending_updates": 5000, "updates": rows})

	stored, code, warnings := ingestUpdates(t, body)

	assert.Equal(t, http.StatusOK, code, "[AC-011] a report over every limit is accepted, never rejected")
	require.NotNil(t, stored)
	assert.Len(t, stored.Updates, models.MaxUpdateRows, "[AC-011] at most 1,000 rows are stored")
	for _, row := range stored.Updates {
		assert.LessOrEqual(t, utf8.RuneCountInString(row.Name), models.MaxUpdateTextRunes, "[AC-011] name cut to 128 characters")
		assert.LessOrEqual(t, utf8.RuneCountInString(row.CurrentVer), models.MaxUpdateTextRunes, "[AC-011] installed version cut")
		assert.LessOrEqual(t, utf8.RuneCountInString(row.NewVer), models.MaxUpdateTextRunes, "[AC-011] available version cut")
		assert.LessOrEqual(t, utf8.RuneCountInString(row.Source), models.MaxUpdateTextRunes, "[AC-011] source cut")
	}
	assert.Equal(t, 5000, stored.PendingUpdates, "[AC-011] the host's reported total survives, so the cut rows are still counted")
	assert.Empty(t, warnings, "[AC-011] a limit is not a warning")
}

func TestUpdatesIngest_PD_AC011_LimitsApplyBeforeTheSizeCheck(t *testing.T) {
	// 3,000 rows of 10,000 characters is about 30 MB, over the 20 MB snapshot
	// limit. Cut first, the report is small and is stored instead of rejected.
	long := strings.Repeat("y", 10000)
	rows := make([]models.PendingUpdate, 3000)
	for i := range rows {
		rows[i] = models.PendingUpdate{Name: fmt.Sprintf("p%d", i), NewVer: long}
	}
	_, code, _ := ingestUpdates(t, mustJSON(t, map[string]interface{}{"package_manager": "apt", "updates": rows}))
	assert.Equal(t, http.StatusOK, code, "[AC-011] the size check sees the cut report, not the raw one")
}

func TestUpdatesIngest_PD_AC054_ControlAndBidirectionalCharactersAreRemoved(t *testing.T) {
	rows := []models.PendingUpdate{{
		Name: "evil‮pkg\x00", CurrentVer: "1​.0\n", NewVer: "2⁦.0", Source: "sta‭ble",
	}}
	stored, code, _ := ingestUpdates(t, mustJSON(t, map[string]interface{}{"package_manager": "apt", "updates": rows}))
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, stored)
	require.Len(t, stored.Updates, 1)
	assert.Equal(t, "evilpkg", stored.Updates[0].Name, "[AC-054] control and bidirectional characters are removed from the name")
	assert.Equal(t, "1.0", stored.Updates[0].CurrentVer, "[AC-054] zero-width and line characters are removed from a version")
	assert.Equal(t, "2.0", stored.Updates[0].NewVer, "[AC-054] bidirectional isolates are removed")
	assert.Equal(t, "stable", stored.Updates[0].Source, "[AC-054] and from the source")
}

func TestUpdatesIngest_PD_AC011_SecurityRowsSurviveTheCut(t *testing.T) {
	rows := make([]models.PendingUpdate, 0, 1500)
	for i := 0; i < 1490; i++ {
		rows = append(rows, models.PendingUpdate{Name: fmt.Sprintf("plain-%04d", i), Security: models.SecurityNo})
	}
	for i := 0; i < 10; i++ {
		rows = append(rows, models.PendingUpdate{Name: fmt.Sprintf("sec-%02d", i), Security: models.SecurityYes, IsSecurity: true})
	}
	stored, code, _ := ingestUpdates(t, mustJSON(t, map[string]interface{}{"package_manager": "apt", "pending_updates": 1500, "pending_security_count": 10, "updates": rows}))
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, stored)
	require.Len(t, stored.Updates, 1000)
	security := 0
	for _, row := range stored.Updates {
		if row.Security == models.SecurityYes {
			security++
		}
	}
	assert.Equal(t, 10, security, "[AC-011] the security rows are kept even when an agent sent them last")
	assert.Equal(t, "sec-00", stored.Updates[0].Name, "[AC-011] security rows come first, in their order")
}

func TestUpdatesIngest_PD_AC011_CountsAreHeldToTheirBounds(t *testing.T) {
	body := `{"package_manager":"apt","pending_updates":-5,"pending_security_count":9000000000,"pending_reboot_class_count":-1,"total_installed":-3,
		"updates":[{"name":"a","class":"weird"},{"name":"b","class":"kernel"}]}`
	stored, code, _ := ingestUpdates(t, body)
	require.Equal(t, http.StatusOK, code, "[AC-011] hostile numbers never reject a report")
	require.NotNil(t, stored)
	assert.Equal(t, 2, stored.PendingUpdates, "[AC-011] the total is raised to the rows kept")
	assert.Equal(t, 2, stored.PendingSecurityCount, "[AC-011] the security count cannot exceed the total")
	assert.Equal(t, 0, stored.PendingRebootClassCount, "[AC-011] no count is negative")
	assert.Equal(t, 0, stored.TotalInstalled, "[AC-011] no count is negative")
	assert.Equal(t, "", stored.Updates[0].Class, "[AC-011] an unknown class is dropped")
	assert.Equal(t, "kernel", stored.Updates[1].Class, "[AC-011] a known class stays")
}

func TestUpdatesIngest_PD_AC011_TextsAndListsAreBounded(t *testing.T) {
	reasons := make([]string, 30)
	held := make([]string, 1500)
	for i := range reasons {
		reasons[i] = "reason " + strings.Repeat("r", 500)
	}
	for i := range held {
		held[i] = fmt.Sprintf("held-%d-%s", i, strings.Repeat("h", 300))
	}
	body := mustJSON(t, map[string]interface{}{
		"package_manager": strings.Repeat("p", 500), "pending_kernel_version": strings.Repeat("k", 500),
		"hold_enforcement": strings.Repeat("e", 500), "reboot_required_reasons": reasons, "held_packages": held,
		"release_upgrade": map[string]string{"status": "available", "name": strings.Repeat("n", 500)},
		"other_holds":     map[string]interface{}{"status": "ok", "total": 99999999999, "packages": held},
		"patch_actions":   []string{"check", "bogus", "check", "selected"},
		"platform":        "evil",
	})
	stored, code, _ := ingestUpdates(t, body)
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, stored)
	assert.LessOrEqual(t, utf8.RuneCountInString(stored.PackageManager), 64, "[AC-011] package manager is bounded")
	assert.LessOrEqual(t, utf8.RuneCountInString(stored.PendingKernelVersion), 64, "[AC-011] kernel version is bounded")
	assert.LessOrEqual(t, utf8.RuneCountInString(stored.HoldEnforcement), 64, "[AC-011] hold enforcement is bounded")
	assert.Len(t, stored.RebootRequiredReasons, 8, "[AC-011] reboot reasons are limited to 8")
	assert.Len(t, stored.HeldPackages, models.MaxHeldNames, "[AC-011] held list limited to 1,000 names")
	assert.LessOrEqual(t, utf8.RuneCountInString(stored.HeldPackages[0]), 128, "[AC-011] each held name cut to 128 characters")
	assert.Len(t, stored.OtherHolds.Packages, models.MaxHeldNames, "[AC-011] foreign holds limited to 1,000 names")
	assert.Equal(t, models.MaxPendingUpdatesTotal, stored.OtherHolds.Total, "[AC-011] the foreign hold total is bounded")
	assert.LessOrEqual(t, utf8.RuneCountInString(stored.ReleaseUpgrade.Name), 128, "[AC-011] release name is bounded")
	require.NotNil(t, stored.PatchActions)
	assert.Equal(t, models.PatchActionList{"check", "selected"}, *stored.PatchActions, "[AC-011] only known, distinct actions stay")
	assert.Equal(t, "", stored.Platform, "[AC-011] an unknown platform is dropped")
}

func TestUpdatesIngest_PD_AC004_OldAgentReportIsStoredAsSent(t *testing.T) {
	stored, code, _ := ingestUpdates(t, `{"package_manager":"apt","pending_updates":30,"pending_security_count":7}`)
	require.Equal(t, http.StatusOK, code, "[AC-004] a report without the new fields is accepted")
	require.NotNil(t, stored)
	assert.Equal(t, 30, stored.PendingUpdates, "[AC-004] totals are unchanged")
	assert.Equal(t, 7, stored.PendingSecurityCount, "[AC-004] totals are unchanged")
	assert.Nil(t, stored.PatchActions, "[AC-004] an absent patch_actions stays absent: it means an old agent")
	assert.Nil(t, stored.LastCheckTime, "[AC-004] an absent list time stays absent")
}

func TestUpdatesIngest_PD_AC011_NilSectionIsLeftAlone(t *testing.T) {
	assert.NotPanics(t, func() { limitUpdatesSection(nil) }, "[AC-011] a report without an updates section is valid")
}

// broadcastSpy records what the hub is asked to broadcast.
type broadcastSpy struct {
	*websocket.Hub
	mu  sync.Mutex
	got []*models.FullTelemetryData
}

func (s *broadcastSpy) BroadcastTelemetry(_ string, data *models.FullTelemetryData, _, _ time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, data)
}

func TestUpdatesIngest_PD_AC011_BroadcastCarriesTheCutSection(t *testing.T) {
	hub := websocket.NewHub()
	go hub.Run()
	spy := &broadcastSpy{Hub: hub}
	telRepo := testutil.NewMockTelemetryRepo()
	devRepo := testutil.NewMockDeviceRepo()
	devRepo.Devices["dev-1"] = &models.Device{ID: "dev-1", Hostname: "host"}
	gen := events.NewGenerator(testutil.NewMockEventRepo(), hub, testutil.NewMockAlertRuleRepo(), testutil.NewMockDispatcher(), testutil.NewMockCommandRepo())
	h := &Handlers{telemetry: telRepo, devices: devRepo, hub: spy, eventGen: gen}

	rows := make([]models.PendingUpdate, 2500)
	for i := range rows {
		rows[i] = models.PendingUpdate{Name: fmt.Sprintf("%s-%d", strings.Repeat("z", 400), i)}
	}
	body := `{"device_id":"dev-1","data":{"updates":` + mustJSON(t, map[string]interface{}{"package_manager": "apt", "updates": rows}) + `}}`
	r := chi.NewRouter()
	r.Post("/api/v1/devices/{id}/telemetry", h.Telemetry)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/devices/dev-1/telemetry", strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	spy.mu.Lock()
	defer spy.mu.Unlock()
	require.Len(t, spy.got, 1, "the report is broadcast once")
	require.NotNil(t, spy.got[0].Updates)
	assert.Len(t, spy.got[0].Updates.Updates, models.MaxUpdateRows, "[AC-011] the broadcast carries at most 1,000 rows")
	assert.LessOrEqual(t, utf8.RuneCountInString(spy.got[0].Updates.Updates[0].Name), 128, "[AC-011] and cut names")
}
