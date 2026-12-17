import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import DeviceDetail from './DeviceDetail'
import { api } from '../api/client'
import type { ExtraUpdater, UpdateHost, UpdateInfo } from '../types/models'
import { renderWithProviders } from '../test/renderWithProviders'
import {
  NOW,
  answer,
  cantTellHost,
  daysAgo,
  host,
  item,
  notSupportedHost,
  pkg,
  securityPkg,
  upToDateHost,
} from '../test/fleetUpdatesFixtures'

vi.mock('../api/client', () => ({
  api: {
    getDevice: vi.fn(),
    getEvents: vi.fn(),
    getServerUpdate: vi.fn(),
    getPatchStatus: vi.fn(),
    getFleetUpdates: vi.fn(),
    getDeviceAlertRules: vi.fn(),
    getDeviceLogs: vi.fn(),
    getHeartbeatHistory: vi.fn(),
    getSecurityScore: vi.fn(),
    sendCommand: vi.fn(),
    deleteDevice: vi.fn(),
  },
}))

vi.mock('../hooks/useDevices', () => ({
  useDevices: () => ({ wsConnected: false }),
}))

vi.mock('../hooks/useFeatures', () => ({
  useFeatures: () => ({ isEnabled: () => true }),
}))

const dietpi: ExtraUpdater = {
  id: 'dietpi', status: 'update_available', installed_version: '9.20.1', available_version: '10.8.2',
  pending_count: 1, readiness: 'enabled',
}

function updatesOf(over: Partial<UpdateInfo> = {}): UpdateInfo {
  return {
    package_manager: 'apt', total_installed: 1200, pending_updates: 2, pending_security_count: 1,
    pending_kernel_update: false, unattended_upgrades: false, allow_reboot: true,
    supports_reboot_if_required: true, ...over,
  } as UpdateInfo
}

function deviceWith(updates: UpdateInfo | undefined) {
  return {
    device: {
      id: 'dev-alpha', hostname: 'alpha', short_id: 'abc123', arch: 'amd64', status: 'online', agent_version: '2.90.0',
      primary_ip: '192.0.2.1', tags: [], docker_available: false, auto_patch: false,
      last_heartbeat: '2026-12-15T11:59:00Z', created_at: '2026-10-01T00:00:00Z', updated_at: '2026-12-15T00:00:00Z',
    },
    latest_telemetry: { id: 1, device_id: 'dev-alpha', timestamp: '2026-12-15T11:59:00Z', data: updates ? { updates } : {} },
    agent_connected: true,
  }
}

async function show(updates: UpdateInfo | undefined, hostAnswer: UpdateHost | Error) {
  vi.mocked(api.getDevice).mockResolvedValue(deviceWith(updates) as never)
  if (hostAnswer instanceof Error) vi.mocked(api.getFleetUpdates).mockRejectedValue(hostAnswer)
  else vi.mocked(api.getFleetUpdates).mockResolvedValue(answer({ ...hostAnswer, device_id: 'dev-alpha' }))
  renderWithProviders(<DeviceDetail />, {
    route: '/devices/dev-alpha',
    path: '/devices/:id',
    routes: [{ path: '/', element: <div>Fleet page</div> }],
    timeZone: { now: () => NOW },
  })
  await screen.findByRole('heading', { name: 'alpha' })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.getEvents).mockResolvedValue([])
  vi.mocked(api.getServerUpdate).mockResolvedValue({ latest_version: '2.90.0' } as never)
  vi.mocked(api.getPatchStatus).mockResolvedValue([])
  vi.mocked(api.getDeviceAlertRules).mockResolvedValue([])
  vi.mocked(api.getDeviceLogs).mockResolvedValue([])
  vi.mocked(api.getHeartbeatHistory).mockResolvedValue([])
  vi.mocked(api.getSecurityScore).mockResolvedValue({
    overall_score: 72, max_score: 100, grade: 'C', categories: [], evaluated_at: '2026-12-15T11:00:00Z',
  } as never)
})

describe('[PATCH-DASH-001 AC-024] the device page shows the shared table and keeps its three parts', () => {
  const busy = () =>
    host('alpha', { items: [securityPkg('openssl'), pkg('curl'), pkg('nginx', { held: true, selectable: false, not_selectable_reason: 'held' }), item({ id: 'extra:dietpi', type: 'extra', name: 'DietPi' })] })

  it('shows the table for this device, one row per outdated item, and asks the server for this device only', async () => {
    await show(updatesOf({ extra_updaters: [dietpi], held_packages: ['nginx'], hold_enforcement: 'no_privilege' }), busy())
    const grid = await screen.findByRole('grid', { name: 'Outdated items on this device' })
    expect(within(grid).getByRole('row', { name: /openssl/ })).toHaveTextContent('Security')
    expect(within(grid).getByRole('row', { name: /nginx/ })).toHaveTextContent('Held')
    expect(within(grid).queryByRole('columnheader', { name: /^Server/ })).toBeNull()
    expect(screen.getByTestId('device-updates-total')).toHaveTextContent('4 outdated items')
    expect(api.getFleetUpdates).toHaveBeenCalledWith('dev-alpha')
  })

  it('keeps the hold-enforcement warning, the DietPi block and the held-package list', async () => {
    await show(updatesOf({ extra_updaters: [dietpi], held_packages: ['nginx'], hold_enforcement: 'no_privilege' }), busy())
    await screen.findByRole('grid')
    expect(screen.getByText('Hold enforcement inactive')).toBeInTheDocument()
    expect(screen.getByTestId('extra-updater-dietpi')).toHaveTextContent('Available 10.8.2')
    expect(screen.getByText('Held by rIOt (1)')).toBeInTheDocument()
  })

  it('replaces the old small table: there is no Pending Updates heading any more', async () => {
    await show(updatesOf(), busy())
    await screen.findByRole('grid')
    expect(screen.queryByText(/Pending Updates/)).toBeNull()
    expect(screen.getByRole('heading', { name: 'Updates' })).toBeInTheDocument()
  })

  it('still shows the section with the host state and both ages when nothing is pending', async () => {
    await show(updatesOf({ pending_updates: 0, pending_security_count: 0 }), upToDateHost('alpha'))
    const details = await screen.findByTestId('host-state-details')
    expect(details).toHaveTextContent('Up to date')
    expect(details).toHaveTextContent('Last report 5 minutes ago')
    expect(details).toHaveTextContent('Package lists refreshed 1 hour ago')
    expect(screen.getByTestId('device-updates-empty')).toHaveTextContent('Everything is up to date on this host.')
  })

  it('shows the section for a device that sent no updates data at all', async () => {
    await show(undefined, cantTellHost('alpha', ['no_data'], { updates_at: null, lists_refreshed_at: null }))
    const details = await screen.findByTestId('host-state-details')
    expect(details).toHaveTextContent("Can't tell")
    expect(details).toHaveTextContent('No update data')
    expect(details).toHaveTextContent('0 known')
    expect(details).not.toHaveTextContent('Up to date')
    expect(screen.getByTestId('device-updates-empty')).toHaveTextContent('No outdated items are known. The state above says why.')
  })
})

describe('[PATCH-DASH-001 AC-004] a host that cannot tell is never shown as up to date', () => {
  it('shows every reason and marks the old ages as old', async () => {
    await show(updatesOf({ pending_updates: 0 }), cantTellHost('alpha', ['report_old', 'list_age_old'], { updates_at: daysAgo(3), lists_refreshed_at: daysAgo(60) }))
    const details = await screen.findByTestId('host-state-details')
    expect(details).toHaveTextContent('Last report 3 days ago')
    expect(details).toHaveTextContent('Package lists last refreshed 60 days ago')
    expect(details).toHaveTextContent('Last report 3 days ago (old)')
    expect(details).toHaveTextContent('Package lists refreshed 60 days ago (old)')
    expect(details).not.toHaveTextContent('Up to date')
    expect(screen.queryByText(/Everything is up to date/)).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-008] a Not supported device says so in one sentence', () => {
  it('shows the sentence and no table', async () => {
    await show(undefined, notSupportedHost('alpha'))
    const details = await screen.findByTestId('host-state-details')
    expect(details).toHaveTextContent('Not supported: rIOt does not collect package updates on this system')
    expect(screen.queryByRole('grid')).toBeNull()
    expect(details).not.toHaveTextContent('Up to date')
  })
})

describe('[PATCH-DASH-001 AC-017] a failed request is an error, not zero updates', () => {
  it('shows an error with Retry and no total', async () => {
    await show(updatesOf({ pending_updates: 0 }), new Error('HTTP 500: Internal Server Error'))
    expect(await screen.findByText("Couldn't load updates for this device")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByTestId('device-updates-total')).toBeNull()
    expect(screen.queryByText(/Everything is up to date/)).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-020] the device table filters and sorts', () => {
  it('filters by search and says when nothing matches', async () => {
    await show(updatesOf(), host('alpha', { items: [securityPkg('openssl'), pkg('curl')] }))
    await screen.findByRole('grid')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'curl')
    expect(screen.getByTestId('device-updates-total')).toHaveTextContent('1 outdated item')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'zzz')
    expect(await screen.findByText('Nothing matches this filter.')).toBeInTheDocument()
  })

  it('has no server filter, host-state filter or grouping, because every row is this host', async () => {
    await show(updatesOf(), host('alpha', { items: [pkg('curl')] }))
    await screen.findByRole('grid')
    expect(screen.queryByRole('group', { name: 'Host state' })).toBeNull()
    expect(screen.queryByRole('checkbox', { name: 'Group by server' })).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-025] the device page offers Check now', () => {
  it('shows the Check now button under the host state, sends it with no parameters, and opens no dialog', async () => {
    vi.mocked(api.sendCommand).mockResolvedValue({ id: 'cmd-1', device_id: 'dev-alpha', action: 'os_check_updates', status: 'queued' } as never)
    await show(updatesOf(), host('alpha', {
      items: [pkg('curl')],
      actions: { security_only: { available: false }, selected: { available: false }, check: { available: true } },
    }))
    const button = await screen.findByRole('button', { name: 'Check now' })
    await userEvent.click(button)
    expect(api.sendCommand).toHaveBeenCalledWith('dev-alpha', 'os_check_updates', {})
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('names the reason next to the button when the server does not offer Check now', async () => {
    await show(updatesOf(), host('alpha', {
      actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_check_too_soon', message: 'Checked recently. Try again in 4 minutes.', retry_after_s: 240 } },
    }))
    const button = await screen.findByRole('button', { name: 'Check now' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription('Checked recently. Try again in 4 minutes.')
    await userEvent.click(button)
    expect(api.sendCommand).not.toHaveBeenCalled()
  })
})
