import { describe, expect, it } from 'vitest'
import { dataQuality, hostState, isUpToDate, itemTotal, normalizeFleetUpdates } from './fleetUpdates'
import { EMPTY_FILTER, ignoredNotice, parseUpdatesState } from './updatesUrlState'
import { answer, host, pkg, upToDateHost } from '../test/fleetUpdatesFixtures'
import type { FleetUpdatesResponse } from '../types/models'

const dirty = (value: unknown) => value as FleetUpdatesResponse

describe('[PATCH-DASH-001 FR-006 Q-06 Q-07] the answer is read once, at the door', () => {
  it('reads null or missing hosts as no hosts', () => {
    expect(normalizeFleetUpdates(dirty({ generated_at: 'x', hosts: null })).hosts).toEqual([])
    expect(normalizeFleetUpdates(dirty({ generated_at: 'x' })).hosts).toEqual([])
  })

  it('reads missing counts as 0, so no total is NaN', () => {
    const broken = { ...pkg('curl'), count: undefined, security_count: null }
    const out = normalizeFleetUpdates(answer(host('a', { items: [broken as never], containers_unchecked: undefined as never })))
    expect(out.hosts[0].items[0].count).toBe(0)
    expect(out.hosts[0].items[0].security_count).toBe(0)
    expect(out.hosts[0].containers_unchecked).toBe(0)
    expect(itemTotal(out.hosts, EMPTY_FILTER)).toBe(0)
    expect(dataQuality(out.hosts).containersUnchecked).toBe(0)
  })

  it('reads null reasons as empty', () => {
    const out = normalizeFleetUpdates(answer(host('a', { reasons: null as never })))
    expect(out.hosts[0].reasons).toEqual([])
  })

  it('does not let a Known host with missing items read as up to date', () => {
    const out = normalizeFleetUpdates(answer(host('a', { items: null as never })))
    expect(hostState(out.hosts[0])).toBe('cant_tell')
    expect(isUpToDate(out.hosts[0])).toBe(false)
    expect(out.hosts[0].reasons).toEqual(['no_data'])
  })

  it('leaves a well-formed answer as it was', () => {
    const good = answer(upToDateHost('clean'))
    expect(normalizeFleetUpdates(good)).toEqual(good)
  })
})

describe('[PATCH-DASH-001 FR-017 Q-04] repeated keys and cut values are named', () => {
  it('names a repeated key and the value that was ignored', () => {
    const { filter, ignored } = parseUpdatesState('type=reboot&type=package')
    expect(filter.type).toEqual(['reboot'])
    expect(ignored).toEqual([{ param: 'type', value: 'package', reason: 'repeated' }])
    expect(ignoredNotice(ignored)).toContain('repeated key')
  })

  it('names a search text that was cut at 200 characters, and keeps the first 200', () => {
    const { filter, ignored } = parseUpdatesState(`q=${'a'.repeat(250)}`)
    expect(filter.q).toHaveLength(200)
    expect(ignored).toEqual([{ param: 'q', value: 'longer than 200 characters', reason: 'cut' }])
    expect(ignoredNotice(ignored)).toContain('Cut a value')
  })

  it('names a host list cut at 50', () => {
    const hosts = Array.from({ length: 60 }, (_, i) => `h${i}`).join(',')
    const { filter, ignored } = parseUpdatesState(`host=${hosts}`)
    expect(filter.host).toHaveLength(50)
    expect(ignored).toHaveLength(1)
  })

  it('says nothing for a clean link', () => {
    expect(parseUpdatesState('type=reboot&q=curl').ignored).toEqual([])
  })
})
