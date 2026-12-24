package models

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// HeartbeatData is the lightweight ping payload.
type HeartbeatData struct {
	Uptime               uint64  `json:"uptime"`
	CPUPercent           float64 `json:"cpu_percent"`
	MemPercent           float64 `json:"mem_percent"`
	LoadAvg1m            float64 `json:"load_avg_1m"`
	DiskRootPercent      float64 `json:"disk_root_percent"`
	DiskReadBytesPerSec  float64 `json:"disk_read_bytes_sec,omitempty"`
	DiskWriteBytesPerSec float64 `json:"disk_write_bytes_sec,omitempty"`
	DiskIOPercent        float64 `json:"disk_io_percent,omitempty"`
	NetRxBytesPerSec     float64 `json:"net_rx_bytes_sec,omitempty"`
	NetTxBytesPerSec     float64 `json:"net_tx_bytes_sec,omitempty"`
	AgentVersion         string  `json:"agent_version,omitempty"`
	LogErrors            int     `json:"log_errors,omitempty"`
}

// Heartbeat wraps a heartbeat with metadata.
type Heartbeat struct {
	ID        int64         `json:"id,omitempty"`
	DeviceID  string        `json:"device_id"`
	Timestamp time.Time     `json:"timestamp"`
	Data      HeartbeatData `json:"data"`
}

// LogEntry represents a single journal log entry from a device.
type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Priority  int       `json:"priority"`
	Unit      string    `json:"unit"`
	Message   string    `json:"message"`
}

// FullTelemetryData contains all collected system information.
type FullTelemetryData struct {
	Trimmed          bool                `json:"trimmed,omitempty"`
	DroppedSections  []string            `json:"dropped_sections,omitempty"`
	DockerInventory  *DockerInventory    `json:"docker_inventory,omitempty"`
	System           *SystemInfo         `json:"system,omitempty"`
	OS               *OSInfo             `json:"os,omitempty"`
	CPU              *CPUInfo            `json:"cpu,omitempty"`
	Memory           *MemoryInfo         `json:"memory,omitempty"`
	Disks            *DiskInfo           `json:"disks,omitempty"`
	Network          *NetworkInfo        `json:"network,omitempty"`
	Updates          *UpdateInfo         `json:"updates,omitempty"`
	Services         []ServiceInfo       `json:"services,omitempty"`
	Procs            *ProcessInfo        `json:"processes,omitempty"`
	Docker           *DockerInfo         `json:"docker,omitempty"`
	Security         *SecurityInfo       `json:"security,omitempty"`
	Logs             []LogEntry          `json:"logs,omitempty"`
	UPS              *UPSInfo            `json:"ups,omitempty"`
	WebServers       *WebServerInfo      `json:"web_servers,omitempty"`
	USB              *USBInfo            `json:"usb,omitempty"`
	Hardware         *HardwareInfo       `json:"hardware,omitempty"`
	CronJobs         *CronInfo           `json:"cron_jobs,omitempty"`
	ContainerLogs    []ContainerLogEntry `json:"container_logs,omitempty"`
	ContainerLogGaps []ContainerLogGap   `json:"container_log_gaps,omitempty"`
	GPUTelemetry     *GPUTelemetry       `json:"gpu_telemetry,omitempty"`
}

// GPUDeviceMetrics holds runtime metrics for a single NVIDIA GPU.
// Pointer fields are nil when nvidia-smi reports [Not Supported] or N/A.
type GPUDeviceMetrics struct {
	Index           int      `json:"index"`
	Name            string   `json:"name"`
	UUID            string   `json:"uuid"`
	PCIBusID        string   `json:"pci_bus_id"`
	TemperatureC    *int     `json:"temperature_c,omitempty"`
	FanSpeedPercent *int     `json:"fan_speed_percent,omitempty"`
	UtilizationPct  *int     `json:"utilization_pct,omitempty"`
	MemUtilPct      *int     `json:"mem_util_pct,omitempty"`
	MemUsedMiB      *int     `json:"mem_used_mib,omitempty"`
	MemTotalMiB     *int     `json:"mem_total_mib,omitempty"`
	PowerDrawW      *float64 `json:"power_draw_w,omitempty"`
	PowerLimitW     *float64 `json:"power_limit_w,omitempty"`
}

// GPUTelemetry holds runtime GPU metrics for all GPUs on a host.
type GPUTelemetry struct {
	GPUs []GPUDeviceMetrics `json:"gpus"`
}

// TelemetrySnapshot wraps full telemetry with metadata.
type TelemetrySnapshot struct {
	ID        int64             `json:"id,omitempty"`
	DeviceID  string            `json:"device_id"`
	Timestamp time.Time         `json:"timestamp"`
	Data      FullTelemetryData `json:"data"`
}

// SystemInfo holds hardware identity info.
type SystemInfo struct {
	Hostname       string `json:"hostname"`
	DeviceUUID     string `json:"device_uuid"`
	Arch           string `json:"arch"`
	CPUModel       string `json:"cpu_model"`
	CPUCores       int    `json:"cpu_cores"`
	CPUThreads     int    `json:"cpu_threads"`
	TotalRAMMB     int64  `json:"total_ram_mb"`
	BoardModel     string `json:"board_model,omitempty"`
	SerialNumber   string `json:"serial_number,omitempty"`
	BIOSVersion    string `json:"bios_version,omitempty"`
	BIOSDate       string `json:"bios_date,omitempty"`
	Virtualization string `json:"virtualization,omitempty"`
}

// OSInfo holds operating system details.
type OSInfo struct {
	Name       string `json:"name"`
	ID         string `json:"id"`
	Version    string `json:"version"`
	Codename   string `json:"codename,omitempty"`
	Kernel     string `json:"kernel"`
	KernelArch string `json:"kernel_arch"`
	InitSystem string `json:"init_system,omitempty"`
	BootTime   int64  `json:"boot_time"`
	Uptime     uint64 `json:"uptime"`
	Timezone   string `json:"timezone,omitempty"`
	Locale     string `json:"locale,omitempty"`
}

// CPUInfo holds CPU metrics.
type CPUInfo struct {
	UsagePercent float64   `json:"usage_percent"`
	PerCore      []float64 `json:"per_core,omitempty"`
	LoadAvg1m    float64   `json:"load_avg_1m"`
	LoadAvg5m    float64   `json:"load_avg_5m"`
	LoadAvg15m   float64   `json:"load_avg_15m"`
	Temperature  *float64  `json:"temperature,omitempty"`
	FreqCurrent  *float64  `json:"freq_current,omitempty"`
	FreqMax      *float64  `json:"freq_max,omitempty"`
}

// MemoryInfo holds RAM/swap metrics.
type MemoryInfo struct {
	TotalMB      int64   `json:"total_mb"`
	UsedMB       int64   `json:"used_mb"`
	FreeMB       int64   `json:"free_mb"`
	CachedMB     int64   `json:"cached_mb"`
	BuffersMB    int64   `json:"buffers_mb"`
	SwapTotalMB  int64   `json:"swap_total_mb"`
	SwapUsedMB   int64   `json:"swap_used_mb"`
	UsagePercent float64 `json:"usage_percent"`
}

// DiskInfo holds block device and filesystem info.
type DiskInfo struct {
	BlockDevices []BlockDevice `json:"block_devices,omitempty"`
	Filesystems  []Filesystem  `json:"filesystems,omitempty"`
}

type BlockDevice struct {
	Name        string  `json:"name"`
	Model       string  `json:"model,omitempty"`
	SizeGB      float64 `json:"size_gb"`
	Type        string  `json:"type,omitempty"` // HDD, SSD, NVMe, SD
	SmartStatus string  `json:"smart_status,omitempty"`
}

type Filesystem struct {
	MountPoint     string  `json:"mount_point"`
	Device         string  `json:"device"`
	FSType         string  `json:"fs_type"`
	TotalGB        float64 `json:"total_gb"`
	UsedGB         float64 `json:"used_gb"`
	FreeGB         float64 `json:"free_gb"`
	UsagePercent   float64 `json:"usage_percent"`
	MountOptions   string  `json:"mount_options,omitempty"`
	IsNetworkMount bool    `json:"is_network_mount"`
	IsPool         bool    `json:"is_pool,omitempty"`
}

// PoolFSTypes is the authoritative list of filesystem types classified as storage pools.
// Mirror list also exists in web/src/utils/filesystem.ts (POOL_FS_TYPES) for frontend fallback.
// When adding a new pool type, both locations must be updated.
// Device-path-based detection (mdraid, LVM) is handled in IsPoolFilesystem.
var PoolFSTypes = []string{
	"bcachefs",
	"btrfs",
	"fuse.mergerfs",
	"fuse.shfs",
	"fuse.unionfs",
	"mergerfs",
	"shfs",
	"zfs",
}

// IsPoolFilesystem returns true if the filesystem should be classified as a
// storage pool based on its filesystem type or device path.
//
// Detection is additive: a match on any rule returns true.
// Rules are checked in order: filesystem type list, mdraid device prefix,
// device-mapper prefix (with exclusions for Docker and live-boot), dm- kernel name.
//
// Exclusions apply only to device-path detection:
//   - /dev/mapper/docker-* (Docker storage driver, not user-facing storage)
//   - /dev/mapper/live-rw and /dev/mapper/live-base (live-boot overlays)
//
// The mirror of this logic lives in web/src/utils/filesystem.ts (isPoolFilesystem).
// Both locations must be kept in sync when detection rules change.
func IsPoolFilesystem(fsType, device string) bool {
	// 1. Filesystem type check
	for _, t := range PoolFSTypes {
		if fsType == t {
			return true
		}
	}

	// 2. mdraid: /dev/md*
	if strings.HasPrefix(device, "/dev/md") {
		return true
	}

	// 3. Device-mapper: /dev/mapper/*
	if strings.HasPrefix(device, "/dev/mapper/") {
		// Exclude Docker device-mapper volumes
		if strings.HasPrefix(device, "/dev/mapper/docker-") {
			return false
		}
		// Exclude live-boot overlay devices
		if device == "/dev/mapper/live-rw" || device == "/dev/mapper/live-base" {
			return false
		}
		return true
	}

	// 4. Device-mapper kernel name: /dev/dm-*
	if strings.HasPrefix(device, "/dev/dm-") {
		return true
	}

	return false
}

// NetworkInfo holds network interface details.
type NetworkInfo struct {
	Interfaces     []NetworkInterface `json:"interfaces,omitempty"`
	DefaultGateway string             `json:"default_gateway,omitempty"`
	DNSServers     []string           `json:"dns_servers,omitempty"`
	FQDN           string             `json:"fqdn,omitempty"`
}

type NetworkInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	IPv4      []string `json:"ipv4,omitempty"`
	IPv6      []string `json:"ipv6,omitempty"`
	State     string   `json:"state"`
	SpeedMbps *int     `json:"speed_mbps,omitempty"`
	BytesSent uint64   `json:"bytes_sent"`
	BytesRecv uint64   `json:"bytes_recv"`
}

// UpdateInfo holds package manager and update details.
type UpdateInfo struct {
	PackageManager       string `json:"package_manager,omitempty"`
	TotalInstalled       int    `json:"total_installed"`
	PendingUpdates       int    `json:"pending_updates"`
	PendingSecurityCount int    `json:"pending_security_count"`
	PendingKernelUpdate  bool   `json:"pending_kernel_update"`
	PendingKernelVersion string `json:"pending_kernel_version,omitempty"`
	// PendingRebootClassCount aggregates pending updates classified gpu_driver
	// or kernel so truncated Updates lists still surface the signal (PATCH-GATE FR-009).
	PendingRebootClassCount int `json:"pending_reboot_class_count,omitempty"`
	// HeldPackages lists packages currently held by rIOt-managed OS-level
	// holds, sorted (PATCH-GATE FR-016). Non-empty only when HoldEnforcement
	// is "active" — an unenforced state never claims holds.
	HeldPackages []string `json:"held_packages,omitempty"`
	// HoldEnforcement reports hold-enforcement state: "active",
	// "no_privilege" (sudoers rules missing), or "unsupported" (dnf4).
	// Absent means the feature is disabled or the agent predates PATCH-GATE.
	HoldEnforcement       string          `json:"hold_enforcement,omitempty"`
	RebootRequired        bool            `json:"reboot_required,omitempty"`
	RebootRequiredReasons []string        `json:"reboot_required_reasons,omitempty"`
	Updates               []PendingUpdate `json:"updates,omitempty"`
	LastCheckTime         *time.Time      `json:"last_check_time,omitempty"`
	UnattendedUpgrades    bool            `json:"unattended_upgrades"`
	// AllowReboot is the device agent's commands.allow_reboot (REBOOT-ETA-001).
	// Display-only: it drives the reboot-ETA tooltip, never a server control
	// decision. nil means the agent version does not report it.
	AllowReboot *bool `json:"allow_reboot,omitempty"`
	// AllowPatching and HoldRebootClass are the agent's commands.allow_patching
	// and commands.hold_reboot_class. Display-only, self-reported; nil means the
	// agent version does not report them.
	AllowPatching   *bool `json:"allow_patching,omitempty"`
	HoldRebootClass *bool `json:"hold_reboot_class,omitempty"`
	// OtherHolds lists held or excluded packages that rIOt did not place.
	// nil means the agent version does not report it.
	OtherHolds *OtherHolds `json:"other_holds,omitempty"`
	// ReleaseUpgrade reports an OS release upgrade that needs manual approval.
	// nil means the agent version does not report it.
	ReleaseUpgrade *ReleaseUpgrade `json:"release_upgrade,omitempty"`
	// ListsFreshness is apt package-list freshness: "fresh", "stale" or
	// "unknown". Absent (older agent, dnf, other) reads as "unknown".
	// Display-only: it never changes a dispatch decision (PATCH-FLOW-001 FR-039).
	ListsFreshness ListsFreshness `json:"lists_freshness,omitempty"`
	// SupportsRebootIfRequired says the agent understands os_update's
	// reboot_if_required param. Only JSON true counts; the server uses it to
	// reject, never to widen (PATCH-FLOW-001 NFR-003).
	SupportsRebootIfRequired LenientBool `json:"supports_reboot_if_required,omitempty"`
	// ExtraUpdaters lists the platform updaters outside the package manager that
	// are present on the host, at most MaxExtraUpdaters (EXTRA-UPD-001). Absent
	// from older agents and on hosts with no updater. The decoder normalises and
	// never fails.
	ExtraUpdaters ExtraUpdaterList `json:"extra_updaters,omitempty"`
	// CheckFailed says the package check itself failed, so an empty Updates list
	// is not a zero (PATCH-DASH-001 AD-010). Absent from older agents.
	CheckFailed bool `json:"check_failed,omitempty"`
	// Platform names a platform with its own patching rules: PlatformProxmoxVE,
	// or absent (PATCH-DASH-001 AD-010).
	Platform string `json:"platform,omitempty"`
	// PatchActions lists the new patch actions this agent can ask its helper
	// for. nil means an older agent; an empty list means the helper lacks them.
	// It is a pointer so that an empty list is still sent (PATCH-DASH-001 AD-010).
	PatchActions *PatchActionList `json:"patch_actions,omitempty"`
}

// Freshness returns the normalized package-list freshness: fresh, stale or
// unknown. An absent value reads as unknown.
func (u *UpdateInfo) Freshness() string {
	if u == nil {
		return string(ListsUnknown)
	}
	switch u.ListsFreshness {
	case ListsFresh, ListsStale:
		return string(u.ListsFreshness)
	default:
		return string(ListsUnknown)
	}
}

// ListsFreshness is the package-list freshness enum. Its decoder never fails,
// so a hostile or future value cannot reject a telemetry ingest.
type ListsFreshness string

// Package-list freshness values (PATCH-FLOW-001 FR-031).
const (
	ListsFresh   ListsFreshness = "fresh"
	ListsStale   ListsFreshness = "stale"
	ListsUnknown ListsFreshness = "unknown"
)

// UnmarshalJSON keeps the three known values and maps every other non-null
// JSON value to "unknown". null leaves the field untouched. It never errors.
func (f *ListsFreshness) UnmarshalJSON(data []byte) error {
	var v interface{}
	if err := json.Unmarshal(data, &v); err != nil || v == nil {
		return nil
	}
	if s, ok := v.(string); ok {
		switch ListsFreshness(s) {
		case ListsFresh, ListsStale, ListsUnknown:
			*f = ListsFreshness(s)
			return nil
		}
	}
	*f = ListsUnknown
	return nil
}

// LenientBool decodes only JSON true to true. Every other value, including
// malformed or wrongly typed ones, decodes to false without an error.
type LenientBool bool

// UnmarshalJSON implements json.Unmarshaler without ever failing.
func (b *LenientBool) UnmarshalJSON(data []byte) error {
	*b = string(bytes.TrimSpace(data)) == "true"
	return nil
}

// Status values for OtherHolds and ReleaseUpgrade.
const (
	FactStatusOK          = "ok"
	FactStatusUnavailable = "unavailable"
	FactStatusAvailable   = "available"
	FactStatusNone        = "none"
)

// OtherHolds is the set of held or excluded packages not created by rIOt.
// Status is "ok" or "unavailable"; Packages is capped by the agent and Total
// is the uncapped count.
type OtherHolds struct {
	Status   string   `json:"status"`
	Packages []string `json:"packages,omitempty"`
	Total    int      `json:"total"`
}

// ReleaseUpgrade reports whether the OS offers a new release that must be
// started by hand. Status is "available", "none" or "unavailable".
type ReleaseUpgrade struct {
	Status string `json:"status"`
	Name   string `json:"name,omitempty"`
}

type PendingUpdate struct {
	Name       string `json:"name"`
	CurrentVer string `json:"current_ver"`
	NewVer     string `json:"new_ver"`
	IsSecurity bool   `json:"is_security"`
	// Class is "gpu_driver", "kernel", or "" (standard) — PATCH-GATE FR-001.
	Class string `json:"class,omitempty"`
	// Source is the suite (apt) or repository (dnf) the new version comes from.
	// Absent means not known (PATCH-DASH-001 AD-010).
	Source string `json:"source,omitempty"`
	// Security is SecurityYes or SecurityNo; absent means not known. IsSecurity
	// stays for older servers and is true exactly when Security is SecurityYes.
	Security string `json:"security,omitempty"`
}

// ServiceInfo holds systemd service details.
type ServiceInfo struct {
	Name     string  `json:"name"`
	State    string  `json:"state"`
	Enabled  bool    `json:"enabled"`
	PID      int     `json:"pid,omitempty"`
	MemoryMB float64 `json:"memory_mb,omitempty"`
}

// ProcessInfo holds top processes.
type ProcessInfo struct {
	TopByCPU    []ProcessEntry `json:"top_by_cpu,omitempty"`
	TopByMemory []ProcessEntry `json:"top_by_memory,omitempty"`
}

type ProcessEntry struct {
	PID     int32   `json:"pid"`
	Name    string  `json:"name"`
	CPU     float64 `json:"cpu_percent"`
	MemPct  float64 `json:"mem_percent"`
	MemMB   float64 `json:"mem_mb"`
	User    string  `json:"user"`
	Command string  `json:"command,omitempty"`
}

// DockerInfo holds Docker daemon and container details.
type DockerInfo struct {
	InventoryEnabled     bool            `json:"inventory_enabled"`
	Capabilities         []string        `json:"capabilities,omitempty"`
	ContainerLogsEnabled *bool           `json:"container_logs_enabled"`
	Available            bool            `json:"available"`
	Version              string          `json:"version,omitempty"`
	APIVersion           string          `json:"api_version,omitempty"`
	TotalContainers      int             `json:"total_containers"`
	Running              int             `json:"running"`
	Stopped              int             `json:"stopped"`
	Paused               int             `json:"paused"`
	ImagesTotal          int             `json:"images_total"`
	StorageDriver        string          `json:"storage_driver,omitempty"`
	DockerRootDir        string          `json:"docker_root_dir,omitempty"`
	Containers           []ContainerInfo `json:"containers,omitempty"`
}

// ContainerInfo holds rich per-container data.
type ContainerInfo struct {
	StartedAt          string            `json:"started_at,omitempty"`
	FinishedAt         string            `json:"finished_at,omitempty"`
	ExitCode           *int              `json:"exit_code,omitempty"`
	MemLimitConfigured int64             `json:"mem_limit_configured,omitempty"`
	NetRxBytes         *uint64           `json:"net_rx_bytes,omitempty"`
	NetTxBytes         *uint64           `json:"net_tx_bytes,omitempty"`
	BlkReadBytes       *uint64           `json:"blk_read_bytes,omitempty"`
	BlkWriteBytes      *uint64           `json:"blk_write_bytes,omitempty"`
	NetRxRate          *float64          `json:"net_rx_rate,omitempty"`
	NetTxRate          *float64          `json:"net_tx_rate,omitempty"`
	BlkReadRate        *float64          `json:"blk_read_rate,omitempty"`
	BlkWriteRate       *float64          `json:"blk_write_rate,omitempty"`
	ID                 string            `json:"id"`
	ShortID            string            `json:"short_id"`
	Name               string            `json:"name"`
	Image              string            `json:"image"`
	State              string            `json:"state"`
	Status             string            `json:"status"`
	Created            int64             `json:"created"`
	Ports              []PortMapping     `json:"ports,omitempty"`
	Labels             map[string]string `json:"labels,omitempty"`
	CPUPercent         float64           `json:"cpu_percent"`
	MemUsage           int64             `json:"mem_usage"`
	MemLimit           int64             `json:"mem_limit"`
	CPULimit           int64             `json:"cpu_limit,omitempty"` // NanoCPUs (1e9 = 1 core)
	RestartPolicy      string            `json:"restart_policy,omitempty"`
	RestartCount       int               `json:"restart_count,omitempty"`
	Mounts             []MountInfo       `json:"mounts,omitempty"`
	Networks           []NetworkAttach   `json:"networks,omitempty"`
	Env                []EnvVar          `json:"env,omitempty"`
	HealthStatus       string            `json:"health_status,omitempty"`
	RepoURL            string            `json:"repo_url,omitempty"`
	Riot               *RiotLabels       `json:"riot,omitempty"`
	UpdateAvailable    *bool             `json:"update_available,omitempty"`
	NetworkMode        string            `json:"network_mode,omitempty"`
	UsesGPU            bool              `json:"uses_gpu,omitempty"` // HostConfig requests GPU devices (PATCH-GATE FR-028)
	// Per-container image freshness (CMD-LIFECYCLE-001, AD-016). UpdateAvailable
	// above is true only when UpdateStatus is UpdateStatusAvailable, false for
	// up_to_date and pinned, and nil for check_failed.
	ImageID      string `json:"image_id,omitempty"`      // the container's running image ID
	UpdateStatus string `json:"update_status,omitempty"` // UpdateStatus* constants
	UpdateReason string `json:"update_reason,omitempty"` // UpdateReason* constants, only with update_available
}

// Container image freshness verdicts (ContainerInfo.UpdateStatus).
const (
	UpdateStatusUpToDate  = "up_to_date"
	UpdateStatusAvailable = "update_available"
	UpdateStatusPinned    = "pinned"
	UpdateStatusFailed    = "check_failed"
)

// Reasons for UpdateStatusAvailable (ContainerInfo.UpdateReason).
const (
	UpdateReasonRegistryNewer      = "registry_newer"
	UpdateReasonPulledNotRecreated = "pulled_not_recreated"
)

// TelemetryFutureTolerance is how far ahead of the server's receive time an
// agent-supplied snapshot timestamp may be before it is replaced by the receive
// time (SEC C-3). "Latest" telemetry queries ignore rows further ahead. It must
// equal db.FutureSkewAllowance, the REG-HARDEN-001 ingest clamp and read guard
// that enforce it on the server (pinned by a test in internal/server/db).
const TelemetryFutureTolerance = 5 * time.Minute

// BoundTelemetryTimestamp returns the timestamp used to order, store and
// broadcast a snapshot as collected_at: a zero timestamp becomes receivedAt
// (FR-070), and one more than TelemetryFutureTolerance ahead of receivedAt is
// replaced by receivedAt. clamped is true only for the future case (the caller
// logs it, throttled). A timestamp exactly at the tolerance edge is kept.
func BoundTelemetryTimestamp(snapTS, receivedAt time.Time) (bounded time.Time, clamped bool) {
	if snapTS.IsZero() {
		return receivedAt, false
	}
	if snapTS.Sub(receivedAt) > TelemetryFutureTolerance {
		return receivedAt, true
	}
	return snapTS, false
}

// PortMapping represents a container port binding.
type PortMapping struct {
	ContainerPort string `json:"container_port"`
	HostPort      string `json:"host_port,omitempty"`
	Protocol      string `json:"protocol"`
	HostIP        string `json:"host_ip,omitempty"`
}

// MountInfo describes a container volume or bind mount.
type MountInfo struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"read_only"`
}

// NetworkAttach describes a container's connection to a Docker network.
type NetworkAttach struct {
	Name      string `json:"name"`
	IPAddress string `json:"ip_address,omitempty"`
	Gateway   string `json:"gateway,omitempty"`
	MacAddr   string `json:"mac_addr,omitempty"`
}

// EnvVar holds a parsed KEY=VALUE environment variable.
type EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// RiotLabels holds parsed riot.* label values.
type RiotLabels struct {
	Role        string   `json:"role,omitempty"`
	Group       string   `json:"group,omitempty"`
	Name        string   `json:"name,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Description string   `json:"description,omitempty"`
	URL         string   `json:"url,omitempty"`
	Priority    int      `json:"priority"`
	Hide        bool     `json:"hide,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// UPSInfo holds NUT UPS status.
type UPSInfo struct {
	Name           string   `json:"name"`
	Status         string   `json:"status"`
	OnBattery      bool     `json:"on_battery"`
	LowBattery     bool     `json:"low_battery"`
	BatteryCharge  *float64 `json:"battery_charge,omitempty"`
	BatteryRuntime *int     `json:"battery_runtime,omitempty"`
	InputVoltage   *float64 `json:"input_voltage,omitempty"`
	OutputVoltage  *float64 `json:"output_voltage,omitempty"`
	Load           *float64 `json:"load,omitempty"`
	Model          string   `json:"model,omitempty"`
	Manufacturer   string   `json:"manufacturer,omitempty"`
}

// ContainerMetric holds a single per-container CPU/memory data point.
type ContainerMetric struct {
	ID            int64     `json:"id,omitempty"`
	DeviceID      string    `json:"device_id"`
	ContainerName string    `json:"container_name"`
	ContainerID   string    `json:"container_id"`
	Timestamp     time.Time `json:"timestamp"`
	CPUPercent    float64   `json:"cpu_percent"`
	MemUsage      int64     `json:"mem_usage"`
	MemLimit      int64     `json:"mem_limit"`
	CPULimit      int64     `json:"cpu_limit,omitempty"` // NanoCPUs (1e9 = 1 core)
}

// ContainerLogEntry holds a single log line from a Docker container.
type ContainerLogEntry struct {
	StoredPriority bool       `json:"-"`
	ID             int64      `json:"id,omitempty"`
	DeviceID       string     `json:"device_id,omitempty"`
	ContainerID    string     `json:"container_id"`
	ContainerName  string     `json:"container_name"`
	Timestamp      time.Time  `json:"timestamp"`
	AgentTS        *time.Time `json:"agent_ts,omitempty"`
	Stream         string     `json:"stream"` // "stdout" or "stderr"
	Line           string     `json:"line"`
}

// ContainerLogGap describes omitted output; only the server creates stored gap rows.
type ContainerLogGap struct {
	ContainerID   string    `json:"container_id"`
	ContainerName string    `json:"container_name"`
	Timestamp     time.Time `json:"timestamp"`
	Count         int64     `json:"count"`
	LowerBound    bool      `json:"lower_bound"`
	Reason        string    `json:"reason"`
}

// USBInfo holds USB device information.
type USBInfo struct {
	Devices []USBDevice `json:"devices,omitempty"`
}

// USBDevice represents a single USB device.
type USBDevice struct {
	Bus         string  `json:"bus"`
	Device      string  `json:"device"`
	VendorID    string  `json:"vendor_id"`
	ProductID   string  `json:"product_id"`
	Vendor      string  `json:"vendor,omitempty"`
	Product     string  `json:"product,omitempty"`
	Serial      string  `json:"serial,omitempty"`
	Description string  `json:"description"`
	DeviceClass string  `json:"device_class,omitempty"`
	SpeedMbps   float64 `json:"speed_mbps,omitempty"`
	SysPath     string  `json:"sys_path,omitempty"`
}

// SecurityInfo holds security-related info.
type SecurityInfo struct {
	SELinux         string `json:"selinux,omitempty"`
	AppArmor        string `json:"apparmor,omitempty"`
	FirewallStatus  string `json:"firewall_status,omitempty"`
	FailedLogins24h int    `json:"failed_logins_24h"`
	// FailedLoginsInterval is the count of authentication-failure log
	// lines observed in journald during the last telemetry interval.
	// *int so non-Linux agents can omit (nil → absent in JSON).
	// A value of 0 is explicitly reported on Linux when no failures
	// were observed or journald was unavailable (fail-open, FR-006).
	FailedLoginsInterval *int  `json:"failed_logins_interval,omitempty"`
	LoggedInUsers        int   `json:"logged_in_users"`
	OpenPorts            []int `json:"open_ports,omitempty"`
}

// WebServerInfo holds discovered reverse proxy / web server details.
type WebServerInfo struct {
	Servers []ProxyServer `json:"servers,omitempty"`
}

// NginxAccessMetrics holds per-interval HTTP status code counts from nginx access log parsing.
type NginxAccessMetrics struct {
	TotalRequests int `json:"total_requests"`
	Status2xx     int `json:"status_2xx"`
	Status3xx     int `json:"status_3xx"`
	Status4xx     int `json:"status_4xx"`
	Status5xx     int `json:"status_5xx"`
}

// ProxyServer represents a single detected proxy server (nginx, Caddy, etc.).
type ProxyServer struct {
	Name           string              `json:"name"`
	Version        string              `json:"version,omitempty"`
	Status         string              `json:"status"`
	PID            int                 `json:"pid,omitempty"`
	ConfigPath     string              `json:"config_path,omitempty"`
	ConfigValid    *bool               `json:"config_valid,omitempty"`
	ConfigError    string              `json:"config_error,omitempty"`
	Sites          []ProxySite         `json:"sites,omitempty"`
	Certs          []ProxyCert         `json:"certs,omitempty"`
	Upstreams      []ProxyUpstream     `json:"upstreams,omitempty"`
	SecurityConfig *ProxySecurityCfg   `json:"security_config,omitempty"`
	AccessMetrics  *NginxAccessMetrics `json:"access_metrics,omitempty"`
}

// ProxySite represents a virtual host / site block.
type ProxySite struct {
	ServerNames []string `json:"server_names,omitempty"`
	Listen      []string `json:"listen,omitempty"`
	Root        string   `json:"root,omitempty"`
	ProxyPass   string   `json:"proxy_pass,omitempty"`
	SSLCert     string   `json:"ssl_cert,omitempty"`
	Enabled     bool     `json:"enabled"`
	ConfigFile  string   `json:"config_file,omitempty"`
}

// ProxyCert represents an SSL/TLS certificate found in proxy configuration.
type ProxyCert struct {
	FilePath    string   `json:"file_path"`
	Subject     string   `json:"subject,omitempty"`
	Issuer      string   `json:"issuer,omitempty"`
	SANs        []string `json:"sans,omitempty"`
	NotBefore   string   `json:"not_before,omitempty"`
	NotAfter    string   `json:"not_after,omitempty"`
	DaysLeft    int      `json:"days_left"`
	KeyType     string   `json:"key_type,omitempty"`
	IsCA        bool     `json:"is_ca,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
}

// ProxyUpstream represents a named upstream/backend group.
type ProxyUpstream struct {
	Name    string           `json:"name"`
	Servers []UpstreamServer `json:"servers,omitempty"`
}

// UpstreamServer represents a single backend server in an upstream group.
type UpstreamServer struct {
	Address string `json:"address"`
	Weight  int    `json:"weight,omitempty"`
	Backup  bool   `json:"backup,omitempty"`
	Down    bool   `json:"down,omitempty"`
}

// ProxySecurityCfg holds security-related proxy configuration.
type ProxySecurityCfg struct {
	RateLimiting    []RateLimitRule   `json:"rate_limiting,omitempty"`
	AccessControls  []AccessRule      `json:"access_controls,omitempty"`
	SecurityHeaders map[string]string `json:"security_headers,omitempty"`
	AllowedMethods  []string          `json:"allowed_methods,omitempty"`
	CORSOrigins     []string          `json:"cors_origins,omitempty"`
}

// RateLimitRule represents a rate limiting configuration.
type RateLimitRule struct {
	Zone  string `json:"zone"`
	Rate  string `json:"rate"`
	Burst int    `json:"burst,omitempty"`
}

// AccessRule represents an allow/deny access control rule.
type AccessRule struct {
	Directive string `json:"directive"`
	Value     string `json:"value"`
	Location  string `json:"location,omitempty"`
}

// HardwareInfo holds detailed hardware device information.
type HardwareInfo struct {
	PCIDevices  []PCIDevice  `json:"pci_devices,omitempty"`
	DiskDrives  []DiskDrive  `json:"disk_drives,omitempty"`
	SerialPorts []SerialPort `json:"serial_ports,omitempty"`
	GPUs        []GPUInfo    `json:"gpus,omitempty"`
}

// PCIDevice represents a PCI/PCIe device.
type PCIDevice struct {
	Slot           string `json:"slot"`
	VendorID       string `json:"vendor_id"`
	DeviceID       string `json:"device_id"`
	Vendor         string `json:"vendor,omitempty"`
	Device         string `json:"device,omitempty"`
	Description    string `json:"description"`
	ClassCode      string `json:"class_code,omitempty"`
	ClassName      string `json:"class_name,omitempty"`
	Driver         string `json:"driver,omitempty"`
	SubsysVendorID string `json:"subsys_vendor_id,omitempty"`
	SubsysDeviceID string `json:"subsys_device_id,omitempty"`
	NUMANode       string `json:"numa_node,omitempty"`
	IRQ            string `json:"irq,omitempty"`
}

// DiskDrive represents a physical disk drive.
type DiskDrive struct {
	Name      string  `json:"name"`
	Model     string  `json:"model,omitempty"`
	Serial    string  `json:"serial,omitempty"`
	Rev       string  `json:"rev,omitempty"`
	SizeBytes int64   `json:"size_bytes"`
	SizeGB    float64 `json:"size_gb"`
	Type      string  `json:"type,omitempty"` // HDD, SSD, NVMe, SD/eMMC
	Transport string  `json:"transport,omitempty"`
	Removable bool    `json:"removable,omitempty"`
	Scheduler string  `json:"scheduler,omitempty"`
	// SMART health data (populated via smartctl if available)
	SmartHealth               string `json:"smart_health,omitempty"` // PASSED, FAILED, UNKNOWN
	SmartTemp                 *int   `json:"smart_temp,omitempty"`   // Celsius
	SmartPowerOnHours         *int64 `json:"smart_power_on_hours,omitempty"`
	SmartReallocated          *int64 `json:"smart_reallocated,omitempty"`           // Reallocated sector count
	SmartPendingSector        *int64 `json:"smart_pending_sector,omitempty"`        // Current pending sector count
	SmartOfflineUncorrectable *int64 `json:"smart_offline_uncorrectable,omitempty"` // Offline uncorrectable sector count (attribute 198)
	SmartAvailable            bool   `json:"smart_available"`                       // Whether smartctl returned data
}

// SerialPort represents a serial port.
type SerialPort struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Type   string `json:"type,omitempty"` // UART, USB-Serial, USB-ACM, ARM-UART
	Driver string `json:"driver,omitempty"`
}

// GPUInfo represents a graphics processing unit.
type GPUInfo struct {
	Vendor      string `json:"vendor,omitempty"`
	Model       string `json:"model,omitempty"`
	PCISlot     string `json:"pci_slot,omitempty"`
	Driver      string `json:"driver,omitempty"`
	VRAMMB      int    `json:"vram_mb,omitempty"`
	Description string `json:"description"`
}

// CronInfo holds cron job and systemd timer information.
type CronInfo struct {
	Jobs   []CronJob   `json:"jobs,omitempty"`
	Timers []CronTimer `json:"timers,omitempty"`
}

type CronJob struct {
	User     string `json:"user"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Source   string `json:"source"`
	Enabled  bool   `json:"enabled"`
	NextRun  string `json:"next_run,omitempty"`
	LastRun  string `json:"last_run,omitempty"`
	TaskName string `json:"task_name,omitempty"`
}

type CronTimer struct {
	Name     string `json:"name"`
	Calendar string `json:"calendar"`
	NextRun  string `json:"next_run,omitempty"`
	LastRun  string `json:"last_run,omitempty"`
	Unit     string `json:"unit"`
	Enabled  bool   `json:"enabled"`
}

// Values and limits of the PATCH-DASH-001 package details (AD-010, AD-011).
// The agent applies the limits before it sends; the server applies the same
// function to what it receives.
const (
	// SecurityYes and SecurityNo are the known values of PendingUpdate.Security.
	SecurityYes = "yes"
	SecurityNo  = "no"

	// PlatformProxmoxVE is the only known UpdateInfo.Platform.
	PlatformProxmoxVE = "proxmox_ve"

	// The new patch actions, in the order they are listed.
	PatchActionCheck        = "check"
	PatchActionSecurityOnly = "security_only"
	PatchActionSelected     = "selected"

	// PatchActionAgentSecurityOnly says that this agent has the code to send
	// Security only, whatever its helper accepts. It is listed only when the helper
	// does not accept the request yet, so the server can tell an old agent (no
	// marker) from an old helper (marker, no action) and name the right one to
	// update. It is a marker and never an action (PATCH-DASH-001 slice 9).
	PatchActionAgentSecurityOnly = "agent_security_only"

	// MaxUpdateRows is the most package rows kept per report.
	MaxUpdateRows = 1000
	// MaxUpdateTextRunes is the most characters kept of a name, version or source.
	MaxUpdateTextRunes = 128
	// MaxHeldNames is the most names kept per held list.
	MaxHeldNames = 1000
	// MaxPatchActions is the most patch actions kept.
	MaxPatchActions = 8
	// MaxPendingUpdatesTotal is the largest pending_updates kept.
	MaxPendingUpdatesTotal = 1000000
)

// knownPatchActions are the only values PatchActionList keeps.
var knownPatchActions = map[string]bool{
	PatchActionCheck:        true,
	PatchActionSecurityOnly: true,
	PatchActionSelected:     true,

	PatchActionAgentSecurityOnly: true,
}

// PatchActionList is updates.patch_actions. Its decoder never fails, so a
// hostile or future payload cannot reject a telemetry ingest. Anything that is
// not a list of known actions decodes to an empty list, which reads as "no new
// action supported". It always encodes as a JSON array, never as null.
type PatchActionList []string

// MarshalJSON writes nil as [] so an empty list is never lost.
func (l PatchActionList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(l))
}

// UnmarshalJSON keeps at most MaxPatchActions known, distinct string values in
// input order and drops everything else. It never errors.
func (l *PatchActionList) UnmarshalJSON(data []byte) error {
	*l = PatchActionList{}
	var raws []interface{}
	if err := json.Unmarshal(data, &raws); err != nil {
		return nil
	}
	*l = normalizePatchActions(raws)
	return nil
}

// normalizePatchActions keeps the known, distinct strings among values, at most
// MaxPatchActions of them, and never returns nil.
func normalizePatchActions(values []interface{}) PatchActionList {
	out := PatchActionList{}
	for _, v := range values {
		s, ok := v.(string)
		if !ok || !knownPatchActions[s] || len(out) >= MaxPatchActions {
			continue
		}
		duplicate := false
		for _, have := range out {
			duplicate = duplicate || have == s
		}
		if !duplicate {
			out = append(out, s)
		}
	}
	return out
}

// NewPatchActionList returns the known, distinct actions among names, never nil.
func NewPatchActionList(names ...string) *PatchActionList {
	values := make([]interface{}, len(names))
	for i, n := range names {
		values[i] = n
	}
	list := normalizePatchActions(values)
	return &list
}

// CleanUpdateText removes the characters that must never reach a screen or a
// log from a package name, version or source, then cuts the rest to
// MaxUpdateTextRunes characters. Removed are invalid UTF-8, control characters
// (category Cc), format characters (Cf, which holds every bidirectional control
// and the zero-width characters) and the line and paragraph separators (Zl, Zp).
func CleanUpdateText(s string) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	kept := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if kept == MaxUpdateTextRunes {
			break
		}
		b.WriteRune(r)
		kept++
	}
	return b.String()
}

// cleanNames cleans each name, drops the empty ones and keeps at most
// MaxHeldNames. It returns nil for an empty result.
func cleanNames(names []string) []string {
	var out []string
	for _, name := range names {
		if len(out) >= MaxHeldNames {
			break
		}
		if cleaned := CleanUpdateText(name); cleaned != "" {
			out = append(out, cleaned)
		}
	}
	return out
}

// LimitReported applies the PATCH-DASH-001 AD-011 limits in place: at most
// MaxUpdateRows rows with cleaned text; pending_updates keeps the reported
// total, raised to the rows kept and limited to MaxPendingUpdatesTotal; held
// lists of at most MaxHeldNames cleaned names; only known patch actions and
// platform. It never rejects anything. Rows after the first MaxUpdateRows kept
// ones are not even read, so a huge report costs bounded work.
func (u *UpdateInfo) LimitReported() {
	if u == nil {
		return
	}
	var rows []PendingUpdate
	for _, row := range u.Updates {
		if len(rows) >= MaxUpdateRows {
			break
		}
		row.Name = CleanUpdateText(row.Name)
		if row.Name == "" {
			continue
		}
		row.CurrentVer = CleanUpdateText(row.CurrentVer)
		row.NewVer = CleanUpdateText(row.NewVer)
		row.Source = CleanUpdateText(row.Source)
		if row.Security != SecurityYes && row.Security != SecurityNo {
			row.Security = ""
		}
		rows = append(rows, row)
	}
	u.Updates = rows

	total := u.PendingUpdates
	if total < len(rows) {
		total = len(rows)
	}
	if total > MaxPendingUpdatesTotal {
		total = MaxPendingUpdatesTotal
	}
	u.PendingUpdates = total

	u.HeldPackages = cleanNames(u.HeldPackages)
	if u.OtherHolds != nil {
		u.OtherHolds.Packages = cleanNames(u.OtherHolds.Packages)
	}
	if u.PatchActions != nil {
		values := make([]interface{}, len(*u.PatchActions))
		for i, a := range *u.PatchActions {
			values[i] = a
		}
		list := normalizePatchActions(values)
		u.PatchActions = &list
	}
	if u.Platform != PlatformProxmoxVE {
		u.Platform = ""
	}
}
