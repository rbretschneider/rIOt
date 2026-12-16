import { describe, expect, it } from 'vitest'
import {
  DEFAULT_SORT,
  EMPTY_FILTER,
  hasActiveFilter,
  ignoredNotice,
  parseUpdatesState,
  serializeUpdatesState,
  updatesHref,
  type UpdatesFilter,
} from './updatesUrlState'

describe('[PATCH-DASH-001 AC-020] filters live in the URL', () => {
  it('reads every parameter into the filter', () => {
    const { filter, ignored } = parseUpdatesState('?q=ssl&type=package,container&flag=security,held&host=a,b&state=cant_tell&sort=available:desc&group=server')
    expect(filter).toEqual({
      q: 'ssl',
      type: ['package', 'container'],
      flag: ['security', 'held'],
      host: ['a', 'b'],
      state: ['cant_tell'],
      sort: { key: 'available', direction: 'desc' },
      group: true,
    })
    expect(ignored).toEqual([])
  })

  it('round-trips: serialize then parse gives the same filter', () => {
    const filter: UpdatesFilter = {
      q: 'open ssl',
      type: ['package', 'agent'],
      flag: ['reboot_class'],
      host: ['dev-1'],
      state: ['known', 'not_supported'],
      sort: { key: 'flags', direction: 'desc' },
      group: true,
    }
    expect(parseUpdatesState(serializeUpdatesState(filter)).filter).toEqual(filter)
  })

  it('writes nothing for the default filter, so a bare /updates stays bare', () => {
    expect(serializeUpdatesState(EMPTY_FILTER)).toBe('')
    expect(updatesHref(EMPTY_FILTER)).toBe('/updates')
    expect(parseUpdatesState('').filter).toEqual(EMPTY_FILTER)
  })

  it('builds the link a tile uses', () => {
    expect(updatesHref({ ...EMPTY_FILTER, type: ['package'], flag: ['security'] })).toBe('/updates?type=package&flag=security')
    expect(updatesHref({ ...EMPTY_FILTER, type: ['status'], state: ['cant_tell'] })).toBe('/updates?type=status&state=cant_tell')
  })
})

describe('[PATCH-DASH-001 AC-020] an unknown filter value is ignored with a notice', () => {
  it('drops unknown values of list parameters and reports them', () => {
    const { filter, ignored } = parseUpdatesState('type=package,bogus&flag=nope&state=asleep')
    expect(filter.type).toEqual(['package'])
    expect(filter.flag).toEqual([])
    expect(filter.state).toEqual([])
    expect(ignored).toEqual([
      { param: 'type', value: 'bogus' },
      { param: 'flag', value: 'nope' },
      { param: 'state', value: 'asleep' },
    ])
  })

  it('keeps the default sort and reports a bad sort column, a bad direction and a bad group', () => {
    const column = parseUpdatesState('sort=colour:asc')
    expect(column.filter.sort).toEqual(DEFAULT_SORT)
    expect(column.ignored).toEqual([{ param: 'sort', value: 'colour:asc' }])
    const direction = parseUpdatesState('sort=item:sideways')
    expect(direction.filter.sort).toEqual(DEFAULT_SORT)
    expect(direction.ignored).toEqual([{ param: 'sort', value: 'item:sideways' }])
    const group = parseUpdatesState('group=planet')
    expect(group.filter.group).toBe(false)
    expect(group.ignored).toEqual([{ param: 'group', value: 'planet' }])
  })

  it('says so in words, naming the parameter and value', () => {
    expect(ignoredNotice([{ param: 'type', value: 'bogus' }])).toBe('Ignored unknown filter value in the link: type=bogus.')
    expect(ignoredNotice([{ param: 'type', value: 'x' }, { param: 'flag', value: 'y' }])).toContain('values')
  })

  it('caps the notice at five values and counts the rest', () => {
    const many = Array.from({ length: 8 }, (_, i) => ({ param: 'type', value: `v${i}` }))
    expect(ignoredNotice(many)).toContain('and 3 more')
  })
})

describe('[PATCH-DASH-001 AC-020] the URL is untrusted input', () => {
  it('deduplicates, trims and bounds what it reads', () => {
    const { filter } = parseUpdatesState(`q=${'x'.repeat(500)}&type=package,package&host=${Array.from({ length: 80 }, (_, i) => `h${i}`).join(',')}`)
    expect(filter.q).toHaveLength(200)
    expect(filter.type).toEqual(['package'])
    expect(filter.host).toHaveLength(50)
  })

  it('treats markup in the search as plain text', () => {
    expect(parseUpdatesState('q=%3Cimg%20src%3Dx%20onerror%3Dalert(1)%3E').filter.q).toBe('<img src=x onerror=alert(1)>')
  })

  it('reports when a filter is active so Clear filters has something to clear', () => {
    expect(hasActiveFilter(EMPTY_FILTER)).toBe(false)
    expect(hasActiveFilter({ ...EMPTY_FILTER, flag: ['held'] })).toBe(true)
    expect(hasActiveFilter({ ...EMPTY_FILTER, group: true, sort: { key: 'item', direction: 'desc' } })).toBe(false)
  })
})
