import { describe, expect, it } from 'vitest'
import {
  NOT_SUPPORTED_TEXT,
  TILE_FILTERS,
  ageInWords,
  allItemsTotal,
  arrangeRows,
  computeTiles,
  countsByType,
  dataQuality,
  hostState,
  hostSummary,
  isListAgeOld,
  isReportOld,
  isUpToDate,
  itemTotal,
  matchingRows,
  statusSentences,
  totalText,
  unknownHostIds,
} from './fleetUpdates'
import { parseUpdatesState, updatesHref, EMPTY_FILTER, type UpdatesFilter } from './updatesUrlState'
import {
  NOW,
  cantTellHost,
  daysAgo,
  everyTypeHost,
  host,
  hoursAgo,
  item,
  minutesAgo,
  notSupportedHost,
  oldAgentHost,
  pkg,
  securityPkg,
  staleHost,
  upToDateHost,
} from '../test/fleetUpdatesFixtures'

const f = (patch: Partial<UpdatesFilter>): UpdatesFilter => ({ ...EMPTY_FILTER, ...patch })

describe('[PATCH-DASH-001 AC-010] an old agent gives 30 and 7, not 37', () => {
  const hosts = [oldAgentHost()]

  it('counts 30 packages with the package filter', () => {
    expect(itemTotal(hosts, TILE_FILTERS.packages)).toBe(30)
  })

  it('counts 7 with the security filter, from the summary row', () => {
    expect(itemTotal(hosts, TILE_FILTERS.security)).toBe(7)
  })

  it('does not count the security summary twice in the unfiltered total', () => {
    expect(allItemsTotal(hosts)).toBe(30)
  })

  it('reads the missing values as unknown security, never as "no"', () => {
    const rows = matchingRows(hosts, f({ flag: ['security'] }))
    expect(rows).toHaveLength(1)
    expect(rows[0].kind === 'item' && rows[0].item.name).toBe('7 security updates; this agent does not say which')
  })
})

describe('[PATCH-DASH-001 AC-013] a host with stale lists adds only its security packages', () => {
  const hosts = [staleHost()]

  it('gives the Security tile 3 and the Package tile 3', () => {
    const tiles = Object.fromEntries(computeTiles(hosts).map(t => [t.key, t.value]))
    expect(tiles.security, 'security').toBe(3)
    expect(tiles.packages, 'packages').toBe(3)
  })

  it('counts the host once in the Can\'t tell tile', () => {
    expect(computeTiles(hosts).find(t => t.key === 'cant_tell')?.value).toBe(1)
  })

  it('marks the rows as coming from out-of-date lists', () => {
    const rows = matchingRows(hosts, TILE_FILTERS.security)
    expect(rows.every(r => r.kind === 'item' && r.item.lists_out_of_date)).toBe(true)
  })
})

describe('[PATCH-DASH-001 AC-014] a pending kernel is not a reboot', () => {
  it('does not count Reboots needed for a host with a kernel package and no reboot item', () => {
    const hosts = [host('kernel-only', { items: [pkg('linux-image-amd64', { class: 'kernel' })] })]
    expect(itemTotal(hosts, TILE_FILTERS.reboots)).toBe(0)
  })

  it('counts one for each host that has a reboot item', () => {
    const hosts = [
      host('a', { items: [item({ id: 'reboot', type: 'reboot', name: 'Reboot required' })] }),
      host('b', { items: [item({ id: 'reboot', type: 'reboot', name: 'Reboot required' })] }),
      host('c'),
    ]
    expect(itemTotal(hosts, TILE_FILTERS.reboots)).toBe(2)
  })
})

describe('[PATCH-DASH-001 AC-015] containers: only update_available is an item', () => {
  it('counts container items and states the containers that could not be checked', () => {
    const hosts = [
      host('a', { containers_unchecked: 2, items: [item({ id: 'container:1', type: 'container', name: 'web' }), item({ id: 'container:2', type: 'container', name: 'db' })] }),
      host('b', { containers_unchecked: 1 }),
    ]
    expect(itemTotal(hosts, TILE_FILTERS.containers)).toBe(2)
    expect(dataQuality(hosts).containersUnchecked).toBe(3)
  })

  it('ignores a negative number from a bad server', () => {
    expect(dataQuality([host('a', { containers_unchecked: -4 })]).containersUnchecked).toBe(0)
  })
})

describe('[PATCH-DASH-001 AC-018] the all-items total includes types that have no tile', () => {
  it('counts a DietPi update, a release upgrade and an outdated agent as 3', () => {
    const hosts = [
      host('a', {
        items: [
          item({ id: 'extra:dietpi', type: 'extra', name: 'DietPi' }),
          item({ id: 'release', type: 'release', name: 'Debian 14' }),
          item({ id: 'agent', type: 'agent', name: 'rIOt agent' }),
        ],
      }),
    ]
    expect(allItemsTotal(hosts)).toBe(3)
    expect(computeTiles(hosts).filter(t => t.key !== 'cant_tell').every(t => t.value === 0)).toBe(true)
  })
})

describe('[PATCH-DASH-001 AC-012] a tile and its filtered page state the same number', () => {
  const hosts = [
    everyTypeHost('alpha'),
    oldAgentHost('oldie'),
    staleHost('stale'),
    cantTellHost('quiet', ['no_data'], { updates_at: null, lists_refreshed_at: null }),
    notSupportedHost('windy'),
    upToDateHost('clean'),
  ]

  it.each(['security', 'packages', 'reboots', 'containers', 'cant_tell'] as const)('the %s tile equals itemTotal of the filter in its own link', key => {
    const tile = computeTiles(hosts).find(t => t.key === key)!
    const { filter } = parseUpdatesState(tile.href.split('?')[1] ?? '')
    expect(itemTotal(hosts, filter), `${key} page total`).toBe(tile.value)
    expect(tile.href).toBe(updatesHref(TILE_FILTERS[key]))
  })

  it('counts hosts, not items, behind the Can\'t tell tile', () => {
    expect(computeTiles(hosts).find(t => t.key === 'cant_tell')?.value).toBe(3)
  })

  it('does not count the Not supported host in the Can\'t tell tile', () => {
    expect(itemTotal(hosts, f({ type: ['status'], state: ['not_supported'] }))).toBe(1)
  })
})

describe('[PATCH-DASH-001 AC-009] only a Known host with nothing outdated is up to date', () => {
  it('is up to date when Known, flagged by the server and listing nothing', () => {
    expect(isUpToDate(upToDateHost('a'))).toBe(true)
    expect(hostSummary(upToDateHost('a'))).toBe('Up to date')
  })

  it('loses the label when one container is outdated', () => {
    const h = upToDateHost('a')
    h.items = [item({ id: 'container:1', type: 'container', name: 'web' })]
    expect(isUpToDate(h)).toBe(false)
    expect(hostSummary(h)).not.toBe('Up to date')
  })

  it('does not trust a server flag that contradicts the items', () => {
    const h = host('a', { up_to_date: true, items: [pkg('curl')] })
    expect(isUpToDate(h)).toBe(false)
  })

  it('is never up to date when the state is Can\'t tell, whatever the flag says', () => {
    expect(isUpToDate(cantTellHost('a', ['report_old'], { up_to_date: true }))).toBe(false)
  })

  it('reads a host with only an agent item calmly, as that item and not as zero updates', () => {
    const h = host('a', { items: [item({ id: 'agent', type: 'agent', name: 'rIOt agent' })] })
    expect(hostSummary(h)).toBe('1 rIOt agent update')
    expect(isUpToDate(h)).toBe(false)
  })

  it('reads a host with only a container item as that item', () => {
    const h = host('a', { items: [item({ id: 'container:1', type: 'container', name: 'web' }), item({ id: 'container:2', type: 'container', name: 'db' })] })
    expect(hostSummary(h)).toBe('2 container images outdated')
  })

  it('does not call a host up to date when the server says no but lists nothing', () => {
    expect(hostSummary(host('a'))).toBe('Not confirmed up to date')
  })
})

describe('[PATCH-DASH-001 AC-004] a zero from a Can\'t tell host reads "0 known"', () => {
  it('summarises an empty Can\'t tell host as 0 known', () => {
    expect(hostSummary(cantTellHost('a', ['list_age_old']))).toBe('0 known')
  })

  it('shows what is known as a floor', () => {
    expect(hostSummary(staleHost())).toBe('Last known: 3 package updates (3 security)')
  })

  it('writes a total of zero as "0 known" while any host cannot tell, and plainly otherwise', () => {
    const quality = dataQuality([cantTellHost('a', ['no_data'])])
    expect(totalText(0, quality)).toBe('0 known')
    expect(totalText(4, quality)).toBe('4')
    expect(totalText(0, quality, true)).toBe('0')
    expect(totalText(0, dataQuality([upToDateHost('a')]))).toBe('0')
  })
})

describe('[PATCH-DASH-001 AC-007] a host with no report says why in words', () => {
  it('reads "No update data"', () => {
    const h = cantTellHost('a', ['no_data'], { updates_at: null, lists_refreshed_at: null })
    expect(statusSentences(h, NOW)).toEqual(['No update data'])
  })
})

describe('[PATCH-DASH-001 AC-005] every reason is a sentence, all of them shown, with their ages', () => {
  it('names the report age and the list age', () => {
    const h = cantTellHost('a', ['report_old', 'list_age_old'], { updates_at: daysAgo(3), lists_refreshed_at: daysAgo(60) })
    expect(statusSentences(h, NOW)).toEqual(['Last report 3 days ago', 'Package lists last refreshed 60 days ago'])
  })

  it('maps every other reason to its words', () => {
    const h = cantTellHost('a', ['lists_stale', 'lists_unknown', 'list_age_unknown', 'check_failed', 'list_age_future'])
    expect(statusSentences(h, NOW)).toEqual([
      'Package lists out of date',
      'Package list freshness not reported',
      'Package list age not reported',
      'Package check failed',
      'Package list time is ahead of the clock',
    ])
  })

  it('still gives a sentence for a reason this dashboard does not know', () => {
    const h = cantTellHost('a', ['brand_new_reason' as never])
    expect(statusSentences(h, NOW)).toEqual(['Package data could not be confirmed'])
  })

  it('still gives a sentence when the server says Can\'t tell and names no reason', () => {
    expect(statusSentences(cantTellHost('a', []), NOW)).toEqual(['Package data could not be confirmed'])
  })

  it('marks an old report and old lists as old', () => {
    expect(isReportOld(cantTellHost('a', ['report_old']))).toBe(true)
    expect(isReportOld(cantTellHost('a', ['check_failed']))).toBe(false)
    expect(isListAgeOld(cantTellHost('a', ['list_age_old']))).toBe(true)
    expect(isListAgeOld(cantTellHost('a', ['lists_stale']))).toBe(true)
    expect(isListAgeOld(cantTellHost('a', ['no_data']))).toBe(false)
  })
})

describe('[PATCH-DASH-001 AC-005] ages are worded the same way at every boundary', () => {
  it.each([
    [0, 'less than a minute'],
    [59_000, 'less than a minute'],
    [60_000, '1 minute'],
    [59 * 60_000, '59 minutes'],
    [3_600_000, '1 hour'],
    [23 * 3_600_000, '23 hours'],
    [24 * 3_600_000, '1 day'],
    [24 * 3_600_000 + 60_000, '1 day'],
    [60 * 86_400_000, '60 days'],
  ])('%i ms old reads "%s"', (ms, words) => {
    expect(ageInWords(new Date(NOW - ms).toISOString(), NOW)).toBe(words)
  })

  it('has no age for a missing, unreadable or future time', () => {
    expect(ageInWords(null, NOW)).toBeNull()
    expect(ageInWords('not a time', NOW)).toBeNull()
    expect(ageInWords(new Date(NOW + 3_600_000).toISOString(), NOW)).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-008] a Not supported host is never up to date and never can\'t tell', () => {
  const win = notSupportedHost('windy')

  it('says so in one sentence', () => {
    expect(statusSentences(win, NOW)).toEqual([NOT_SUPPORTED_TEXT])
    expect(hostSummary(win)).toBe(NOT_SUPPORTED_TEXT)
    expect(NOT_SUPPORTED_TEXT).toBe('Not supported: rIOt does not collect package updates on this system')
  })

  it('is not up to date', () => {
    expect(isUpToDate(win)).toBe(false)
  })

  it('stays outside the Can\'t tell number and is counted on its own', () => {
    const quality = dataQuality([win, cantTellHost('a', ['no_data'])])
    expect(quality.cantTell).toBe(1)
    expect(quality.notSupported).toBe(1)
  })
})

describe('[PATCH-DASH-001 AC-072] a Not supported host stays so when its reports have expired', () => {
  it('is Not supported with no report time at all', () => {
    const mac = notSupportedHost('mac', { os_family: 'macos', updates_at: null })
    expect(hostState(mac)).toBe('not_supported')
    expect(statusSentences(mac, NOW)).toEqual([NOT_SUPPORTED_TEXT])
  })
})

describe('[PATCH-DASH-001 AC-003] an unrecognised state is Can\'t tell, never up to date', () => {
  it('treats a package_state from a newer server as Can\'t tell', () => {
    const h = host('a', { package_state: 'asleep' as never, up_to_date: true })
    expect(hostState(h)).toBe('cant_tell')
    expect(isUpToDate(h)).toBe(false)
  })
})

describe('[PATCH-DASH-001 AC-016] the oldest report is stated for the hosts that cannot tell', () => {
  it('finds the oldest report time and counts hosts without one', () => {
    const hosts = [
      cantTellHost('a', ['report_old'], { updates_at: daysAgo(15) }),
      cantTellHost('b', ['report_old'], { updates_at: daysAgo(2) }),
      cantTellHost('c', ['no_data'], { updates_at: null }),
      upToDateHost('d'),
    ]
    const quality = dataQuality(hosts)
    expect(quality.cantTell).toBe(3)
    expect(quality.oldestReportAt).toBe(daysAgo(15))
    expect(quality.withoutReport).toBe(1)
  })

  it('has no oldest report when every host is Known', () => {
    expect(dataQuality([upToDateHost('a')]).oldestReportAt).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-020] filters, search and sort', () => {
  const hosts = [
    host('alpha', { items: [securityPkg('openssl', { installed: '3.0.1', available: '3.0.2' }), pkg('curl', { source: 'stable' }), pkg('vim', { held: true })] }),
    host('bravo', { items: [pkg('openssl', { installed: '3.1.0', available: '3.1.1' })] }),
    cantTellHost('charlie', ['no_data'], { updates_at: null }),
  ]

  it('searches host, item, versions and source, case-insensitively', () => {
    const names = (q: string) => matchingRows(hosts, f({ q })).filter(r => r.kind === 'item').map(r => r.kind === 'item' && `${r.host.hostname}/${r.item.name}`)
    expect(names('OPENSSL')).toEqual(['alpha/openssl', 'bravo/openssl'])
    expect(names('3.1.1')).toEqual(['bravo/openssl'])
    expect(names('bravo')).toEqual(['bravo/openssl'])
    expect(names('stable-security')).toEqual(['alpha/openssl'])
  })

  it('filters by flag, treating several flags as "any of"', () => {
    const names = (flag: UpdatesFilter['flag']) => matchingRows(hosts, f({ flag })).map(r => r.kind === 'item' && r.item.name)
    expect(names(['security'])).toEqual(['openssl'])
    expect(names(['held'])).toEqual(['vim'])
    expect(names(['security', 'held'])).toEqual(['openssl', 'vim'])
  })

  it('filters by host and by host state', () => {
    expect(matchingRows(hosts, f({ host: ['dev-bravo'] }))).toHaveLength(1)
    expect(matchingRows(hosts, f({ state: ['cant_tell'] })).map(r => r.host.hostname)).toEqual(['charlie'])
    expect(matchingRows(hosts, f({ state: ['known'] }))).toHaveLength(4)
  })

  it('shows a status row for every host that cannot tell, but not when a flag or a package type is asked for', () => {
    expect(matchingRows(hosts, EMPTY_FILTER).filter(r => r.kind === 'status').map(r => r.host.hostname)).toEqual(['charlie'])
    expect(matchingRows(hosts, f({ type: ['status'] })).every(r => r.kind === 'status')).toBe(true)
    expect(matchingRows(hosts, f({ type: ['package'] })).some(r => r.kind === 'status')).toBe(false)
    expect(matchingRows(hosts, f({ flag: ['security'] })).some(r => r.kind === 'status')).toBe(false)
  })

  it('counts a Can\'t tell host as one in a status-only view, and as nothing in an item view', () => {
    expect(itemTotal(hosts, f({ type: ['status'] }))).toBe(1)
    expect(itemTotal(hosts, EMPTY_FILTER)).toBe(4)
  })

  it('sorts by every column, ascending and descending, with a stable tie-break', () => {
    const order = (key: UpdatesFilter['sort']['key'], direction: 'asc' | 'desc') =>
      arrangeRows(matchingRows(hosts, EMPTY_FILTER), f({ sort: { key, direction } }))
        .filter(r => r.kind === 'item')
        .map(r => r.kind === 'item' && `${r.host.hostname}/${r.item.name}`)
    expect(order('item', 'asc')).toEqual(['alpha/curl', 'alpha/openssl', 'bravo/openssl', 'alpha/vim'])
    expect(order('item', 'desc')).toEqual(['alpha/vim', 'alpha/openssl', 'bravo/openssl', 'alpha/curl'])
    expect(order('server', 'desc')[0]).toBe('bravo/openssl')
    expect(order('available', 'asc')[0]).toBe('alpha/curl')
    expect(order('flags', 'desc')[0]).toBe('alpha/openssl')
    expect(order('installed', 'asc')).toHaveLength(4)
    expect(order('type', 'asc')).toHaveLength(4)
    expect(order('source', 'asc')).toHaveLength(4)
  })

  it('puts status rows first, so a host that cannot tell is never buried', () => {
    const rows = arrangeRows(matchingRows(hosts, EMPTY_FILTER), EMPTY_FILTER)
    expect(rows[0].kind).toBe('status')
  })

  it('groups by server with one header per host, its status row first, and the host\'s own total', () => {
    const rows = arrangeRows(matchingRows(hosts, f({ group: true })), f({ group: true }))
    expect(rows.map(r => r.kind)).toEqual(['group', 'item', 'item', 'item', 'group', 'item', 'group', 'status'])
    const headers = rows.filter(r => r.kind === 'group')
    expect(headers.map(h => h.kind === 'group' && [h.host.hostname, h.total])).toEqual([['alpha', 3], ['bravo', 1], ['charlie', 0]])
  })

  it('reverses the group order with server descending', () => {
    const rows = arrangeRows(matchingRows(hosts, f({ group: true })), f({ group: true, sort: { key: 'server', direction: 'desc' } }))
    expect(rows.filter(r => r.kind === 'group').map(r => r.host.hostname)).toEqual(['charlie', 'bravo', 'alpha'])
  })

  it('keeps unique row keys even if the server repeats an item id', () => {
    const dup = [host('a', { items: [pkg('x'), pkg('x')] })]
    const keys = matchingRows(dup, EMPTY_FILTER).map(r => r.key)
    expect(new Set(keys).size).toBe(2)
  })

  it('names the host IDs of a filter that match no host', () => {
    expect(unknownHostIds(f({ host: ['dev-alpha', 'dev-ghost'] }), hosts)).toEqual(['dev-ghost'])
  })
})

describe('[PATCH-DASH-001 AC-019] one item of every type has one row with all columns', () => {
  it('has a row for each of the nine items and counts per type', () => {
    const h = everyTypeHost()
    const rows = matchingRows([h], EMPTY_FILTER)
    expect(rows).toHaveLength(h.items.length)
    const counts = countsByType(h)
    expect(counts).toEqual({ package: 4, reboot: 1, release: 1, extra: 1, container: 1, agent: 1 })
  })
})

describe('[PATCH-DASH-001 AC-017] data that cannot be read is never counted as zero', () => {
  it('has no total of its own: callers must have the data to call itemTotal', () => {
    expect(itemTotal([], EMPTY_FILTER)).toBe(0)
    expect(dataQuality([])).toEqual({ known: 0, cantTell: 0, notSupported: 0, oldestReportAt: null, withoutReport: 0, containersUnchecked: 0 })
    expect(totalText(0, dataQuality([]))).toBe('0')
  })
})

describe('[PATCH-DASH-001 AC-005] report and list ages are read from the instants given', () => {
  it('uses the injected clock only', () => {
    expect(ageInWords(minutesAgo(5), NOW)).toBe('5 minutes')
    expect(ageInWords(hoursAgo(5), NOW)).toBe('5 hours')
  })
})
