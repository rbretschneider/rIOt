import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import FleetOverview from './FleetOverview'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import { NOW, answer, upToDateHost } from '../test/fleetUpdatesFixtures'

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

vi.mock('../hooks/useWebSocket', () => ({ useWebSocket: () => ({ connected: false }) }))
vi.mock('../hooks/useFeatures', () => ({ useFeatures: () => ({ isEnabled: () => true }) }))

const device = (id: string, hostname: string, over: Record<string, unknown> = {}) => ({
  id, hostname, short_id: id, arch: 'amd64', status: 'online', agent_version: '2.0.4',
  primary_ip: '10.0.0.1', tags: [], last_heartbeat: '2026-12-15T11:59:00Z', ...over,
})

function show() {
  return renderWithProviders(<FleetOverview />, { route: '/', showLocation: true, timeZone: { now: () => NOW } })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.getDevices).mockResolvedValue([
    device('d1', 'alpha'),
    device('d2', 'mac-one', { os_family: 'macos', manual_update: true, manual_update_reason: 'no_launcher' }),
  ] as never)
  vi.mocked(api.getServerUpdate).mockResolvedValue({ latest_version: '2.0.5' } as never)
  vi.mocked(api.getPatchStatus).mockResolvedValue([])
  vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('clean')))
})

describe('AC-028: the fleet page numbers leave out manual devices', () => {
  it('offers the button for count minus manual, with the manual number beside it', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 5, manual: 2 }])
    show()
    expect(await screen.findByRole('button', { name: 'Update Agents (3)' })).toBeInTheDocument()
    expect(screen.getByTestId('manual-update-count')).toHaveTextContent('2 manual update')
  })

  it('shows only the manual number and no button when nothing is updatable', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 2, manual: 2 }])
    show()
    expect(await screen.findByTestId('manual-update-count')).toHaveTextContent('2 manual update')
    expect(screen.queryByRole('button', { name: /Update Agents/ })).toBeNull()
  })

  it('an older server without manual behaves as before and shows no manual text', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 4 }])
    show()
    expect(await screen.findByRole('button', { name: 'Update Agents (4)' })).toBeInTheDocument()
    expect(screen.queryByTestId('manual-update-count')).toBeNull()
  })

  it('marks the manual device in the table', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([])
    show()
    expect(await screen.findByText('(manual update)')).toBeInTheDocument()
  })
})

describe('AC-027: the toast after a bulk update', () => {
  it('says "3 sent, 2 skipped (manual update)"', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 5, manual: 2 }])
    vi.mocked(api.bulkUpdateAgents).mockResolvedValue({ sent: 3, skipped: 0, total: 5, manual: 2 })
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Update Agents (3)' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Update all' }))
    expect(await screen.findByText('3 sent, 2 skipped (manual update)')).toBeInTheDocument()
  })

  it('is shown also when nothing was sent', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 3, manual: 2 }])
    vi.mocked(api.bulkUpdateAgents).mockResolvedValue({ sent: 0, skipped: 1, total: 3, manual: 2 })
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Update Agents (1)' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Update all' }))
    expect(await screen.findByText('0 sent, 1 skipped (offline), 2 skipped (manual update)')).toBeInTheDocument()
  })

  it('counts a missing manual field of an older server as 0', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 1 }])
    vi.mocked(api.bulkUpdateAgents).mockResolvedValue({ sent: 1, skipped: 0, total: 1 })
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Update Agents (1)' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Update all' }))
    expect(await screen.findByText('1 sent')).toBeInTheDocument()
  })
})
