package server

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// GET /api/v1/fleet/updates sits in the admin session group, with the other
// fleet endpoints (PATCH-DASH-001 AD-009, AC-026).

func TestRouter_PD_AC026_FleetUpdatesRequiresAnAdminSession(t *testing.T) {
	_, h := newRouterHarness(t, nil)

	for _, target := range []string{"/api/v1/fleet/updates", "/api/v1/fleet/updates?device=dev-1"} {
		rec := doRequest(h, http.MethodGet, target, nil)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "[AC-026] %s without a session must be refused", target)

		rec = doRequest(h, http.MethodGet, target, func(r *http.Request) { r.Header.Set("X-rIOt-Key", "a-device-key") })
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "[AC-026] %s: a device key is not an admin session", target)
	}
}

func TestRouter_PD_AC026_FleetUpdatesHasTheSameGateAsPatchStatus(t *testing.T) {
	_, h := newRouterHarness(t, nil)

	updates := doRequest(h, http.MethodGet, "/api/v1/fleet/updates", nil)
	patchStatus := doRequest(h, http.MethodGet, "/api/v1/fleet/patch-status", nil)
	assert.Equal(t, patchStatus.Code, updates.Code, "[AC-026] the new endpoint is refused exactly like its neighbour")
	assert.Equal(t, patchStatus.Body.String(), updates.Body.String(), "[AC-026] with the same body")
}
