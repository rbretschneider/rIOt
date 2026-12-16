import { describe, expect, it } from 'vitest'
import * as demoClient from './demo-client'
import * as demoData from './demo-data'
import { dataQuality, hostState, isUpToDate, itemTotal, statusSentences, TILE_FILTERS } from '../utils/fleetUpdates'
import { EMPTY_FILTER } from '../utils/updatesUrlState'

// Imports the demo modules next to the real calculation (as demo-parity.test.ts does), which is why
// this lives in a test file and nowhere in the production graph.

const NOW = Date.now()

describe('[PATCH-DASH-001 AC-059] the demo shows every host state', () => {
  const answer = () => demoData.getFleetUpdates()!

  it('has a Known host that is up to date, a Known host with items, a Can\'t tell host and a Not supported host', () => {
    const hosts = answer().hosts
    expect(hosts.some(h => hostState(h) === 'known' && isUpToDate(h))).toBe(true)
    expect(hosts.some(h => hostState(h) === 'known' && !isUpToDate(h) && h.items.length > 1)).toBe(true)
    expect(hosts.some(h => hostState(h) === 'cant_tell')).toBe(true)
    expect(hosts.some(h => hostState(h) === 'not_supported')).toBe(true)
  })

  it('has a Known host with only an agent item, which is not up to date', () => {
    const agentOnly = answer().hosts.find(h => h.items.length === 1 && h.items[0].type === 'agent')
    expect(agentOnly).toBeDefined()
    expect(hostState(agentOnly!)).toBe('known')
    expect(isUpToDate(agentOnly!)).toBe(false)
  })

  it('shows every item type, every flag and every reason', () => {
    const hosts = answer().hosts
    const types = new Set(hosts.flatMap(h => h.items.map(i => i.type)))
    expect([...types].sort()).toEqual(['agent', 'container', 'extra', 'package', 'reboot', 'release'])
    const items = hosts.flatMap(h => h.items)
    expect(items.some(i => i.security === 'yes' && !i.summary)).toBe(true)
    expect(items.some(i => i.held)).toBe(true)
    expect(items.some(i => i.class === 'kernel')).toBe(true)
    expect(items.some(i => i.lists_out_of_date)).toBe(true)
    expect(items.some(i => i.summary && i.security_count > 0)).toBe(true)
    const reasons = new Set(hosts.flatMap(h => h.reasons))
    expect([...reasons].sort()).toEqual(['check_failed', 'list_age_old', 'list_age_unknown', 'lists_stale', 'no_data', 'report_old'])
  })

  it('gives every Can\'t tell and Not supported host a sentence', () => {
    for (const host of answer().hosts.filter(h => hostState(h) !== 'known')) {
      expect(statusSentences(host, NOW).length, host.hostname).toBeGreaterThan(0)
    }
  })

  it('uses only the invented demo host names, with the same IDs as the demo devices', () => {
    const devices = new Map(demoData.getDevices().map(d => [d.id, d.hostname]))
    for (const host of answer().hosts) {
      expect(devices.get(host.device_id), host.hostname).toBe(host.hostname)
    }
  })

  it('has numbers on the tiles that are not all zero', () => {
    const hosts = answer().hosts
    expect(itemTotal(hosts, TILE_FILTERS.security)).toBeGreaterThan(0)
    expect(itemTotal(hosts, TILE_FILTERS.containers)).toBeGreaterThan(0)
    expect(itemTotal(hosts, EMPTY_FILTER)).toBeGreaterThan(0)
    expect(dataQuality(hosts).cantTell).toBeGreaterThan(0)
  })

  it('answers for one device, and 404s for an unknown one', async () => {
    const id = answer().hosts[0].device_id
    const one = await demoClient.api.getFleetUpdates(id)
    expect(one.hosts.map(h => h.device_id)).toEqual([id])
    await expect(demoClient.api.getFleetUpdates('nope')).rejects.toMatchObject({ status: 404 })
  })

  it('keeps ages relative to now, so the demo never goes stale', () => {
    const fresh = answer().hosts.find(h => h.package_state === 'known')!
    expect(Date.now() - Date.parse(fresh.updates_at!)).toBeLessThan(60 * 60 * 1000)
  })
})
