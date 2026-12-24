package testutil

import (
	"context"
	"sync"

	"github.com/DesyncTheThird/rIOt/internal/models"
	"github.com/DesyncTheThird/rIOt/internal/server/db"
)

// MockDiskRegistryRepo is an in-memory db.DiskRegistryRepository with the same
// device scoping and label rules as the PostgreSQL one: Apply never writes the
// label, and id-addressed calls are scoped to the device.
type MockDiskRegistryRepo struct {
	mu     sync.Mutex
	Rows   []models.DiskDriveRegistryEntry
	NextID int64
	// ListErr and ApplyErr make the corresponding call fail.
	ListErr  error
	ApplyErr error
	// ApplyCalls counts Apply calls, including the ones that fail.
	ApplyCalls int
}

func NewMockDiskRegistryRepo() *MockDiskRegistryRepo {
	return &MockDiskRegistryRepo{NextID: 1}
}

func (m *MockDiskRegistryRepo) ListByDevice(_ context.Context, deviceID string) ([]models.DiskDriveRegistryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ListErr != nil {
		return nil, m.ListErr
	}
	out := []models.DiskDriveRegistryEntry{}
	for _, row := range m.Rows {
		if row.DeviceID == deviceID {
			out = append(out, row)
		}
	}
	return out, nil
}

func (m *MockDiskRegistryRepo) Apply(_ context.Context, deviceID string, writes []models.DiskDriveRegistryEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ApplyCalls++
	if m.ApplyErr != nil {
		return m.ApplyErr
	}
	for _, w := range writes {
		i := m.indexOf(deviceID, w.Serial)
		if i < 0 {
			w.ID, w.DeviceID, w.Label = m.NextID, deviceID, ""
			m.NextID++
			m.Rows = append(m.Rows, w)
			continue
		}
		w.ID, w.DeviceID, w.Label, w.FirstSeenAt = m.Rows[i].ID, deviceID, m.Rows[i].Label, m.Rows[i].FirstSeenAt
		m.Rows[i] = w
	}
	return nil
}

func (m *MockDiskRegistryRepo) GetByID(_ context.Context, deviceID string, id int64) (*models.DiskDriveRegistryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfID(deviceID, id)
	if i < 0 {
		return nil, db.ErrNotFound
	}
	row := m.Rows[i]
	return &row, nil
}

func (m *MockDiskRegistryRepo) SetLabel(_ context.Context, deviceID string, id int64, label string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfID(deviceID, id)
	if i < 0 {
		return db.ErrNotFound
	}
	m.Rows[i].Label = label
	return nil
}

func (m *MockDiskRegistryRepo) Delete(_ context.Context, deviceID string, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOfID(deviceID, id)
	if i < 0 {
		return db.ErrNotFound
	}
	m.Rows = append(m.Rows[:i], m.Rows[i+1:]...)
	return nil
}

// Row returns a copy of the row of the serial, or false.
func (m *MockDiskRegistryRepo) Row(deviceID, serial string) (models.DiskDriveRegistryEntry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexOf(deviceID, serial)
	if i < 0 {
		return models.DiskDriveRegistryEntry{}, false
	}
	return m.Rows[i], true
}

func (m *MockDiskRegistryRepo) indexOf(deviceID, serial string) int {
	for i, row := range m.Rows {
		if row.DeviceID == deviceID && row.Serial == serial {
			return i
		}
	}
	return -1
}

func (m *MockDiskRegistryRepo) indexOfID(deviceID string, id int64) int {
	for i, row := range m.Rows {
		if row.DeviceID == deviceID && row.ID == id {
			return i
		}
	}
	return -1
}
