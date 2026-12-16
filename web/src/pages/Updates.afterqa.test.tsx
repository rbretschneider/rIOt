import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import Updates from './Updates'
import { UpdateTiles } from '../components/updates/UpdateTiles'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import { NOW, answer, cantTellHost, notSupportedHost, upToDateHost } from '../test/fleetUpdatesFixtures'

vi.mock('../api/client', () => ({
  api: { getFleetUpdates: vi.fn() },
}))

const clock = { now: () => NOW }

beforeEach(() => {
  vi.clearAllMocks()
})

describe('[PATCH-DASH-001 FR-006 Q-03] the all-clear needs a host that could say', () => {
  it('says in neutral words that nothing is collected when every host is Not supported', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('winbox')))
    renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    expect(await screen.findByTestId('updates-nothing-collected')).toHaveTextContent('rIOt collects no package data on these systems')
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })

  it('keeps the all-clear for one Known host next to a Not supported host', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('clean'), notSupportedHost('winbox')))
    renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    expect(await screen.findByTestId('updates-all-current')).toBeInTheDocument()
    expect(screen.queryByTestId('updates-nothing-collected')).toBeNull()
  })

  it('gives no all-clear while a host can not tell', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('clean'), cantTellHost('quiet', ['no_data'])))
    renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    await screen.findByTestId('updates-total')
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })
})

describe('[PATCH-DASH-001 FR-006 Q-01] a zero is green only with a Known host and no Can\'t tell host', () => {
  it('is green on every tile for a Known, up to date fleet', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('clean')))
    const { container } = renderWithProviders(<UpdateTiles />, { timeZone: clock })
    await screen.findByTestId('update-tile-security')
    expect(container.querySelectorAll('.text-success-fg')).toHaveLength(5)
  })

  it('is not green when a host can not tell', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('clean'), cantTellHost('quiet', ['no_data'])))
    const { container } = renderWithProviders(<UpdateTiles />, { timeZone: clock })
    await screen.findByTestId('update-tile-security')
    expect(container.querySelector('.text-success-fg')).toBeNull()
  })
})

describe('[PATCH-DASH-001 FR-008 Q-09] the whole status text is reachable when the line is cut', () => {
  it('carries every reason in the title of the status text', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(cantTellHost('quiet', ['lists_stale', 'check_failed'])))
    renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    const text = await screen.findByText('Package lists out of date · Package check failed')
    expect(text).toHaveAttribute('title', 'Package lists out of date · Package check failed')
  })
})
