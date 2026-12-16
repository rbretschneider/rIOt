import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import FleetOverview from './FleetOverview'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import { NOW, answer, cantTellHost, daysAgo, everyTypeHost, upToDateHost } from '../test/fleetUpdatesFixtures'

vi.mock('../api/client', () => ({
  api: {
    getDevices: vi.fn(),
    getServerUpdate: vi.fn(),
    getPatchStatus: vi.fn(),
    getFleetUpdates: vi.fn(),
    getAgentVersions: vi.fn(),
    getPatchStatusDetail: vi.fn(),
    bulkUpdateAgents: vi.fn(),
    bulkPatchDevices: vi.fn(),
  },
}))

vi.mock('../hooks/useWebSocket', () => ({
  useWebSocket: () => ({ connected: false }),
}))

vi.mock('../hooks/useFeatures', () => ({
  useFeatures: () => ({ isEnabled: () => true }),
}))

const device = (id: string, hostname: string) => ({
  id, hostname, short_id: id, arch: 'amd64', status: 'online', agent_version: '2.0.5',
  primary_ip: '10.0.0.1', tags: [], last_heartbeat: '2026-12-15T11:59:00Z',
})

function show(route = '/') {
  return renderWithProviders(<FleetOverview />, { route, showLocation: true, timeZone: { now: () => NOW } })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.getDevices).mockResolvedValue([device('d1', 'alpha')] as never)
  vi.mocked(api.getServerUpdate).mockResolvedValue({ latest_version: '2.0.5' } as never)
  vi.mocked(api.getPatchStatus).mockResolvedValue([])
  vi.mocked(api.getAgentVersions).mockResolvedValue([])
  vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost(), upToDateHost('clean')))
})

describe('[PATCH-DASH-001 AC-012] the landing page shows the five tiles in place of "OS Updates"', () => {
  it('shows the five tiles and the all-items link, and no OS Updates card', async () => {
    show()
    for (const key of ['security', 'packages', 'reboots', 'containers', 'cant_tell']) {
      expect(await screen.findByTestId(`update-tile-${key}`)).toBeInTheDocument()
    }
    expect(screen.queryByText('OS Updates')).toBeNull()
    expect(screen.getByTestId('update-all-items-link')).toHaveTextContent('9 outdated items across all hosts')
  })

  it('keeps the other stat cards', async () => {
    show()
    await screen.findByTestId('update-tile-security')
    for (const label of ['Total Devices', 'Online', 'Offline', 'Warnings']) {
      expect(screen.getByText(label)).toBeInTheDocument()
    }
  })

  it('opens /updates with the filter when a tile is used', async () => {
    show()
    await userEvent.click(await screen.findByRole('link', { name: /^Security updates/ }))
    expect(screen.getByTestId('location')).toHaveTextContent('/updates?type=package&flag=security')
  })
})

describe('[PATCH-DASH-001 AC-016] the landing page does not look healthy while hosts cannot tell', () => {
  it('shows the age of the oldest report on the tiles and no success colour', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(cantTellHost('sleepy', ['report_old'], { updates_at: daysAgo(15) })))
    const { container } = show()
    await screen.findByTestId('update-tile-security')
    expect(screen.getByTestId('update-tile-security')).toHaveTextContent('oldest report 15 days ago')
    expect(container.querySelector('[data-testid^="update-tile-"] .text-success-fg')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-017] the landing page shows an error for the tiles, not zeros', () => {
  it('shows the error beside a working device list', async () => {
    vi.mocked(api.getFleetUpdates).mockRejectedValue(new Error('HTTP 500: Internal Server Error'))
    show()
    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText("Couldn't load update numbers")).toBeInTheDocument()
    expect(screen.queryByTestId('update-tile-security')).toBeNull()
    expect(await screen.findByRole('link', { name: 'alpha' })).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-027] the existing patch review flow stays', () => {
  it('still offers Review Patches (N) for hosts with pending patches', async () => {
    vi.mocked(api.getPatchStatus).mockResolvedValue([
      { device_id: 'd1', hostname: 'alpha', pending_updates: 3, security_count: 1, reboot_class_count: 0, reboot_required: false },
    ] as never)
    show()
    expect(await screen.findByRole('button', { name: 'Review Patches (1)' })).toBeInTheDocument()
  })
})
