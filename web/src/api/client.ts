import type { ActivityResponse, AlertRule, AutoUpdatePolicy, Command, CommandOutput, ContainerInfo, ContainerMetric, Device, DeviceDetailResponse, DeviceProbeWithResultEnriched, DiskDriveRegistryEntry, Event, ExtraUpdater, FleetContainerRow, FleetHeartbeatsResponse, FleetSummary, FleetUpdatesResponse, PendingUpdate, Probe, ProbeResult, ProbeWithResult, SecurityScoreResult, TelemetrySnapshot, UpdateInfo } from '../types/models'
import { ApiError } from './errors'

export { ApiError }

import type { AgentVersionCount, BulkUpdateAnswer, BulkConflict, BulkDockerUpdateResult, CommandConflictBody, CommandEventsResponse } from '../types/models'

const BASE = '/api/v1'

/**
 * ApiError from a failed response's JSON body. Only string `error` and `code`
 * fields are used; anything else (a proxy's HTML page, odd types) falls back
 * to the status.
 */
async function bodyError(res: Response): Promise<ApiError> {
  const body: unknown = await res.json().catch(() => undefined)
  const detail = body && typeof body === 'object' && !Array.isArray(body) ? (body as Record<string, unknown>) : undefined
  const message = typeof detail?.error === 'string' && detail.error ? detail.error.slice(0, 300) : `HTTP ${res.status}`
  const code = typeof detail?.code === 'string' ? detail.code : undefined
  return new ApiError(res.status, message, code, detail)
}

async function fetchJSON<T>(url: string): Promise<T> {
  const res = await fetch(url, { credentials: 'same-origin' })
  if (res.status === 401) {
    window.location.reload()
    throw new Error('Unauthorized')
  }
  if (!res.ok) {
    throw new ApiError(res.status, `HTTP ${res.status}: ${res.statusText}`)
  }
  return res.json()
}

export interface TimeDisplayInfo {
  /** IANA name of the server's display zone, or "UTC". Untrusted until acceptServerZone passes it. */
  display_zone: string
}

// 'blocked' (DIETPI-PATH-001): an update was refused for a reason the operator cannot act on.
export type PatchBadgeKind = 'auto' | 'auto_reboot_date' | 'auto_reboot_unknown' | 'needs_you' | 'manual' | 'blocked'

export interface PatchBadgeReason {
  code: string
  text: string
  action: string
  command_id?: string
  // The extra updater an extra_update_*, extra_refused or extra_blocked item is about.
  updater?: string
}

export interface PatchBadgeExplanation {
  automatic: string
  reboot: string
  needs_you: PatchBadgeReason[]
  needs_you_summary: string
  // Refused updates the operator cannot act on (DIETPI-PATH-001). Absent from older servers.
  blocked?: PatchBadgeReason[]
  // Neutral items that do not need action (EXTRA-UPD-001 group K). Absent from older servers.
  info?: PatchBadgeReason[]
  as_of: string
  notes: string[]
}

// PatchBadge is rendered by the server; the web shows its text as-is.
export interface PatchBadge {
  kind: PatchBadgeKind
  label: string
  explanation: PatchBadgeExplanation
  reboot_at?: string
}

export interface DevicePatchInfo {
  device_id: string
  hostname: string
  pending_updates: number
  security_count: number
  reboot_class_count: number
  reboot_required: boolean
  package_manager?: string
  updates?: PendingUpdate[]
  // REBOOT-ETA-001 additive fields. The first three are server-wide; allow_reboot
  // is the device agent's self-reported flag (absent = agent does not report it).
  os_patch_mode?: 'window' | 'anytime' | 'disabled'
  next_window_start?: string
  os_patch_cooldown_minutes?: number
  allow_reboot?: boolean
  updates_at?: string
  patch_badge?: PatchBadge
  // PATCH-FLOW-001: normalized apt package-list freshness; absent from older servers.
  lists_freshness?: 'fresh' | 'stale' | 'unknown'
  // EXTRA-UPD-001: extra updaters with an update waiting (at most 8); absent when none.
  extra_updaters?: ExtraUpdater[]
}

// SSOAvailability is the response shape of GET /api/v1/auth/oidc
// (OIDC-001). `available` is false whenever SSO is not configured, setup is
// incomplete, or the check itself fails; the login screen renders no SSO
// button in that case.
export interface SSOAvailability {
  available: boolean
  label: string
}

// CMD-LIFECYCLE-001: a create that hit the target conflict check (HTTP 409,
// code "conflict"). Carries the in-flight command so the UI can attach to it
// (FR-093) instead of showing an error.
export class CommandConflictError extends Error {
  readonly existingCommandId: string
  readonly existingStatus?: string
  readonly targetKey?: string
  readonly conflicts: BulkConflict[]

  constructor(body: CommandConflictBody) {
    super(body.error || 'a command is already in progress for this target')
    this.name = 'CommandConflictError'
    this.existingCommandId = body.existing_command_id
    this.existingStatus = body.existing_status
    this.targetKey = body.target_key
    this.conflicts = body.conflicts ?? []
  }
}

// Throws CommandConflictError when an error body is a 409 conflict, otherwise
// returns so the caller falls through to its normal error handling.
function throwIfCommandConflict(status: number, body: Partial<CommandConflictBody> | null): void {
  if (status !== 409 || !body) return
  if (body.code === 'conflict' && typeof body.existing_command_id === 'string' && body.existing_command_id !== '') {
    throw new CommandConflictError(body as CommandConflictBody)
  }
}

export const api = {
  getDevices: () => fetchJSON<Device[]>(`${BASE}/devices`),

  getSSOAvailability: () => fetchJSON<SSOAvailability>(`${BASE}/auth/oidc`),

  getDevice: (id: string) => fetchJSON<DeviceDetailResponse>(`${BASE}/devices/${id}`),

  getDeviceHistory: (id: string, limit = 50, offset = 0) =>
    fetchJSON<TelemetrySnapshot[]>(`${BASE}/devices/${id}/history?limit=${limit}&offset=${offset}`),

  deleteDevice: async (id: string, uninstall?: boolean) => {
    const params = uninstall ? '?uninstall=true' : ''
    const res = await fetch(`${BASE}/devices/${id}${params}`, { method: 'DELETE', credentials: 'same-origin' })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
  },

  getSummary: () => fetchJSON<FleetSummary>(`${BASE}/summary`),

  getEvents: (limit = 100, offset = 0) =>
    fetchJSON<Event[]>(`${BASE}/events?limit=${limit}&offset=${offset}`),

  getUnreadEventCount: () =>
    fetchJSON<{ count: number }>(`${BASE}/events/unread-count`),

  acknowledgeEvent: async (id: number) => {
    const res = await fetch(`${BASE}/events/${id}/acknowledge`, { method: 'POST', credentials: 'same-origin' })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  acknowledgeAllEvents: async () => {
    const res = await fetch(`${BASE}/events/acknowledge-all`, { method: 'POST', credentials: 'same-origin' })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getHealth: () => fetchJSON<{ status: string; database: boolean }>('/health'),

  getServerUpdate: () => fetchJSON<UpdateInfo>(`${BASE}/update/server`),

  // TIME-12H-001: the server's display time zone (admin session only). The value is only a hint:
  // callers pass it through acceptServerZone as `unknown` before it is ever used as a zone.
  getTimeDisplay: () => fetchJSON<TimeDisplayInfo>(`${BASE}/server/time-display`),

  getDeviceContainers: (id: string) =>
    fetchJSON<ContainerInfo[]>(`${BASE}/devices/${id}/containers`),

  getContainerDetail: (id: string, cid: string) =>
    fetchJSON<ContainerInfo>(`${BASE}/devices/${id}/containers/${cid}`),

  getContainerMetricHistory: (deviceId: string, containerName: string, hours = 24) =>
    fetchJSON<ContainerMetric[]>(`${BASE}/devices/${deviceId}/containers/${encodeURIComponent(containerName)}/metrics?hours=${hours}`),

  getContainerLogs: (deviceId: string, containerID: string, limit = 200, stream?: string, since?: string) => {
    const params = new URLSearchParams({ limit: String(limit) })
    if (stream) params.set('stream', stream)
    if (since) params.set('since', since)
    return fetchJSON<import('../types/models').ContainerLogEntry[]>(
      `${BASE}/devices/${deviceId}/containers/${encodeURIComponent(containerID)}/logs?${params}`
    )
  },

  sendCommand: async (deviceId: string, action: string, params: Record<string, unknown> = {}, confirmHost?: string): Promise<Command> => {
    const res = await fetch(`${BASE}/devices/${deviceId}/commands`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action, params, ...(confirmHost ? { confirm_host: confirmHost } : {}) }),
    })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) {
      const err = await res.json().catch(() => ({ error: `HTTP ${res.status}` }))
      throwIfCommandConflict(res.status, err)
      const retryAfter = Number(res.headers?.get?.('Retry-After'))
      throw new ApiError(res.status, err.error || `HTTP ${res.status}`, typeof err.code === 'string' ? err.code : undefined, Number.isFinite(retryAfter) && retryAfter > 0 ? { retry_after_s: retryAfter } : undefined)
    }
    return res.json()
  },

  getDeviceCommands: (id: string, params?: { limit?: number; offset?: number; status?: string; action?: string }) => {
    const sp = new URLSearchParams()
    if (params?.limit) sp.set('limit', String(params.limit))
    if (params?.offset) sp.set('offset', String(params.offset))
    if (params?.status) sp.set('status', params.status)
    if (params?.action) sp.set('action', params.action)
    const qs = sp.toString()
    return fetchJSON<Command[]>(`${BASE}/devices/${id}/commands${qs ? `?${qs}` : ''}`)
  },

  getCommandOutput: (deviceId: string, commandId: string) =>
    fetchJSON<CommandOutput[]>(`${BASE}/devices/${deviceId}/commands/${commandId}/output`),

  // CMD-LIFECYCLE-001: command by ID (tracking and the 5s re-fetch fallback).
  getCommand: (deviceId: string, commandId: string) =>
    fetchJSON<Command>(`${BASE}/devices/${deviceId}/commands/${encodeURIComponent(commandId)}`),

  // EXPECT-002 (ADD 6.3): events linked to one command, server and agent events separated.
  getCommandEvents: (deviceId: string, commandId: string) =>
    fetchJSON<CommandEventsResponse>(
      `${BASE}/devices/${encodeURIComponent(deviceId)}/commands/${encodeURIComponent(commandId)}/events`,
    ),

  // Non-terminal commands for a device, optionally narrowed to one target key.
  getActiveCommands: (deviceId: string, targetKey?: string) => {
    const sp = new URLSearchParams({ active: 'true' })
    if (targetKey) sp.set('target_key', targetKey)
    return fetchJSON<Command[]>(`${BASE}/devices/${deviceId}/commands?${sp}`)
  },

  // Cancel a queued command (FR-086). A 409 means it was already dispatched.
  cancelCommand: async (deviceId: string, commandId: string): Promise<Command> => {
    const res = await fetch(`${BASE}/devices/${deviceId}/commands/${encodeURIComponent(commandId)}/cancel`, {
      method: 'POST',
      credentials: 'same-origin',
    })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) {
      const err = await res.json().catch(() => ({ error: `HTTP ${res.status}` }))
      throw new Error(err.error || `HTTP ${res.status}`)
    }
    return res.json()
  },

  // Probes
  getProbes: () => fetchJSON<ProbeWithResult[]>(`${BASE}/probes`),

  createProbe: async (probe: Partial<Probe>): Promise<Probe> => {
    const res = await fetch(`${BASE}/probes`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(probe),
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  updateProbe: async (id: number, probe: Partial<Probe>): Promise<Probe> => {
    const res = await fetch(`${BASE}/probes/${id}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(probe),
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  deleteProbe: async (id: number) => {
    const res = await fetch(`${BASE}/probes/${id}`, { method: 'DELETE', credentials: 'same-origin' })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
  },

  runProbe: async (id: number): Promise<ProbeResult> => {
    const res = await fetch(`${BASE}/probes/${id}/run`, { method: 'POST', credentials: 'same-origin' })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getProbeResults: (id: number, limit = 100) =>
    fetchJSON<ProbeResult[]>(`${BASE}/probes/${id}/results?limit=${limit}`),

  // EXPECT-001: server-computed expected-activity per device (admin session).
  getActivity: () => fetchJSON<ActivityResponse>(`${BASE}/activity`),

  // Fleet
  getAgentVersions: () =>
    fetchJSON<AgentVersionCount[]>(`${BASE}/fleet/agent-versions`),

  // all=true returns one row per registered device, each with its patch badge.
  getPatchStatus: (all = false) =>
    fetchJSON<DevicePatchInfo[]>(`${BASE}/fleet/patch-status${all ? '?all=true' : ''}`),

  getPatchStatusDetail: () =>
    fetchJSON<DevicePatchInfo[]>(`${BASE}/fleet/patch-status?detail=true`),

  getSecurityOverview: () =>
    fetchJSON<{
      total_devices: number
      devices_reporting: number
      total_failed_logins: number
      total_logged_in: number
      firewall_active: number
      firewall_inactive: number
      selinux_enforcing: number
      apparmor_enabled: number
      certs_expiring_soon: number
      total_certs: number
    }>(`${BASE}/security/overview`),

  getSecurityDevices: () =>
    fetchJSON<{
      device_id: string
      hostname: string
      status: string
      selinux: string
      apparmor: string
      firewall_status: string
      failed_logins_24h: number
      logged_in_users: number
      open_ports: number[]
      pending_security_count: number
      unattended_upgrades: boolean | null
      certs_expiring_soon: number
    }[]>(`${BASE}/security/devices`),

  bulkUpdateAgents: async (version: string): Promise<BulkUpdateAnswer> => {
    const res = await fetch(`${BASE}/fleet/bulk-update`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ version }),
    })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getDeviceAlertRules: (id: string) =>
    fetchJSON<AlertRule[]>(`${BASE}/devices/${id}/alert-rules`),

  getHeartbeatHistory: (id: string, hours = 24) =>
    fetchJSON<import('../types/models').Heartbeat[]>(`${BASE}/devices/${id}/heartbeats?hours=${hours}`),

  getDeviceLogs: (id: string, priority = 7, limit = 100, exact = false) =>
    fetchJSON<import('../types/models').LogEntry[]>(`${BASE}/devices/${id}/logs?priority=${priority}&limit=${limit}${exact ? '&exact=1' : ''}`),

  updateDeviceLocation: async (id: string, location: string): Promise<{ location: string }> => {
    const res = await fetch(`${BASE}/devices/${id}/location`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ location }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  updateDeviceTags: async (id: string, tags: string[]): Promise<{ tags: string[] }> => {
    const res = await fetch(`${BASE}/devices/${id}/tags`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ tags }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  setAutoPatch: async (deviceId: string, enabled: boolean): Promise<{ auto_patch: boolean }> => {
    const res = await fetch(`${BASE}/devices/${deviceId}/auto-patch`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enabled }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getAutoUpdates: (id: string) =>
    fetchJSON<AutoUpdatePolicy[]>(`${BASE}/devices/${id}/auto-updates`),

  setAutoUpdate: async (deviceId: string, target: string, isStack: boolean, composeWorkDir: string, enabled: boolean) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/auto-updates`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target, is_stack: isStack, compose_work_dir: composeWorkDir, enabled }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw await bodyError(res)
    return res.json()
  },

  deleteAutoUpdate: async (deviceId: string, target: string) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/auto-updates/${encodeURIComponent(target)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getSecurityScore: (id: string) =>
    fetchJSON<SecurityScoreResult>(`${BASE}/devices/${id}/security-score`),

  // Bulk docker update
  bulkDockerUpdate: async (deviceId: string, containerIds: string[]): Promise<BulkDockerUpdateResult> => {
    const res = await fetch(`${BASE}/devices/${deviceId}/docker/bulk-update`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ container_ids: containerIds }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) {
      if (res.status === 409) throwIfCommandConflict(res.status, await res.json().catch(() => null))
      throw new ApiError(res.status, `HTTP ${res.status}`)
    }
    return res.json()
  },

  // Device probes
  getAllDeviceProbes: () =>
    fetchJSON<DeviceProbeWithResultEnriched[]>(`${BASE}/device-probes`),

  getDeviceProbes: (deviceId: string) =>
    fetchJSON<import('../types/models').DeviceProbeWithResult[]>(`${BASE}/devices/${deviceId}/device-probes`),

  createDeviceProbe: async (deviceId: string, probe: Partial<import('../types/models').DeviceProbe>) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/device-probes`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(probe),
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  updateDeviceProbe: async (deviceId: string, probeId: number, probe: Partial<import('../types/models').DeviceProbe>) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/device-probes/${probeId}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(probe),
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getDiskDrives: (deviceId: string) =>
    fetchJSON<DiskDriveRegistryEntry[]>(`${BASE}/devices/${deviceId}/disk-drives`),

  /** Sets (or, with an empty string, clears) a registered drive's label. */
  setDiskDriveLabel: async (deviceId: string, driveId: number, label: string): Promise<DiskDriveRegistryEntry> => {
    const res = await fetch(`${BASE}/devices/${deviceId}/disk-drives/${driveId}`, {
      method: 'PUT',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ label }),
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw await bodyError(res)
    return res.json()
  },

  /** Forgets a registered drive; it registers afresh if it is seen again. */
  deleteDiskDrive: async (deviceId: string, driveId: number) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/disk-drives/${driveId}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    })
    if (res.status === 401) { window.location.reload(); throw new Error('Unauthorized') }
    if (!res.ok) throw await bodyError(res)
  },

  deleteDeviceProbe: async (deviceId: string, probeId: number) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/device-probes/${probeId}`, {
      method: 'DELETE',
      credentials: 'same-origin',
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
  },

  runDeviceProbe: async (deviceId: string, probeId: number) => {
    const res = await fetch(`${BASE}/devices/${deviceId}/device-probes/${probeId}/run`, {
      method: 'POST',
      credentials: 'same-origin',
    })
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  getDeviceProbeResults: (deviceId: string, probeId: number, limit = 100) =>
    fetchJSON<import('../types/models').DeviceProbeResult[]>(`${BASE}/devices/${deviceId}/device-probes/${probeId}/results?limit=${limit}`),

  getDeviceSummary: async (id: string): Promise<string> => {
    const res = await fetch(`${BASE}/devices/${id}/summary`, { credentials: 'same-origin' })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) {
      const err = await res.json().catch(() => ({ error: `HTTP ${res.status}` }))
      const retryAfter = Number(res.headers?.get?.('Retry-After'))
      throw new ApiError(res.status, err.error || `HTTP ${res.status}`, typeof err.code === 'string' ? err.code : undefined, Number.isFinite(retryAfter) && retryAfter > 0 ? { retry_after_s: retryAfter } : undefined)
    }
    return res.text()
  },

  bulkPatchDevices: async (mode: string = 'full'): Promise<{ sent: number; queued: number; skipped: number; total: number; conflicts?: number }> => {
    const res = await fetch(`${BASE}/fleet/bulk-patch`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mode }),
    })
    if (res.status === 401) {
      window.location.reload()
      throw new Error('Unauthorized')
    }
    if (!res.ok) throw new ApiError(res.status, `HTTP ${res.status}`)
    return res.json()
  },

  // Fleet Dashboard (FLEET-DASH)
  getFleetHeartbeats: (window = '60m') =>
    fetchJSON<FleetHeartbeatsResponse>(`${BASE}/fleet/heartbeats?window=${encodeURIComponent(window)}`),

  getFleetContainers: () =>
    fetchJSON<FleetContainerRow[]>(`${BASE}/fleet/containers`),

  // PATCH-DASH-001: everything out of date, per device. `deviceId` limits it to one host.
  getFleetUpdates: (deviceId?: string) =>
    fetchJSON<FleetUpdatesResponse>(`${BASE}/fleet/updates${deviceId ? `?device=${encodeURIComponent(deviceId)}` : ''}`),
}

export const authApi = {
  login: async (password: string): Promise<boolean> => {
    const res = await fetch(`${BASE}/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ password }),
    })
    return res.ok
  },

  logout: async (): Promise<void> => {
    await fetch(`${BASE}/auth/logout`, {
      method: 'POST',
      credentials: 'same-origin',
    }).catch(() => {})
  },

  check: async (): Promise<boolean> => {
    try {
      const res = await fetch(`${BASE}/auth/check`, { credentials: 'same-origin' })
      const data = await res.json()
      return data.authenticated === true
    } catch {
      return false
    }
  },
}

export type ApiClient = typeof api
export type AuthClient = typeof authApi
