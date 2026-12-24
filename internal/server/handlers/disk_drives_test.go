package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/testutil"
)

const (
	diskDeviceA = "dev-a"
	diskDeviceB = "dev-b"
)

// diskDrivesFixture serves the three disk-drive handlers on the real URL shapes
// over a fake registry holding one drive on device A and one on device B.
type diskDrivesFixture struct {
	t        *testing.T
	registry *testutil.MockDiskRegistryRepo
	router   http.Handler
	driveA   models.DiskDriveRegistryEntry
	driveB   models.DiskDriveRegistryEntry
}

func newDiskDrivesFixture(t *testing.T) *diskDrivesFixture {
	t.Helper()
	registry := testutil.NewMockDiskRegistryRepo()
	h := &Handlers{diskRegistryRepo: registry}
	r := chi.NewRouter()
	r.Get("/api/v1/devices/{id}/disk-drives", h.ListDiskDrives)
	r.Put("/api/v1/devices/{id}/disk-drives/{did}", h.SetDiskDriveLabel)
	r.Delete("/api/v1/devices/{id}/disk-drives/{did}", h.DeleteDiskDrive)

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	seed := func(device, serial string) models.DiskDriveRegistryEntry {
		require.NoError(t, registry.Apply(context.Background(), device,
			[]models.DiskDriveRegistryEntry{{Serial: serial, Model: "WDC", LastName: "sda", FirstSeenAt: now, LastSeenAt: now}}))
		row, ok := registry.Row(device, serial)
		require.True(t, ok)
		return row
	}
	return &diskDrivesFixture{t: t, registry: registry, router: r,
		driveA: seed(diskDeviceA, "SER-A"), driveB: seed(diskDeviceB, "SER-B")}
}

func (f *diskDrivesFixture) do(method, device string, id int64, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	target := "/api/v1/devices/" + device + "/disk-drives"
	if id != 0 {
		target += "/" + strconv.FormatInt(id, 10)
	}
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *diskDrivesFixture) label(device, serial string) string {
	f.t.Helper()
	row, ok := f.registry.Row(device, serial)
	require.True(f.t, ok, "row %s/%s must exist", device, serial)
	return row.Label
}

func TestDISKHEALTH001_FR026_ListReturnsOnlyTheDevicesDrives(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodGet, diskDeviceA, 0, "")

	require.Equal(t, http.StatusOK, rec.Code)
	var got []models.DiskDriveRegistryEntry
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
	require.Len(t, got, 1, "device B's drive must not be listed")
	assert.Equal(t, "SER-A", got[0].Serial)
	assert.NotContains(t, rec.Body.String(), "missing_notified_at", "internal cooldown columns are not part of the API")
}

func TestDISKHEALTH001_FR026_ListIsAnEmptyArrayNotNull(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodGet, "dev-empty", 0, "")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())
}

func TestDISKHEALTH001_AC011_ValidLabelIsStoredAndTrimmed(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"  parity  "}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "parity", f.label(diskDeviceA, "SER-A"), "the label is trimmed and stored")
	var got models.DiskDriveRegistryEntry
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
	assert.Equal(t, "parity", got.Label, "the updated entry is returned")
}

func TestDISKHEALTH001_AC011_EmptyLabelClearsIt(t *testing.T) {
	f := newDiskDrivesFixture(t)
	require.Equal(t, http.StatusOK, f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"d3"}`).Code)

	rec := f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":""}`)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "", f.label(diskDeviceA, "SER-A"), "an empty string clears the label")
}

func TestDISKHEALTH001_AC011_InvalidLabelsAreRejectedWith400(t *testing.T) {
	cases := map[string]string{
		"65 characters":     `{"label":"` + strings.Repeat("x", 65) + `"}`,
		"newline":           `{"label":"a\nb"}`,
		"control character": `{"label":"a\u0007b"}`,
		"bidi override":     `{"label":"a‮b"}`,
		"missing label":     `{}`,
		"null label":        `{"label":null}`,
		"wrong type":        `{"label":5}`,
		"not json":          `label=d3`,
		"empty body":        ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f := newDiskDrivesFixture(t)
			require.Equal(t, http.StatusOK, f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"keep"}`).Code)

			rec := f.do(http.MethodPut, diskDeviceA, f.driveA.ID, body)

			assert.Equal(t, http.StatusBadRequest, rec.Code, "body %q must be a 400", body)
			assert.Equal(t, "keep", f.label(diskDeviceA, "SER-A"), "a rejected label must not change the stored one")
		})
	}
}

func TestDISKHEALTH001_AC011_LabelOf64CharactersIsAccepted(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"`+strings.Repeat("x", 64)+`"}`)

	assert.Equal(t, http.StatusOK, rec.Code, "64 characters is the limit and is allowed")
}

func TestDISKHEALTH001_AC011_OversizedBodyIsRejected(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"`+strings.Repeat("x", 8<<10)+`"}`)

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, "the body is bounded at 4 KiB")
	assert.Equal(t, "", f.label(diskDeviceA, "SER-A"))
}

func TestDISKHEALTH001_AC011_UnknownDriveIs404(t *testing.T) {
	f := newDiskDrivesFixture(t)

	assert.Equal(t, http.StatusNotFound, f.do(http.MethodPut, diskDeviceA, 9999, `{"label":"x"}`).Code, "PUT unknown id")
	assert.Equal(t, http.StatusNotFound, f.do(http.MethodDelete, diskDeviceA, 9999, "").Code, "DELETE unknown id")
}

func TestDISKHEALTH001_AC011_NonNumericIDIs400(t *testing.T) {
	f := newDiskDrivesFixture(t)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/devices/dev-a/disk-drives/not-a-number", strings.NewReader(`{"label":"x"}`))
	rec := httptest.NewRecorder()

	f.router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestDISKHEALTH001_FR027_AnotherDevicesDriveIs404AndUntouched(t *testing.T) {
	f := newDiskDrivesFixture(t)

	put := f.do(http.MethodPut, diskDeviceA, f.driveB.ID, `{"label":"stolen"}`)
	del := f.do(http.MethodDelete, diskDeviceA, f.driveB.ID, "")

	assert.Equal(t, http.StatusNotFound, put.Code, "device B's row addressed through device A's URL: PUT")
	assert.Equal(t, http.StatusNotFound, del.Code, "device B's row addressed through device A's URL: DELETE")
	assert.Equal(t, "", f.label(diskDeviceB, "SER-B"), "device B's label is untouched")
	_, stillThere := f.registry.Row(diskDeviceB, "SER-B")
	assert.True(t, stillThere, "device B's row is not deleted")
}

func TestDISKHEALTH001_AC012_DeleteForgetsTheDrive(t *testing.T) {
	f := newDiskDrivesFixture(t)

	rec := f.do(http.MethodDelete, diskDeviceA, f.driveA.ID, "")

	require.Equal(t, http.StatusOK, rec.Code)
	_, exists := f.registry.Row(diskDeviceA, "SER-A")
	assert.False(t, exists, "the registry row is gone")
	assert.Equal(t, http.StatusNotFound, f.do(http.MethodDelete, diskDeviceA, f.driveA.ID, "").Code, "forgetting twice is a 404")
}

func TestDISKHEALTH001_AC012_ForgottenDriveReRegistersOnTheNextSnapshot(t *testing.T) {
	f := newDiskDrivesFixture(t)
	require.Equal(t, http.StatusOK, f.do(http.MethodPut, diskDeviceA, f.driveA.ID, `{"label":"old"}`).Code)
	require.Equal(t, http.StatusOK, f.do(http.MethodDelete, diskDeviceA, f.driveA.ID, "").Code)

	now := time.Now().UTC()
	require.NoError(t, f.registry.Apply(context.Background(), diskDeviceA,
		[]models.DiskDriveRegistryEntry{{Serial: "SER-A", FirstSeenAt: now, LastSeenAt: now}}))

	row, ok := f.registry.Row(diskDeviceA, "SER-A")
	require.True(t, ok, "the telemetry write registers the drive afresh")
	assert.Equal(t, "", row.Label, "without the old label")
}
