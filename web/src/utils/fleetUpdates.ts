import type { FleetUpdatesResponse, UpdateHost, UpdateItem, UpdateItemType, UpdatePackageState, UpdateStateReason } from '../types/models'
import {
  EMPTY_FILTER,
  updatesHref,
  type FilterFlag,
  type FilterType,
  type SortKey,
  type UpdatesFilter,
} from './updatesUrlState'

// PATCH-DASH-001 (ADD AD-009): the one calculation behind the landing tiles and the updates
// table. A tile shows itemTotal(hosts, TILE_FILTERS[tile]) and links to the same filter in the
// URL; the page shows itemTotal(hosts, filterFromUrl) over the same data, so the two cannot
// disagree. Nothing here fetches or renders.

export const NOT_SUPPORTED_TEXT = 'Not supported: rIOt does not collect package updates on this system'

const HOUR_MS = 3_600_000
const DAY_MS = 86_400_000

export const TYPE_LABELS: Record<FilterType, string> = {
  package: 'Package',
  reboot: 'Reboot',
  release: 'OS release',
  extra: 'Extra updater',
  container: 'Container',
  agent: 'rIOt agent',
  status: 'Host status',
}

/** The label of an item type; a type from a newer server is shown as it came. */
export function typeLabel(type: string): string {
  return (TYPE_LABELS as Record<string, string | undefined>)[type] ?? type
}

export const FLAG_LABELS: Record<FilterFlag, string> = {
  security: 'Security',
  reboot_class: 'Kernel / GPU',
  held: 'Held',
}

export const STATE_LABELS: Record<UpdatePackageState, string> = {
  known: 'Known',
  cant_tell: "Can't tell",
  not_supported: 'Not supported',
}

/**
 * The package state of a host. Only the three known values count; anything else (a newer
 * server, bad data) is "can't tell", so an unrecognised host is never shown as up to date.
 */
export function hostState(host: UpdateHost): UpdatePackageState {
  return host.package_state === 'known' || host.package_state === 'not_supported' ? host.package_state : 'cant_tell'
}

const count = (value: unknown): number => (typeof value === 'number' && Number.isFinite(value) ? value : 0)

function normalizeItem(item: UpdateItem): UpdateItem {
  return { ...item, count: count(item.count), security_count: count(item.security_count) }
}

function normalizeHost(host: UpdateHost): UpdateHost {
  const itemsMissing = !Array.isArray(host.items)
  const reasons = Array.isArray(host.reasons) ? host.reasons : []
  const base = {
    ...host,
    reasons,
    items: itemsMissing ? [] : host.items.map(normalizeItem),
    containers_unchecked: count(host.containers_unchecked),
  }
  // A host whose item list is missing has not said it is up to date: it cannot tell.
  if (itemsMissing && hostState(host) === 'known') {
    return { ...base, package_state: 'cant_tell', reasons: reasons.length > 0 ? reasons : ['no_data'], up_to_date: false }
  }
  return base
}

/**
 * Read once, where the answer enters the client (useFleetUpdates): a missing list is an empty list,
 * a missing count is 0, and a Known host without its items is Can't tell. Everything after this
 * can rely on the shape, and nothing can print NaN or blank the page. An answer that is no object
 * at all is an error, not an empty fleet.
 */
export function normalizeFleetUpdates(data: FleetUpdatesResponse): FleetUpdatesResponse {
  if (data === null || typeof data !== 'object') throw new Error('The server sent no update data')
  const hosts = Array.isArray(data.hosts) ? data.hosts : []
  return { ...data, hosts: hosts.filter(h => h !== null && typeof h === 'object').map(normalizeHost) }
}

/** What an item contributes to a total when the security flag filter is not what matched it. */
function itemCount(item: UpdateItem): number {
  return Math.max(0, item.count)
}

export interface ItemFlags {
  security: boolean
  /** The agent did not say whether the package is a security update. */
  securityUnknown: boolean
  rebootClass: boolean
  held: boolean
}

export function itemFlags(item: UpdateItem): ItemFlags {
  return {
    security: item.security === 'yes',
    securityUnknown: item.type === 'package' && !item.summary && item.security === 'unknown',
    rebootClass: item.class === 'kernel' || item.class === 'gpu_driver',
    held: item.held,
  }
}

export interface ItemRow {
  kind: 'item'
  key: string
  host: UpdateHost
  item: UpdateItem
}

/** One row per host that is Can't tell or Not supported. Made here from state and reasons. */
export interface StatusRow {
  kind: 'status'
  key: string
  host: UpdateHost
}

export interface GroupRow {
  kind: 'group'
  key: string
  host: UpdateHost
  /** Items of this host in the current view. */
  total: number
}

export type UpdateRow = ItemRow | StatusRow
export type TableRow = UpdateRow | GroupRow

function lower(text: string | undefined): string {
  return (text ?? '').toLowerCase()
}

function hostMatches(host: UpdateHost, filter: UpdatesFilter): boolean {
  if (filter.host.length > 0 && !filter.host.includes(host.device_id)) return false
  if (filter.state.length > 0 && !filter.state.includes(hostState(host))) return false
  return true
}

function matchesFlag(item: UpdateItem, flag: FilterFlag): boolean {
  const flags = itemFlags(item)
  return flag === 'security' ? flags.security : flag === 'reboot_class' ? flags.rebootClass : flags.held
}

function itemMatches(host: UpdateHost, item: UpdateItem, filter: UpdatesFilter): boolean {
  if (filter.type.length > 0 && !filter.type.some(t => t === item.type)) return false
  if (filter.flag.length > 0 && !filter.flag.some(f => matchesFlag(item, f))) return false
  const q = lower(filter.q)
  if (q) {
    const haystack = [host.hostname, item.name, item.installed, item.available, item.source, typeLabel(item.type), item.family?.label]
      .map(lower)
      .join('\n')
    if (!haystack.includes(q)) return false
  }
  return true
}

function statusMatches(host: UpdateHost, filter: UpdatesFilter): boolean {
  if (hostState(host) === 'known') return false
  if (filter.type.length > 0 && !filter.type.includes('status')) return false
  if (filter.flag.length > 0) return false
  const q = lower(filter.q)
  return !q || [host.hostname, host.os_name].map(lower).join('\n').includes(q)
}

/** The rows that match a filter: outdated items, plus one status row for every host that cannot say. */
export function matchingRows(hosts: readonly UpdateHost[], filter: UpdatesFilter): UpdateRow[] {
  const rows: UpdateRow[] = []
  const seen = new Set<string>()
  for (const host of hosts) {
    if (!hostMatches(host, filter)) continue
    if (statusMatches(host, filter)) rows.push({ kind: 'status', key: `status:${host.device_id}`, host })
    if (filter.type.length > 0 && filter.type.every(t => t === 'status')) continue
    for (const item of host.items) {
      if (!itemMatches(host, item, filter)) continue
      // The server promises unique IDs per host; a repeated one must not collide as a React key.
      let key = `${host.device_id}:${item.id}`
      for (let n = 2; seen.has(key); n++) key = `${host.device_id}:${item.id}#${n}`
      seen.add(key)
      rows.push({ kind: 'item', key, host, item })
    }
  }
  return rows
}

/** How much one row adds to the total of a filter (ADD AD-009, "Counting"). */
export function rowWeight(row: UpdateRow, filter: UpdatesFilter): number {
  if (row.kind === 'status') return filter.type.includes('status') ? 1 : 0
  const { item } = row
  // A row that the security flag matched counts its security part; the other flags count the item.
  if (filter.flag.includes('security') && matchesFlag(item, 'security')) return Math.max(0, item.security_count)
  return itemCount(item)
}

/**
 * The number a filter stands for: outdated items, or hosts when the filter asks for host status
 * rows. The landing tiles and the updates page both call this.
 */
export function itemTotal(hosts: readonly UpdateHost[], filter: UpdatesFilter): number {
  return matchingRows(hosts, filter).reduce((sum, row) => sum + rowWeight(row, filter), 0)
}

/** Total of one host's rows inside an already built row list. */
export function rowsTotal(rows: readonly UpdateRow[], filter: UpdatesFilter): number {
  return rows.reduce((sum, row) => sum + rowWeight(row, filter), 0)
}

// ── Tiles ────────────────────────────────────────────────────────────────────

export type TileKey = 'security' | 'packages' | 'reboots' | 'containers' | 'cant_tell'

const withFilter = (patch: Partial<UpdatesFilter>): UpdatesFilter => ({ ...EMPTY_FILTER, ...patch })

/** The filter each landing tile stands for; the tile links to the same filter in the URL. */
export const TILE_FILTERS: Record<TileKey, UpdatesFilter> = {
  security: withFilter({ type: ['package'], flag: ['security'] }),
  packages: withFilter({ type: ['package'] }),
  reboots: withFilter({ type: ['reboot'] }),
  containers: withFilter({ type: ['container'] }),
  cant_tell: withFilter({ type: ['status'], state: ['cant_tell'] }),
}

export const NOT_SUPPORTED_FILTER: UpdatesFilter = withFilter({ type: ['status'], state: ['not_supported'] })

export interface DataQuality {
  /** Hosts whose state is Known: the only ones that make a zero mean "nothing is out of date". */
  known: number
  /** Hosts whose state is Can't tell. */
  cantTell: number
  notSupported: number
  /** Time of the oldest stored report among Can't tell hosts that have one, or null. */
  oldestReportAt: string | null
  /** Can't tell hosts with no stored report at all. */
  withoutReport: number
  containersUnchecked: number
}

export function dataQuality(hosts: readonly UpdateHost[]): DataQuality {
  let known = 0
  let cantTell = 0
  let notSupported = 0
  let withoutReport = 0
  let oldest: { at: string; ms: number } | null = null
  let containersUnchecked = 0
  for (const host of hosts) {
    containersUnchecked += Math.max(0, count(host.containers_unchecked))
    const state = hostState(host)
    if (state === 'known') known++
    if (state === 'not_supported') notSupported++
    if (state !== 'cant_tell') continue
    cantTell++
    const ms = host.updates_at ? Date.parse(host.updates_at) : NaN
    if (Number.isNaN(ms)) {
      withoutReport++
    } else if (oldest === null || ms < oldest.ms) {
      oldest = { at: host.updates_at!, ms }
    }
  }
  return { known, cantTell, notSupported, oldestReportAt: oldest?.at ?? null, withoutReport, containersUnchecked }
}

/**
 * A total as text. A zero that a host with old or missing data could be hiding reads "0 known"
 * (FR-006); the status-row totals count hosts, which are always known, so they stay plain.
 */
export function totalText(value: number, quality: DataQuality, countsHosts = false): string {
  return value === 0 && !countsHosts && quality.cantTell > 0 ? '0 known' : String(value)
}

export interface TileModel {
  key: TileKey
  label: string
  value: number
  href: string
  filter: UpdatesFilter
}

const TILE_LABELS: Record<TileKey, string> = {
  security: 'Security updates',
  packages: 'Package updates',
  reboots: 'Reboots needed',
  containers: 'Containers outdated',
  cant_tell: "Can't tell",
}

export const TILE_ORDER: readonly TileKey[] = ['security', 'packages', 'reboots', 'containers', 'cant_tell']

export function computeTiles(hosts: readonly UpdateHost[]): TileModel[] {
  return TILE_ORDER.map(key => ({
    key,
    label: TILE_LABELS[key],
    value: itemTotal(hosts, TILE_FILTERS[key]),
    href: updatesHref(TILE_FILTERS[key]),
    filter: TILE_FILTERS[key],
  }))
}

/** Every outdated item of every host (FR-013): release upgrades, extra updaters and agents included. */
export function allItemsTotal(hosts: readonly UpdateHost[]): number {
  return itemTotal(hosts, EMPTY_FILTER)
}

// ── Plain words ──────────────────────────────────────────────────────────────

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? '' : 's'}`
}

/**
 * "5 minutes", "3 hours", "12 days": an age in plain words, or null when the time is missing,
 * unreadable or lies in the future (a clock error is never shown as an age).
 */
export function ageInWords(at: string | null | undefined, nowMs: number): string | null {
  const ms = at ? Date.parse(at) : NaN
  if (Number.isNaN(ms)) return null
  const diff = nowMs - ms
  if (diff < 0) return null
  if (diff < 60_000) return 'less than a minute'
  if (diff < HOUR_MS) return plural(Math.floor(diff / 60_000), 'minute')
  if (diff < DAY_MS) return plural(Math.floor(diff / HOUR_MS), 'hour')
  return plural(Math.floor(diff / DAY_MS), 'day')
}

/** One sentence per reason (FR-008). `ageNow` is the injected clock. */
export function reasonText(reason: UpdateStateReason | string, host: UpdateHost, ageNow: number): string {
  switch (reason) {
    case 'no_data':
      return 'No update data'
    case 'report_old': {
      const age = ageInWords(host.updates_at, ageNow)
      return age ? `Last report ${age} ago` : 'Last report is old'
    }
    case 'lists_stale':
      return 'Package lists out of date'
    case 'lists_unknown':
      return 'Package list freshness not reported'
    case 'list_age_old': {
      const age = ageInWords(host.lists_refreshed_at, ageNow)
      return age ? `Package lists last refreshed ${age} ago` : 'Package lists last refreshed long ago'
    }
    case 'list_age_future':
      return 'Package list time is ahead of the clock'
    case 'list_age_unknown':
      return 'Package list age not reported'
    case 'check_failed':
      return 'Package check failed'
    default:
      return 'Package data could not be confirmed'
  }
}

/** All sentences for a Can't tell host, or the Not supported sentence. Empty for a Known host. */
export function statusSentences(host: UpdateHost, ageNow: number): string[] {
  const state = hostState(host)
  if (state === 'not_supported') return [NOT_SUPPORTED_TEXT]
  if (state === 'known') return []
  // A server that says "can't tell" without a reason this dashboard knows still gets a sentence.
  if (host.reasons.length === 0) return ['Package data could not be confirmed']
  return host.reasons.map(r => reasonText(r, host, ageNow))
}

export function isReportOld(host: UpdateHost): boolean {
  return host.reasons.includes('report_old') || host.reasons.includes('no_data')
}

export function isListAgeOld(host: UpdateHost): boolean {
  return host.reasons.includes('list_age_old') || host.reasons.includes('list_age_future') || host.reasons.includes('lists_stale')
}

/** Known, and no item listed at all, as on the server. Only this may read as "Up to date" (FR-006). */
export function isUpToDate(host: UpdateHost): boolean {
  return hostState(host) === 'known' && host.up_to_date && host.items.length === 0
}

/** Items of a host that count, summed by type. */
export function countsByType(host: UpdateHost): Record<UpdateItemType, number> {
  const out: Record<UpdateItemType, number> = { package: 0, reboot: 0, release: 0, extra: 0, container: 0, agent: 0 }
  for (const item of host.items) {
    if (item.type in out) out[item.type] += itemCount(item)
  }
  return out
}

const TYPE_PHRASES: Record<Exclude<UpdateItemType, 'package'>, [string, string]> = {
  reboot: ['reboot needed', 'reboot needed'],
  release: ['OS release upgrade', 'OS release upgrades'],
  extra: ['extra updater waiting', 'extra updaters waiting'],
  container: ['container image outdated', 'container images outdated'],
  agent: ['rIOt agent update', 'rIOt agent updates'],
}

/** Package counts of a host, for the tables: total packages and the security part. */
export function packageTotals(host: UpdateHost): { packages: number; security: number } {
  let packages = 0
  let security = 0
  for (const item of host.items) {
    if (item.type !== 'package') continue
    packages += itemCount(item)
    security += Math.max(0, item.security_count)
  }
  return { packages, security }
}

/**
 * One calm line for what is out of date on a host: "3 package updates (1 security), reboot
 * needed". A Known host that has only an agent or container item reads "1 rIOt agent update", not
 * "0 updates"; a Can't tell host reads "N known" or "0 known" because the number is a floor.
 */
export function hostSummary(host: UpdateHost): string {
  const state = hostState(host)
  if (state === 'not_supported') return NOT_SUPPORTED_TEXT
  const { packages, security } = packageTotals(host)
  const counts = countsByType(host)
  const parts: string[] = []
  if (packages > 0) parts.push(`${plural(packages, 'package update')}${security > 0 ? ` (${security} security)` : ''}`)
  for (const type of ['reboot', 'release', 'extra', 'container', 'agent'] as const) {
    const n = counts[type]
    if (n > 0) parts.push(`${n} ${TYPE_PHRASES[type][n === 1 ? 0 : 1]}`)
  }
  if (state === 'cant_tell') return parts.length ? `Last known: ${parts.join(', ')}` : '0 known'
  if (isUpToDate(host)) return 'Up to date'
  return parts.length ? parts.join(', ') : 'Not confirmed up to date'
}

// ── Sorting and grouping ─────────────────────────────────────────────────────

const TYPE_ORDER: Record<UpdateItemType, number> = { package: 0, reboot: 1, release: 2, extra: 3, container: 4, agent: 5 }

function typeRank(type: string): number {
  return (TYPE_ORDER as Record<string, number | undefined>)[type] ?? Object.keys(TYPE_ORDER).length
}

function flagScore(item: UpdateItem): number {
  const f = itemFlags(item)
  return (f.security ? 4 : 0) + (f.rebootClass ? 2 : 0) + (f.held ? 1 : 0)
}

const collator = new Intl.Collator('en', { numeric: true, sensitivity: 'base' })

function compareText(a: string | undefined, b: string | undefined): number {
  return collator.compare(a ?? '', b ?? '')
}

function compareBy(key: SortKey, a: ItemRow, b: ItemRow): number {
  switch (key) {
    case 'server':
      return compareText(a.host.hostname, b.host.hostname)
    case 'item':
      return compareText(a.item.name, b.item.name)
    case 'installed':
      return compareText(a.item.installed, b.item.installed)
    case 'available':
      return compareText(a.item.available, b.item.available)
    case 'type':
      return typeRank(a.item.type) - typeRank(b.item.type)
    case 'source':
      return compareText(a.item.source, b.item.source)
    case 'flags':
      return flagScore(a.item) - flagScore(b.item)
  }
}

function compareItemRows(filter: UpdatesFilter, a: ItemRow, b: ItemRow): number {
  const sign = filter.sort.direction === 'asc' ? 1 : -1
  const primary = compareBy(filter.sort.key, a, b) * sign
  if (primary !== 0) return primary
  // Ties are broken the same way every time, so a reload never reshuffles rows.
  return compareText(a.host.hostname, b.host.hostname) || compareText(a.item.name, b.item.name) || compareText(a.item.id, b.item.id)
}

function byHostname(a: UpdateRow, b: UpdateRow): number {
  return compareText(a.host.hostname, b.host.hostname) || compareText(a.host.device_id, b.host.device_id)
}

/**
 * Sorts the rows, and with `filter.group` inserts one header row per host. Status rows come
 * first (flat) or directly under their host header, so a host that cannot say is never buried.
 */
export function arrangeRows(rows: readonly UpdateRow[], filter: UpdatesFilter): TableRow[] {
  const statuses = rows.filter((r): r is StatusRow => r.kind === 'status').sort(byHostname)
  const items = rows.filter((r): r is ItemRow => r.kind === 'item')
  if (!filter.group) {
    return [...statuses, ...[...items].sort((a, b) => compareItemRows(filter, a, b))]
  }
  const byHost = new Map<string, { host: UpdateHost; status?: StatusRow; items: ItemRow[] }>()
  for (const row of [...statuses, ...items]) {
    let group = byHost.get(row.host.device_id)
    if (!group) {
      group = { host: row.host, items: [] }
      byHost.set(row.host.device_id, group)
    }
    if (row.kind === 'status') group.status = row
    else group.items.push(row)
  }
  const sign = filter.sort.key === 'server' && filter.sort.direction === 'desc' ? -1 : 1
  const groups = [...byHost.values()].sort((a, b) => sign * (compareText(a.host.hostname, b.host.hostname) || compareText(a.host.device_id, b.host.device_id)))
  const out: TableRow[] = []
  for (const group of groups) {
    const members: UpdateRow[] = [...(group.status ? [group.status] : []), ...group.items]
    out.push({ kind: 'group', key: `group:${group.host.device_id}`, host: group.host, total: rowsTotal(members, filter) })
    if (group.status) out.push(group.status)
    out.push(...[...group.items].sort((a, b) => compareItemRows(filter, a, b)))
  }
  return out
}

/** Device IDs in a filter that match no host of the data (shown as a notice, then ignored). */
export function unknownHostIds(filter: UpdatesFilter, hosts: readonly UpdateHost[]): string[] {
  return filter.host.filter(id => !hosts.some(h => h.device_id === id))
}
