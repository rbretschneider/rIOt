package models

import "time"

type DeviceStatus string

const (
	DeviceStatusOnline  DeviceStatus = "online"
	DeviceStatusOffline DeviceStatus = "offline"
	DeviceStatusWarning DeviceStatus = "warning"
)

type Device struct {
	ID              string            `json:"id"`
	ShortID         string            `json:"short_id"`
	Hostname        string            `json:"hostname"`
	Arch            string            `json:"arch"`
	AgentVersion    string            `json:"agent_version,omitempty"`
	PrimaryIP       string            `json:"primary_ip,omitempty"`
	Status          DeviceStatus      `json:"status"`
	Location        string            `json:"location"`
	Tags            []string          `json:"tags"`
	DockerAvailable                bool `json:"docker_available"`
	DockerContainerCount           int  `json:"docker_container_count"`
	DockerAutoUpdateContainerCount int  `json:"docker_auto_update_container_count"`
	AutoPatch       bool              `json:"auto_patch"`
	// OSFamily is "linux", "windows", "macos" or "" (not reported or not
	// recognised). OSName is the reported name, for display only.
	OSFamily        string            `json:"os_family,omitempty"`
	OSName          string            `json:"os_name,omitempty"`
	HardwareProfile *HardwareProfile  `json:"hardware_profile,omitempty"`
	// SelfUpdate and SelfUpdateReason are the capability the agent reported at
	// registration (AGENT-UPDATE-001 AD-012); they are not sent to clients.
	SelfUpdate       string `json:"-"`
	SelfUpdateReason string `json:"-"`
	// ManualUpdate and ManualUpdateReason are computed from them and OSFamily by
	// ComputeManualUpdate wherever a device row is read.
	ManualUpdate       bool   `json:"manual_update"`
	ManualUpdateReason string `json:"manual_update_reason"`
	LastHeartbeat   *time.Time        `json:"last_heartbeat,omitempty"`
	LastTelemetry   *time.Time        `json:"last_telemetry,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

type HardwareProfile struct {
	CPUModel         string `json:"cpu_model"`
	CPUCores         int    `json:"cpu_cores"`
	CPUThreads       int    `json:"cpu_threads"`
	TotalRAMMB       int64  `json:"total_ram_mb"`
	BoardModel       string `json:"board_model,omitempty"`
	SerialNumber     string `json:"serial_number,omitempty"`
	BIOSVersion      string `json:"bios_version,omitempty"`
	BIOSDate         string `json:"bios_date,omitempty"`
	Virtualization   string `json:"virtualization,omitempty"`
}

type DeviceRegistration struct {
	Hostname        string           `json:"hostname"`
	Arch            string           `json:"arch"`
	AgentVersion    string           `json:"agent_version,omitempty"`
	Tags            []string         `json:"tags,omitempty"`
	DeviceID        string           `json:"device_id,omitempty"` // Set on re-registration
	HardwareProfile *HardwareProfile `json:"hardware_profile"`
	// SelfUpdate is absent from Linux agents and from agents older than AGENT-UPDATE-001.
	SelfUpdate *SelfUpdateReport `json:"self_update,omitempty"`
}

type DeviceRegistrationResponse struct {
	DeviceID string `json:"device_id"`
	ShortID  string `json:"short_id"`
	APIKey   string `json:"api_key"`
}
