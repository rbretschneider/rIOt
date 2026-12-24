package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	scopeOwnerDevice = "dev-a"
	scopeOtherDevice = "dev-b"
	scopeProbeID     = "1"
)

func newScopeHandlers(t *testing.T) (*Handlers, *testutil.MockDeviceProbeRepo) {
	t.Helper()
	repo := testutil.NewMockDeviceProbeRepo()
	repo.Probes = []models.DeviceProbe{{ID: 1, DeviceID: scopeOwnerDevice, Name: "disk", Type: "shell", Enabled: true}}
	return &Handlers{deviceProbeRepo: repo}, repo
}

func scopeRequest(method, deviceID, body string) *http.Request {
	r := httptest.NewRequest(method, "/api/v1/devices/"+deviceID+"/device-probes/"+scopeProbeID, strings.NewReader(body))
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", deviceID)
	rc.URLParams.Add("pid", scopeProbeID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

func TestDeviceProbeScope_UpdateThroughOtherDevice_Returns404AndLeavesProbe(t *testing.T) {
	h, repo := newScopeHandlers(t)
	w := httptest.NewRecorder()
	h.UpdateDeviceProbe(w, scopeRequest(http.MethodPut, scopeOtherDevice, `{"name":"renamed","type":"shell"}`))
	assert.Equal(t, http.StatusNotFound, w.Code)
	require.Len(t, repo.Probes, 1)
	assert.Equal(t, "disk", repo.Probes[0].Name)
	assert.Equal(t, scopeOwnerDevice, repo.Probes[0].DeviceID)
}

func TestDeviceProbeScope_UpdateThroughOwner_Succeeds(t *testing.T) {
	h, repo := newScopeHandlers(t)
	w := httptest.NewRecorder()
	h.UpdateDeviceProbe(w, scopeRequest(http.MethodPut, scopeOwnerDevice, `{"name":"renamed","type":"shell"}`))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "renamed", repo.Probes[0].Name)
}

func TestDeviceProbeScope_DeleteThroughOtherDevice_Returns404AndKeepsProbe(t *testing.T) {
	h, repo := newScopeHandlers(t)
	w := httptest.NewRecorder()
	h.DeleteDeviceProbe(w, scopeRequest(http.MethodDelete, scopeOtherDevice, ""))
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Len(t, repo.Probes, 1)
}

func TestDeviceProbeScope_DeleteThroughOwner_Succeeds(t *testing.T) {
	h, repo := newScopeHandlers(t)
	w := httptest.NewRecorder()
	h.DeleteDeviceProbe(w, scopeRequest(http.MethodDelete, scopeOwnerDevice, ""))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, repo.Probes)
}

func TestDeviceProbeScope_ResultsThroughOtherDevice_Returns404(t *testing.T) {
	h, repo := newScopeHandlers(t)
	repo.Results = []models.DeviceProbeResult{{ProbeID: 1, DeviceID: scopeOwnerDevice, Success: true}}
	w := httptest.NewRecorder()
	h.GetDeviceProbeResults(w, scopeRequest(http.MethodGet, scopeOtherDevice, ""))
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.NotContains(t, w.Body.String(), "success")
}

func TestDeviceProbeScope_RunThroughOtherDevice_Returns404BeforeDispatch(t *testing.T) {
	h, _ := newScopeHandlers(t)
	w := httptest.NewRecorder()
	h.RunDeviceProbe(w, scopeRequest(http.MethodPost, scopeOtherDevice, ""))
	assert.Equal(t, http.StatusNotFound, w.Code)
}
