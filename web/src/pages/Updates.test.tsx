import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import Updates from './Updates'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'
import {
  NOW,
  answer,
  cantTellHost,
  daysAgo,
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

vi.mock('../api/client', () => ({
  api: { getFleetUpdates: vi.fn() },
}))

function show(route = '/updates') {
  return renderWithProviders(<Updates />, { route, path: '/updates', showLocation: true, timeZone: { now: () => NOW } })
}

const total = () => screen.getByTestId('updates-total')
const location = () => screen.getByTestId('location').textContent

beforeEach(() => {
  vi.clearAllMocks()
})

describe('[PATCH-DASH-001 AC-019] one row per outdated item with every column and flag', () => {
  it('has the seven columns', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    show()
    const grid = await screen.findByRole('grid', { name: 'Outdated items' })
    for (const name of ['Item', 'Server', 'Installed', 'Available', 'Type', 'Source', 'Flags']) {
      expect(within(grid).getByRole('columnheader', { name: new RegExp(`^${name}`) }), name).toBeInTheDocument()
    }
  })

  it('has a row for each item type with its flags in words', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    show()
    const grid = await screen.findByRole('grid')
    const rowOf = (name: string) => within(grid).getByRole('row', { name: new RegExp(name) })
    expect(rowOf('openssl')).toHaveTextContent('Security')
    expect(rowOf('nginx')).toHaveTextContent('Held')
    expect(rowOf('linux-image-amd64')).toHaveTextContent('Kernel')
    expect(rowOf('linux-image-amd64')).toHaveTextContent('Security')
    expect(rowOf('Reboot required')).toHaveTextContent('Reboot')
    expect(rowOf('Debian 14')).toHaveTextContent('OS release')
    expect(rowOf('DietPi')).toHaveTextContent('Extra updater')
    expect(rowOf('web')).toHaveTextContent('Container')
    expect(rowOf('rIOt agent')).toHaveTextContent('rIOt agent')
    expect(rowOf('openssl')).toHaveTextContent('alpha')
    expect(rowOf('curl')).toHaveTextContent('1.0-1')
    expect(rowOf('curl')).toHaveTextContent('1.0-2')
    expect(rowOf('curl')).toHaveTextContent('stable')
  })

  it('states the number of outdated items it lists', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    show()
    await screen.findByRole('grid')
    expect(total()).toHaveTextContent('9 outdated items')
  })
})

describe('[PATCH-DASH-001 AC-010] an old agent: Not reported, one summary row, 30 and not 37', () => {
  it('shows the package filter total as 30', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(oldAgentHost()))
    show('/updates?type=package')
    await screen.findByRole('grid')
    expect(total()).toHaveTextContent('30 outdated items')
  })

  it('shows the security filter as one summary row that says 7 and does not say which', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(oldAgentHost()))
    show('/updates?type=package&flag=security')
    const grid = await screen.findByRole('grid')
    expect(total()).toHaveTextContent('7 outdated items')
    expect(within(grid).getByText('7 security updates; this agent does not say which')).toBeInTheDocument()
    expect(within(grid).queryByText('30 more packages')).toBeNull()
  })

  it('reads missing package values as "Not reported"', async () => {
    const bare = pkg('bare', { installed: undefined, available: undefined, source: undefined, security: 'unknown' })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('a', { items: [bare] })))
    show()
    const row = within(await screen.findByRole('grid')).getByRole('row', { name: /bare/ })
    expect(within(row).getAllByText('Not reported')).toHaveLength(3)
    expect(row).toHaveTextContent('Security not reported')
  })
})

describe('[PATCH-DASH-001 AC-012] the page states the same number as the tile that opened it', () => {
  it.each([
    ['/updates?type=package&flag=security', '2 outdated items'],
    ['/updates?type=package', '4 outdated items'],
    ['/updates?type=reboot', '1 outdated item'],
    ['/updates?type=container', '1 outdated item'],
    ['/updates?type=status&state=cant_tell', '1 host'],
  ])('%s states %s', async (route, text) => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost(), upToDateHost('clean'), cantTellHost('quiet', ['no_data'], { updates_at: null })))
    show(route)
    await screen.findByRole('grid')
    expect(total()).toHaveTextContent(text)
  })
})

describe('[PATCH-DASH-001 AC-020] search, filter, sort and grouping live in the URL', () => {
  const fleet = () => answer(host('alpha', { items: [securityPkg('openssl'), pkg('curl')] }), host('bravo', { items: [pkg('openssl')] }))

  it('restores filters, search, sort and grouping from the URL after a reload', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show('/updates?q=openssl&type=package&sort=item:desc&group=server')
    const grid = await screen.findByRole('grid')
    expect(screen.getByRole('searchbox', { name: 'Search' })).toHaveValue('openssl')
    expect(screen.getByRole('button', { name: /Package/, pressed: true })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Group by server' })).toBeChecked()
    expect(within(grid).getByRole('columnheader', { name: /^Item/ })).toHaveAttribute('aria-sort', 'descending')
    expect(within(grid).queryByRole('row', { name: /curl/ })).toBeNull()
    expect(within(grid).getAllByRole('row', { name: /openssl/ }).length).toBe(2)
    expect(total()).toHaveTextContent('2 outdated items')
  })

  it('writes a toggled filter to the URL', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show()
    await screen.findByRole('grid')
    await userEvent.click(screen.getByRole('button', { name: 'Security' }))
    expect(location()).toBe('/updates?flag=security')
    expect(total()).toHaveTextContent('1 outdated item')
    await userEvent.click(screen.getByRole('checkbox', { name: 'Group by server' }))
    expect(location()).toBe('/updates?flag=security&group=server')
  })

  it('writes the search to the URL', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show()
    await screen.findByRole('grid')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'curl')
    expect(location()).toBe('/updates?q=curl')
    expect(total()).toHaveTextContent('1 outdated item')
  })

  it('sorts when a column header is pressed, descending on the second press', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show()
    const grid = await screen.findByRole('grid')
    await userEvent.click(within(grid).getByRole('button', { name: 'Item' }))
    expect(location()).toBe('/updates?sort=item%3Aasc')
    await userEvent.click(within(grid).getByRole('button', { name: /^Item/ }))
    expect(location()).toBe('/updates?sort=item%3Adesc')
    const names = within(grid).getAllByRole('row').slice(1).map(r => r.textContent)
    expect(names[0]).toContain('openssl')
  })

  it('shows a group header for each server when grouped', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show('/updates?group=server')
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByRole('row', { name: /^alpha/ })).toHaveTextContent('2 items')
    expect(within(grid).getByRole('row', { name: /^bravo/ })).toHaveTextContent('1 item')
  })

  it('clears the filters', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(fleet())
    show('/updates?flag=held')
    await screen.findByText('Nothing matches this filter')
    await userEvent.click(screen.getAllByRole('button', { name: 'Clear filters' })[0])
    await waitFor(() => expect(location()).toBe('/updates'))
  })
})

describe('[PATCH-DASH-001 AC-020] an unknown filter value shows a notice and is ignored', () => {
  it('names the value and still shows the rest of the view', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl')] })))
    show('/updates?type=package,bogus&sort=colour:asc')
    await screen.findByRole('grid')
    const notice = screen.getByTestId('updates-ignored-notice')
    expect(notice).toHaveTextContent('type=bogus')
    expect(notice).toHaveTextContent('sort=colour:asc')
    expect(total()).toHaveTextContent('1 outdated item')
  })

  it('ignores a host ID that matches no host, with a notice, instead of emptying the table', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl')] })))
    show('/updates?host=dev-ghost')
    await screen.findByRole('grid')
    expect(screen.getByTestId('updates-ignored-notice')).toHaveTextContent('host=dev-ghost')
    expect(total()).toHaveTextContent('1 outdated item')
  })
})

describe('[PATCH-DASH-001 AC-021] a host that cannot tell has a status row and no "up to date"', () => {
  it('shows the reasons and the age on the row, and never says everything is up to date', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(
      answer(upToDateHost('clean'), cantTellHost('sleepy', ['report_old', 'list_age_old'], { updates_at: daysAgo(3), lists_refreshed_at: daysAgo(60) })),
    )
    show()
    const grid = await screen.findByRole('grid')
    const row = within(grid).getByRole('row', { name: /sleepy/ })
    expect(row).toHaveTextContent("Can't tell")
    expect(row).toHaveTextContent('Last report 3 days ago')
    expect(row).toHaveTextContent('Package lists last refreshed 60 days ago')
    expect(screen.queryByText(/Everything is up to date/)).toBeNull()
    expect(screen.queryByTestId('updates-all-current')).toBeNull()
  })

  it('shows a Not supported host with its sentence and does not count it as an item', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(notSupportedHost('windy'), upToDateHost('clean')))
    show()
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByRole('row', { name: /windy/ })).toHaveTextContent('Not supported: rIOt does not collect package updates on this system')
    expect(total()).toHaveTextContent('0 outdated items')
    expect(screen.getByTestId('updates-all-current')).toHaveTextContent('Everything rIOt can check is up to date.')
  })

  it('says the oldest report age and offers the hosts when a type filter hides their status rows', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(staleHost(), cantTellHost('sleepy', ['report_old'], { updates_at: daysAgo(15) })))
    show('/updates?type=package')
    await screen.findByRole('grid')
    expect(screen.getByTestId('updates-cant-tell-note')).toHaveTextContent("2 hosts can't tell. Numbers include their last known data; the oldest report is 15 days old.")
    expect(screen.getByRole('link', { name: 'Show those hosts' })).toHaveAttribute('href', '/updates?type=status&state=cant_tell')
  })

  it('does not call a zero "0" while a host cannot tell', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(cantTellHost('sleepy', ['no_data'], { updates_at: null })))
    show('/updates?type=reboot')
    await screen.findByText('Nothing matches this filter')
    expect(total()).toHaveTextContent('0 known')
  })
})

describe('[PATCH-DASH-001 AC-017] three different messages for nothing, up to date, and could not load', () => {
  it('says "Nothing matches this filter" for a filter that matches nothing', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl')] })))
    show('/updates?q=zzz')
    expect(await screen.findByText('Nothing matches this filter')).toBeInTheDocument()
    expect(screen.queryByText('Everything is up to date')).toBeNull()
  })

  it('says "Everything is up to date" only when every host is Known and has nothing outdated', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(upToDateHost('a'), upToDateHost('b')))
    show()
    expect(await screen.findByText('Everything is up to date')).toBeInTheDocument()
    expect(screen.queryByText('Nothing matches this filter')).toBeNull()
  })

  it('does not say it for a Known host that the server does not call up to date', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('a')))
    show()
    expect(await screen.findByText('No outdated items are listed')).toBeInTheDocument()
    expect(screen.queryByText('Everything is up to date')).toBeNull()
  })

  it('shows an error with Retry, no zeros and no "up to date", when the request fails', async () => {
    vi.mocked(api.getFleetUpdates).mockRejectedValue(new Error('HTTP 500: Internal Server Error'))
    show()
    const alert = await screen.findByRole('alert')
    expect(within(alert).getByText("Couldn't load updates")).toBeInTheDocument()
    expect(screen.queryByTestId('updates-total')).toBeNull()
    expect(screen.queryByText(/up to date/i)).toBeNull()
    expect(screen.queryByText('Nothing matches this filter')).toBeNull()
  })

  it('says there are no devices when the fleet is empty, not that everything is up to date', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer())
    show()
    expect(await screen.findByText('No devices yet')).toBeInTheDocument()
    expect(screen.queryByText('Everything is up to date')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-022] container and agent rows lead to the existing update actions', () => {
  it('links a container to its container page and the agent to the device page', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    show()
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByRole('link', { name: 'web' })).toHaveAttribute('href', '/docker/containers/dev-alpha/web')
    expect(within(grid).getByRole('link', { name: 'rIOt agent' })).toHaveAttribute('href', '/devices/dev-alpha')
  })

  it('offers no action buttons: this page only reads', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(everyTypeHost()))
    show()
    await screen.findByRole('grid')
    for (const label of [/Check now/i, /Security only/i, /Patch selected/i, /Patch everything/i, /Repair/i]) {
      expect(screen.queryByRole('button', { name: label })).toBeNull()
    }
    expect(screen.queryAllByRole('checkbox').map(c => c.getAttribute('aria-label'))).not.toContain(expect.stringMatching(/^Select /))
  })
})

describe('[PATCH-DASH-001 AC-056] only the rows in view are drawn', () => {
  it('draws far fewer than 200 rows for 1,000 rows and says how many there are', async () => {
    const items = Array.from({ length: 1000 }, (_, i) => pkg(`pkg-${String(i).padStart(4, '0')}`))
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('big', { items })))
    show()
    const grid = await screen.findByRole('grid')
    const drawn = within(grid).getAllByRole('row').length - 1
    expect(drawn).toBeGreaterThan(0)
    expect(drawn).toBeLessThanOrEqual(200)
    expect(grid).toHaveAttribute('aria-rowcount', '1001')
    expect(screen.getByText(/1000 rows\. Only the rows in view are drawn, never more than 200 at a time/)).toBeInTheDocument()
    expect(total()).toHaveTextContent('1000 outdated items')
  })
})

describe('[PATCH-DASH-001 AC-054] every string from a server is plain text', () => {
  it('shows markup in a package name, version, source and host name as text', async () => {
    const hostile = pkg('<img src=x onerror=alert(1)>', { installed: '<b>1</b>', available: '<script>alert(2)</script>', source: '"><svg onload=alert(3)>' })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('<u>evil</u>', { items: [hostile] }), cantTellHost('<i>quiet</i>', ['no_data'], { updates_at: null })))
    const { container } = show()
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByText('<img src=x onerror=alert(1)>')).toBeInTheDocument()
    expect(within(grid).getByText('<b>1</b>')).toBeInTheDocument()
    expect(container.querySelector('img, script, svg, b, u, i')).toBeNull()
  })

  it('keeps control and right-to-left characters inert text', async () => {
    const name = 'a‮b\u0007c'
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg(name)] })))
    show()
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByText(name)).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-058] the page works from the keyboard and for a screen reader', () => {
  it('reaches the filter buttons with Tab and changes the filter with Enter', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [securityPkg('openssl'), pkg('curl')] })))
    show()
    await screen.findByRole('grid')
    const target = screen.getByRole('button', { name: 'Security' })
    for (let i = 0; i < 30 && document.activeElement !== target; i++) await userEvent.tab()
    expect(target).toHaveFocus()
    await userEvent.keyboard('{Enter}')
    expect(location()).toBe('/updates?flag=security')
    expect(screen.getByRole('button', { name: /Security/, pressed: true })).toBeInTheDocument()
  })

  it('names the filter groups, the grid and the sortable columns', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl')] })))
    show()
    const grid = await screen.findByRole('grid', { name: 'Outdated items' })
    for (const legend of ['Type', 'Flag', 'Host state']) {
      expect(screen.getByRole('group', { name: legend })).toBeInTheDocument()
    }
    expect(within(grid).getByRole('button', { name: 'Item' })).toBeInTheDocument()
  })

  it('announces the total politely', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [pkg('curl')] })))
    show()
    await screen.findByRole('grid')
    expect(total()).toHaveAttribute('aria-live', 'polite')
  })

  it('does not tell states by colour alone: every state has a word', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(cantTellHost('sleepy', ['no_data'], { updates_at: null }), notSupportedHost('windy'), upToDateHost('clean')))
    show('/updates?group=server')
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByRole('row', { name: /sleepy/ })).toHaveTextContent("Can't tell")
    expect(within(grid).getByRole('row', { name: /windy/ })).toHaveTextContent('Not supported')
  })
})

describe('[PATCH-DASH-001 AC-017] a failed refresh keeps the last good data and says so', () => {
  it('shows the last answer with a notice after a later request fails', async () => {
    vi.mocked(api.getFleetUpdates).mockResolvedValueOnce(answer(host('alpha', { items: [pkg('curl')] }))).mockRejectedValue(new Error('HTTP 500'))
    const { queryClient } = show()
    await screen.findByRole('grid')
    await queryClient.refetchQueries({ queryKey: ['fleet-updates'] })
    expect(await screen.findByText('The latest refresh failed. This is the last successful load.')).toBeInTheDocument()
    expect(screen.getByRole('grid')).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-015] an item the page does not know is still listed', () => {
  it('lists an item type from a newer server as a row with its name', async () => {
    const odd = item({ id: 'x', type: 'firmware' as never, name: 'BIOS 2.0' })
    vi.mocked(api.getFleetUpdates).mockResolvedValue(answer(host('alpha', { items: [odd] })))
    show()
    const grid = await screen.findByRole('grid')
    expect(within(grid).getByRole('row', { name: /BIOS 2\.0/ })).toBeInTheDocument()
  })
})
