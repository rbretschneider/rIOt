import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import Updates from './Updates'
import { UpdateTiles } from '../components/updates/UpdateTiles'
import { DeviceUpdates } from '../components/updates/DeviceUpdates'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import {
  NOW,
  answer,
  cantTellHost,
  everyTypeHost,
  host,
  item,
  notSupportedHost,
  oldAgentHost,
  pkg,
  securityPkg,
  staleHost,
  upToDateHost,
} from '../test/fleetUpdatesFixtures'
import type { FleetUpdatesResponse, UpdateHost } from '../types/models'

// Added by QA Engineer (PATCH-DASH-001 slice 5). Probes of what the engineer's tests do not cover.
// Tests marked it.fails demonstrate a defect that is still open (Q-01 to Q-06 in
// docs/qa/PATCH-DASH-001-s5-qa-report.md). They pass while the defect exists and turn red once it is
// fixed, which is the cue to change them to plain it().

vi.mock('../api/client', () => ({
  api: { getFleetUpdates: vi.fn() },
}))

const clock = { now: () => NOW }

function showPage(route: string) {
  return renderWithProviders(<Updates />, { route, path: '/updates', showLocation: true, timeZone: clock })
}

function showTiles() {
  return renderWithProviders(<UpdateTiles />, { timeZone: clock })
}

beforeEach(() => {
  vi.clearAllMocks()
})

/** A fleet that mixes everything that could make a tile and its page disagree. */
function mixedFleet(): FleetUpdatesResponse {
  const zero = pkg('already-done', { count: 0, security_count: 0 })
  const arm = pkg('libc6', { id: 'pkg:libc6:arm64' })
  const amd = pkg('libc6', { id: 'pkg:libc6:amd64' })
  return answer(
    everyTypeHost('alpha'),
    staleHost('stale'),
    oldAgentHost('oldie'),
    cantTellHost('quiet', ['no_data'], { updates_at: null, lists_refreshed_at: null }),
    notSupportedHost('winbox'),
    upToDateHost('clean'),
    host('twins', { items: [arm, amd, zero, securityPkg('openssl')] }),
    host('boxes', {
      containers_unchecked: 3,
      items: [
        item({ id: 'container:a', type: 'container', name: 'a' }),
        item({ id: 'summary:containers', type: 'container', name: '12 more containers', summary: true, count: 12 }),
        item({ id: 'reboot', type: 'reboot', name: 'Reboot required' }),
      ],
    }),
  )
}

const numberOf = (text: string | null) => Number.parseInt((text ?? '').replace(/\D+/g, ' ').trim().split(' ')[0], 10)

describe('[PATCH-DASH-001 AC-012] every tile equals the total of the page it opens, for mixed data', () => {
  const keys = ['security', 'packages', 'reboots', 'containers', 'cant_tell'] as const

  it.each(keys)('the %s tile and its page state one number', async key => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(mixedFleet())
    const first = showTiles()
    const link = await screen.findByTestId(`update-tile-link-${key}`)
    const href = link.getAttribute('href') ?? ''
    const spans = link.querySelectorAll('span')
    const tileNumber = numberOf(spans[1].textContent)
    first.unmount()

    showPage(href)
    await screen.findByTestId('updates-total')
    const pageNumber = numberOf(within(screen.getByTestId('updates-total')).getAllByText(/\d/)[0].textContent)
    expect(pageNumber).toBe(tileNumber)
  })

  it('counts both architectures of one package and ignores an item with count 0', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('twins', { items: [pkg('libc6', { id: 'a' }), pkg('libc6', { id: 'a' }), pkg('done', { count: 0 })] })))
    showPage('/updates?type=package')
    await screen.findByRole('grid')
    expect(screen.getByTestId('updates-total')).toHaveTextContent('2 outdated items')
  })
})

describe('[PATCH-DASH-001 AC-017] URL state with odd values', () => {
  const fleet = () => answer(host('alpha', { items: [pkg('curl'), pkg('openssl')] }))

  it('keeps markup in a filter value as inert text in the notice', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    const { container } = showPage('/updates?type=' + encodeURIComponent('<img src=x onerror=alert(1)>') + '&flag=%3Cb%3Ebold')
    const notice = await screen.findByTestId('updates-ignored-notice')
    expect(notice.textContent).toContain('<img src=x onerror=alert(1)>')
    expect(container.querySelector('img')).toBeNull()
    expect(container.querySelector('b')).toBeNull()
  })

  it('cuts a very long unknown value in the notice', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage('/updates?type=' + 'x'.repeat(20000))
    const notice = await screen.findByTestId('updates-ignored-notice')
    expect((notice.textContent ?? '').length).toBeLessThan(400)
  })

  it('does not throw on a malformed percent escape and keeps the rest of the view', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage('/updates?q=%E0%A4%A&type=package')
    expect(await screen.findByTestId('updates-total')).toBeInTheDocument()
    expect(screen.getByText('Nothing matches this filter')).toBeInTheDocument()
  })

  it('keeps a search with encoded characters and a comma in the box and the URL', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage('/updates?q=' + encodeURIComponent('cu,rl & "x"'))
    await screen.findByTestId('updates-total')
    expect(screen.getByRole('searchbox')).toHaveValue('cu,rl & "x"')
  })

  it.fails('does not drop a repeated key silently (the second type= is ignored without a notice)', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage('/updates?type=reboot&type=package')
    await screen.findByTestId('updates-total')
    // Defect finding Q-04: only the first value is read and no notice says the second was ignored.
    expect(screen.getByTestId('updates-ignored-notice')).toBeInTheDocument()
  })

  it('treats the same value twice and an upper-case value as unknown, not as the filter', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage('/updates?type=PACKAGE,package,package')
    await screen.findByTestId('updates-total')
    expect(screen.getByTestId('updates-ignored-notice')).toHaveTextContent('PACKAGE')
    expect(screen.getByTestId('updates-total')).toHaveTextContent('2 outdated items')
  })
})

describe('[PATCH-DASH-001 NFR-006 AC-056] size', () => {
  it('draws a bounded number of rows and shows them quickly for 500 hosts and 11,000 items', async () => {
    const hosts: UpdateHost[] = Array.from({ length: 500 }, (_, h) =>
      host(`h${String(h).padStart(3, '0')}`, {
        items: Array.from({ length: 22 }, (_, i) => pkg(`pkg-${h}-${i}`)),
      }),
    )
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(...hosts))
    const started = performance.now()
    showPage('/updates')
    const grid = await screen.findByRole('grid')
    const elapsed = performance.now() - started
    expect(screen.getByTestId('updates-total')).toHaveTextContent('11000 outdated items')
    expect(within(grid).getAllByRole('row').length).toBeLessThanOrEqual(80)
    expect(elapsed).toBeLessThan(3000)
  })

  it('draws a bounded number of rows grouped by server with 500 hosts', async () => {
    const hosts: UpdateHost[] = Array.from({ length: 500 }, (_, h) => host(`g${h}`, { items: [pkg(`p${h}`), pkg(`q${h}`)] }))
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(...hosts))
    showPage('/updates?group=server')
    const grid = await screen.findByRole('grid')
    expect(within(grid).getAllByRole('row').length).toBeLessThanOrEqual(80)
  })
})

describe('[PATCH-DASH-001 FR-006 FR-014] an answer with missing or unknown fields', () => {
  it('reads an unknown package_state, item type and reason as not up to date', async () => {
    const odd = host('newer', {
      package_state: 'quantum' as never,
      reasons: ['from_the_future' as never],
      up_to_date: true,
      items: [item({ id: 'x', type: 'firmware' as never, name: 'bios', count: 1 })],
    })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(odd))
    const { container } = showTiles()
    const tile = await screen.findByTestId('update-tile-cant_tell')
    expect(tile).toHaveTextContent('1')
    expect(container.querySelector('.text-success-fg')).toBeNull()
    expect(screen.getByTestId('update-all-items-link')).toHaveTextContent('1 outdated item')
  })

  it.fails('never prints NaN when an item arrives without count fields', async () => {
    const broken = host('partial', { items: [{ id: 'p', type: 'package', name: 'curl', security: 'no', held: false, summary: false, lists_out_of_date: false, selectable: false } as never] })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(broken))
    const { container } = showTiles()
    await screen.findByTestId('update-tile-packages')
    // Defect finding Q-06: Math.max(0, undefined) is NaN, so tiles print "NaN".
    expect(container.textContent).not.toContain('NaN')
  })
})

describe('[PATCH-DASH-001 FR-006] a zero must not read as healthy when it is not', () => {
  it.fails('shows no success colour when every host is Not supported', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('winbox'), notSupportedHost('macbox', { os_family: 'macos' })))
    const { container } = showTiles()
    await screen.findByTestId('update-tile-security')
    // Defect finding Q-01: nothing was checked, but every zero tile is green.
    expect(container.querySelector('.text-success-fg')).toBeNull()
  })

  it.fails('shows no success colour on the Containers tile while containers could not be checked', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('boxes', { containers_unchecked: 4 }), upToDateHost('clean')))
    showTiles()
    const tile = await screen.findByTestId('update-tile-containers')
    // Defect finding Q-02: "0" in the success colour beside "4 containers could not be checked".
    expect(tile.querySelector('.text-success-fg')).toBeNull()
  })

  it.fails('does not say "Everything rIOt can check is up to date" when nothing can be checked', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('winbox')))
    showPage('/updates')
    await screen.findByRole('grid')
    // Defect finding Q-03: a fleet of Not supported hosts gets a green all-clear line.
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-017] a failed refresh after a good load', () => {
  it.fails('says so on the device page, not only on the tiles and the updates page', async () => {
    vi.mocked(api.getFleetUpdates)
      .mockResolvedValueOnce(answer(upToDateHost('clean')))
      .mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = renderWithProviders(<DeviceUpdates deviceId="dev-clean" />, { timeZone: clock })
    await screen.findByText('Up to date')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    // Defect finding Q-05: the device page keeps showing "Up to date" with no notice that the refresh failed.
    expect(await screen.findByText(/refresh failed/i)).toBeInTheDocument()
  })
})

// Added by QA Engineer: gaps found by mutation (sort by installed, available and source; the tie-break; the
// "Lists out of date" chip; the tiles' failed-refresh note; the Up to date pill on a contradicting server flag).
describe('[PATCH-DASH-001 AC-020] sorting by every column orders by that column', () => {
  const fleet = () =>
    answer(
      host('alpha', {
        items: [
          pkg('aa', { installed: '3.0', available: '9.0', source: 'zzz' }),
          pkg('bb', { installed: '1.0', available: '8.0', source: 'mmm' }),
          pkg('cc', { installed: '2.0', available: '7.0', source: 'aaa' }),
        ],
      }),
    )
  const names = () =>
    within(screen.getByRole('grid'))
      .getAllByRole('row')
      .slice(1)
      .map(r => r.textContent?.match(/^(aa|bb|cc)/)?.[1])

  it.each([
    ['installed', ['bb', 'cc', 'aa']],
    ['available', ['cc', 'bb', 'aa']],
    ['source', ['cc', 'bb', 'aa']],
  ])('sorts ascending by %s', async (key, expected) => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    showPage(`/updates?sort=${key}:asc`)
    await screen.findByRole('grid')
    expect(names()).toEqual(expected)
  })

  it('keeps equal rows in the same order on every load (tie-break by host, then name)', async () => {
    const same = answer(host('b-host', { items: [pkg('zz'), pkg('yy')] }), host('a-host', { items: [pkg('zz'), pkg('yy')] }))
    vi.mocked(api.getFleetUpdates).mockResolvedValue(same)
    showPage('/updates?sort=type:asc')
    const grid = await screen.findByRole('grid')
    const text = within(grid).getAllByRole('row').slice(1).map(r => r.textContent ?? '')
    expect(text[0]).toContain('a-host')
    expect(text[0]).toContain('yy')
    expect(text[3]).toContain('b-host')
    expect(text[3]).toContain('zz')
  })
})

describe('[PATCH-DASH-001 AC-013 FR-019] a security package read from stale lists says so', () => {
  it('shows "Lists out of date" in the flags of every such row', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(staleHost('stale')))
    showPage('/updates?type=package')
    const grid = await screen.findByRole('grid')
    expect(within(grid).getAllByText('Lists out of date')).toHaveLength(3)
  })
})

describe('[PATCH-DASH-001 AC-017] the tiles keep the last numbers after a failed refresh and say so', () => {
  it('shows the refresh-failed note under the tiles and still shows the numbers', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValueOnce(answer(host('alpha', { items: [pkg('curl')] }))).mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = showTiles()
    await screen.findByTestId('update-tile-packages')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    expect(await screen.findByText('The latest refresh failed. These numbers are from the last successful load.')).toBeInTheDocument()
    expect(within(screen.getByTestId('update-tile-packages')).getByText('1')).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-009] the Up to date pill needs the items, not only the server flag', () => {
  it('does not show "Up to date" for a Known host whose flag says so but which has an outdated container', async () => {
    const contradicting = host('boxes', { up_to_date: true, items: [item({ id: 'container:a', type: 'container', name: 'a' })] })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(contradicting))
    showPage('/updates?group=server')
    await screen.findByRole('grid')
    expect(screen.queryByText('Up to date')).toBeNull()
  })
})
