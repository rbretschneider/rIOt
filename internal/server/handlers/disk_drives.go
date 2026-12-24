package handlers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
	"github.com/DesyncTheThird/rIOt/internal/server/diskhealth"
)

// maxDiskLabelBodyBytes bounds the PUT body; a label is at most 64 characters.
const maxDiskLabelBodyBytes = 4 << 10

// ListDiskDrives handles GET /api/v1/devices/{id}/disk-drives.
func (h *Handlers) ListDiskDrives(w http.ResponseWriter, r *http.Request) {
	entries, err := h.diskRegistryRepo.ListByDevice(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		slog.Error("list disk drives", "error", err.Error())
		http.Error(w, `{"error":"failed to list disk drives"}`, http.StatusInternalServerError)
		return
	}
	if entries == nil {
		entries = []models.DiskDriveRegistryEntry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

// diskLabelRequest is the PUT body. Label is a pointer so a missing or null
// label can be told apart from the empty string, which clears the label.
type diskLabelRequest struct {
	Label *string `json:"label"`
}

// SetDiskDriveLabel handles PUT /api/v1/devices/{id}/disk-drives/{did}.
// The row is addressed through the device in the URL: another device's row is a 404.
func (h *Handlers) SetDiskDriveLabel(w http.ResponseWriter, r *http.Request) {
	deviceID := chi.URLParam(r, "id")
	driveID, ok := parseDiskDriveID(w, r)
	if !ok {
		return
	}
	label, ok := readDiskLabel(w, r)
	if !ok {
		return
	}

	if err := h.diskRegistryRepo.SetLabel(r.Context(), deviceID, driveID, label); err != nil {
		writeDiskRegistryError(w, "set disk drive label", err)
		return
	}
	entry, err := h.diskRegistryRepo.GetByID(r.Context(), deviceID, driveID)
	if err != nil {
		writeDiskRegistryError(w, "read disk drive", err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// DeleteDiskDrive handles DELETE /api/v1/devices/{id}/disk-drives/{did}: the
// operator forgets a drive (for example after replacing it).
func (h *Handlers) DeleteDiskDrive(w http.ResponseWriter, r *http.Request) {
	driveID, ok := parseDiskDriveID(w, r)
	if !ok {
		return
	}
	if err := h.diskRegistryRepo.Delete(r.Context(), chi.URLParam(r, "id"), driveID); err != nil {
		writeDiskRegistryError(w, "delete disk drive", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func parseDiskDriveID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "did"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, `{"error":"invalid disk drive id"}`, http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

// readDiskLabel reads and validates the PUT body; on failure it has answered.
func readDiskLabel(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDiskLabelBodyBytes)
	var req diskLabelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, `{"error":"request body too large"}`, http.StatusRequestEntityTooLarge)
			return "", false
		}
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return "", false
	}
	if req.Label == nil {
		http.Error(w, `{"error":"label is required"}`, http.StatusBadRequest)
		return "", false
	}
	label, err := diskhealth.ValidateLabel(*req.Label)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return "", false
	}
	return label, true
}

func writeDiskRegistryError(w http.ResponseWriter, what string, err error) {
	if errors.Is(err, db.ErrNotFound) {
		http.Error(w, `{"error":"disk drive not found"}`, http.StatusNotFound)
		return
	}
	slog.Error(what, "error", err.Error())
	http.Error(w, `{"error":"failed to update disk drive"}`, http.StatusInternalServerError)
}
