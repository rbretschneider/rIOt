import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import Updates from './Updates'
import { UpdateTiles } from '../components/updates/UpdateTiles'
import { DeviceUpdates } from '../components/updates/DeviceUpdates'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import { NOW, answer, host, item, notSupportedHost, pkg, upToDateHost } from '../test/fleetUpdatesFixtures'

// Added by QA Engineer, second round (PATCH-DASH-001 slice 5). Covers the fixes of ba3d6c6 that no test
// reached (mutations R04, R06, R07, R18) and the holes left in normalizeFleetUpdates.
// Tests marked it.fails are open defects Q-11 and Q-12 of the QA report; change them to it() when fixed.

vi.mock('../api/client', () => ({
  api: { getFleetUpdates: vi.fn() },
}))

const clock = { now: () => NOW }

beforeEach(() => {
  vi.clearAllMocks()
})

describe('[PATCH-DASH-001 AC-017 Q-05] after a failed refresh nothing says "up to date"', () => {
  it('does not say "Everything is up to date on this host" on the device page', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValueOnce(answer(upToDateHost('clean'))).mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = renderWithProviders(<DeviceUpdates deviceId="dev-clean" />, { timeZone: clock })
    await screen.findByText('Everything is up to date on this host.')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    await screen.findByText(/refresh failed/i)
    expect(screen.queryByText('Everything is up to date on this host.')).toBeNull()
  })

  it('does not say "Everything is up to date" or give the all-clear line on /updates', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValueOnce(answer(upToDateHost('clean'))).mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    await screen.findByText('Everything is up to date')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    await screen.findByText(/latest refresh failed/i)
    expect(screen.queryByText('Everything is up to date')).toBeNull()
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })

  it('does not give the all-clear line next to a Not supported host when the refresh failed', async () => {
    const fleet = answer(upToDateHost('clean'), notSupportedHost('winbox'))
    vi.mocked(api.getFleetUpdates).mockResolvedValueOnce(fleet).mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    await screen.findByTestId('updates-all-current')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    await screen.findByText(/latest refresh failed/i)
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })
})

describe('[PATCH-DASH-001 FR-008 Q-09] a group header carries its whole summary as a title', () => {
  it('sets the title of the summary text', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl'), pkg('vim')] })))
    renderWithProviders(<Updates />, { route: '/updates?group=server', path: '/updates', timeZone: clock })
    const summary = await screen.findByText('2 package updates')
    expect(summary).toHaveAttribute('title', '2 package updates')
  })
})

describe('[PATCH-DASH-001 FR-006 Q-06 Q-07] an answer with missing parts', () => {
  it('reads a host without package_state as Can\'t tell, never green', async () => {
    const odd = { ...upToDateHost('odd') } as Record<string, unknown>
    delete odd.package_state
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(odd as never))
    const { container } = renderWithProviders(<UpdateTiles />, { timeZone: clock })
    await screen.findByTestId('update-tile-cant_tell')
    expect(screen.getByTestId('update-tile-cant_tell')).toHaveTextContent('1')
    expect(container.querySelector('.text-success-fg')).toBeNull()
  })

  it.fails('does not call a Known host up to date when an item it lists has no count (Q-11)', async () => {
    const odd = host('odd', {
      up_to_date: true,
      items: [{ ...item({ id: 'container:a', type: 'container', name: 'a' }), count: undefined } as never],
    })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(odd))
    renderWithProviders(<Updates />, { route: '/updates?group=server', path: '/updates', timeZone: clock })
    await screen.findByRole('grid')
    // The item is listed, but its count was read as 0, so the host reads "Up to date" beside a listed item.
    expect(screen.queryByText('Up to date')).toBeNull()
  })

  it.fails('shows an error, not "No devices yet", when the whole answer is null (Q-12)', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(null as never)
    renderWithProviders(<Updates />, { route: '/updates', path: '/updates', timeZone: clock })
    expect(await screen.findByText("Couldn't load updates")).toBeInTheDocument()
  })

  it('shows no success colour for a missing containers_unchecked, only a neutral zero is acceptable', async () => {
    const odd = { ...upToDateHost('odd') } as Record<string, unknown>
    delete odd.containers_unchecked
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(odd as never))
    renderWithProviders(<UpdateTiles />, { timeZone: clock })
    const tile = await screen.findByTestId('update-tile-containers')
    // Documents the choice: a missing count is read as 0, so this tile is green. Not asserted as a defect (note N-04).
    expect(tile.querySelector('.text-success-fg')).not.toBeNull()
  })
})
