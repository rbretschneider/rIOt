import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { UpdateTiles } from './UpdateTiles'
import { api } from '../../api/client'
import { renderWithProviders } from '../../test/renderWithProviders'
import {
  NOW,
  answer,
  cantTellHost,
  daysAgo,
  everyTypeHost,
  host,
  item,
  notSupportedHost,
  staleHost,
  upToDateHost,
} from '../../test/fleetUpdatesFixtures'

vi.mock('../../api/client', () => ({
  api: { getFleetUpdates: vi.fn() },
}))

const render = () => renderWithProviders(<UpdateTiles />, { timeZone: { now: () => NOW } })
const tile = (key: string) => screen.getByTestId(`update-tile-${key}`)

beforeEach(() => {
  vi.clearAllMocks()
})

describe('[PATCH-DASH-001 AC-012] each tile opens /updates with its filter', () => {
  it('links the five tiles to their filtered views', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost(), upToDateHost('clean')))
    render()
    expect(await screen.findByTestId('update-tile-link-security')).toHaveAttribute('href', '/updates?type=package&flag=security')
    expect(screen.getByTestId('update-tile-link-packages')).toHaveAttribute('href', '/updates?type=package')
    expect(screen.getByTestId('update-tile-link-reboots')).toHaveAttribute('href', '/updates?type=reboot')
    expect(screen.getByTestId('update-tile-link-containers')).toHaveAttribute('href', '/updates?type=container')
    expect(screen.getByTestId('update-tile-link-cant_tell')).toHaveAttribute('href', '/updates?type=status&state=cant_tell')
  })

  it('shows the number of each tile', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost(), upToDateHost('clean')))
    render()
    await screen.findByTestId('update-tile-security')
    expect(within(tile('security')).getByText('2')).toBeInTheDocument()
    expect(within(tile('packages')).getByText('4')).toBeInTheDocument()
    expect(within(tile('reboots')).getByText('1')).toBeInTheDocument()
    expect(within(tile('containers')).getByText('1')).toBeInTheDocument()
    expect(within(tile('cant_tell')).getByText('0')).toBeInTheDocument()
  })

  it('gives each tile link an accessible name that starts with its label', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    render()
    const link = await screen.findByRole('link', { name: /^Security updates\s*2/ })
    expect(link).toHaveAttribute('href', '/updates?type=package&flag=security')
  })
})

describe('[PATCH-DASH-001 AC-018] the all-items link counts types that have no tile', () => {
  it('shows 3 for a DietPi update, a release upgrade and an outdated agent', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(
      answer(
        host('a', {
          items: [
            item({ id: 'extra:dietpi', type: 'extra', name: 'DietPi' }),
            item({ id: 'release', type: 'release', name: 'Debian 14' }),
            item({ id: 'agent', type: 'agent', name: 'rIOt agent' }),
          ],
        }),
      ),
    )
    render()
    const link = await screen.findByTestId('update-all-items-link')
    expect(link).toHaveTextContent('3 outdated items across all hosts')
    expect(link).toHaveAttribute('href', '/updates')
  })
})

describe('[PATCH-DASH-001 AC-016] a fleet that has been offline shows last known numbers, with their age', () => {
  const offline = () =>
    answer(
      cantTellHost('a', ['report_old'], { updates_at: daysAgo(15), items: [{ ...everyTypeHost().items[0] }] }),
      cantTellHost('b', ['report_old'], { updates_at: daysAgo(9) }),
    )

  it('states the hosts with old data and the oldest report age on every number tile', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(offline())
    render()
    await screen.findByTestId('update-tile-security')
    for (const key of ['security', 'packages', 'reboots', 'containers']) {
      expect(tile(key), key).toHaveTextContent('2 hosts with old or unknown data, oldest report 15 days ago')
    }
  })

  it('shows no success colour on any tile, and reads a zero as "0 known"', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(offline())
    const { container } = render()
    await screen.findByTestId('update-tile-security')
    expect(container.querySelector('.text-success-fg')).toBeNull()
    expect(within(tile('reboots')).getByText('0 known')).toBeInTheDocument()
    expect(within(tile('cant_tell')).getByText('2')).toBeInTheDocument()
  })

  it('says how many hosts have no report at all', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(cantTellHost('a', ['no_data'], { updates_at: null })))
    render()
    await screen.findByTestId('update-tile-packages')
    expect(tile('packages')).toHaveTextContent('1 host with old or unknown data')
    expect(tile('packages')).not.toHaveTextContent('no report')
    expect(tile('cant_tell')).toHaveTextContent('1 host with no report')
  })

  it('shows the success colour only when every host can tell and the number is zero', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('a')))
    const { container } = render()
    await screen.findByTestId('update-tile-security')
    expect(container.querySelector('.text-success-fg')).not.toBeNull()
    expect(within(tile('security')).getByText('0')).toBeInTheDocument()
  })

  it('does not show a success colour for an empty fleet', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer())
    const { container } = render()
    await screen.findByTestId('update-tile-security')
    expect(container.querySelector('.text-success-fg')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-015] containers that could not be checked are stated', () => {
  it('adds the count to the Containers tile only', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('a', { containers_unchecked: 3 })))
    render()
    await screen.findByTestId('update-tile-containers')
    expect(tile('containers')).toHaveTextContent('3 containers could not be checked')
    expect(tile('packages')).not.toHaveTextContent('could not be checked')
  })
})

describe('[PATCH-DASH-001 AC-008] Not supported hosts are a separate number beside Can\'t tell', () => {
  it('links the count of unsupported hosts to their own view and keeps them out of Can\'t tell', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('windy'), staleHost()))
    render()
    await screen.findByTestId('update-tile-cant_tell')
    expect(within(tile('cant_tell')).getByText('1')).toBeInTheDocument()
    expect(within(tile('cant_tell')).getByRole('link', { name: '1 not supported' })).toHaveAttribute('href', '/updates?type=status&state=not_supported')
  })

  it('does not count a Not supported host as an old-data host on the other tiles', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('windy'), upToDateHost('clean')))
    render()
    await screen.findByTestId('update-tile-packages')
    expect(tile('packages')).not.toHaveTextContent('old or unknown data')
  })
})

describe('[PATCH-DASH-001 AC-017] tiles never show zeros for data they could not load', () => {
  it('shows an error with Retry and no tile', async () => {
    vi.mocked(api.getFleetUpdates).mockRejectedValue(new Error('HTTP 500: Internal Server Error'))
    render()
    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText("Couldn't load update numbers")).toBeInTheDocument()
    expect(within(alert).getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByTestId('update-tile-security')).toBeNull()
    expect(screen.queryByTestId('update-all-items-link')).toBeNull()
  })

  it('shows a loading state, not zeros, while the first answer is on its way', () => {
    vi.mocked(api.getFleetUpdates).mockReturnValue(new Promise(() => {}))
    render()
    expect(screen.getByRole('status', { name: 'Loading' })).toBeInTheDocument()
    expect(screen.queryByTestId('update-tile-security')).toBeNull()
  })

  it('retries when Retry is pressed', async () => {
    vi.mocked(api.getFleetUpdates).mockRejectedValueOnce(new Error('HTTP 500')).mockResolvedValue(answer(upToDateHost('a')))
    render()
    const alert = await screen.findByRole('alert')
    await userEvent.click(within(alert).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.getByTestId('update-tile-security')).toBeInTheDocument())
  })
})
