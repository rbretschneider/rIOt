package server

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// diskDriveRoutes are the three admin routes of DISK-HEALTH-001.
var diskDriveRoutes = []struct{ method, target string }{
	{http.MethodGet, "/api/v1/devices/dev-1/disk-drives"},
	{http.MethodPut, "/api/v1/devices/dev-1/disk-drives/7"},
	{http.MethodDelete, "/api/v1/devices/dev-1/disk-drives/7"},
}

func TestDISKHEALTH001_FR029_DiskDriveRoutesRequireAnAdminSession(t *testing.T) {
	_, h := newRouterHarness(t, nil)

	for _, route := range diskDriveRoutes {
		t.Run(route.method+" without a session", func(t *testing.T) {
			rec := doRequest(h, route.method, route.target, func(r *http.Request) {
				r.Header.Set("Sec-Fetch-Site", "same-origin")
			})
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "an unauthenticated %s must be 401", route.method)
		})

		t.Run(route.method+" with only a device key", func(t *testing.T) {
			rec := doRequest(h, route.method, route.target, func(r *http.Request) {
				r.Header.Set("Sec-Fetch-Site", "same-origin")
				r.Header.Set("Authorization", "Bearer riot_device_key_0123456789")
				r.Header.Set("X-API-Key", "riot_device_key_0123456789")
			})
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "a device API key is not an admin session for %s", route.method)
		})

		t.Run(route.method+" with a forged session", func(t *testing.T) {
			rec := doRequest(h, route.method, route.target, func(r *http.Request) {
				r.Header.Set("Sec-Fetch-Site", "same-origin")
				r.AddCookie(&http.Cookie{Name: "riot_session", Value: "not.a.jwt"})
			})
			assert.Equal(t, http.StatusUnauthorized, rec.Code, "an invalid session cookie must be 401 for %s", route.method)
		})
	}
}
