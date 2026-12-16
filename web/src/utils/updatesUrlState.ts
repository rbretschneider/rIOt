import type { UpdatePackageState } from '../types/models'

// PATCH-DASH-001 (ADD AD-012): the filters of the updates page live in the URL, so reload, back
// and a shared link give the same view. Lists are comma separated. Values this dashboard does not
// know are ignored and reported back, so the page can say so instead of silently showing
// something else.

export const TYPE_VALUES = ['package', 'reboot', 'release', 'extra', 'container', 'agent', 'status'] as const
export type FilterType = (typeof TYPE_VALUES)[number]

export const FLAG_VALUES = ['security', 'reboot_class', 'held'] as const
export type FilterFlag = (typeof FLAG_VALUES)[number]

export const STATE_VALUES: readonly UpdatePackageState[] = ['known', 'cant_tell', 'not_supported']

export const SORT_KEYS = ['server', 'item', 'installed', 'available', 'type', 'source', 'flags'] as const
export type SortKey = (typeof SORT_KEYS)[number]
export type SortDirection = 'asc' | 'desc'

/** Everything the page filters, searches, sorts and groups by. */
export interface UpdatesFilter {
  q: string
  type: FilterType[]
  flag: FilterFlag[]
  /** Device IDs. */
  host: string[]
  state: UpdatePackageState[]
  sort: { key: SortKey; direction: SortDirection }
  group: boolean
}

export const DEFAULT_SORT: UpdatesFilter['sort'] = { key: 'server', direction: 'asc' }

export const EMPTY_FILTER: UpdatesFilter = {
  q: '',
  type: [],
  flag: [],
  host: [],
  state: [],
  sort: DEFAULT_SORT,
  group: false,
}

export interface IgnoredValue {
  param: string
  value: string
}

const MAX_Q = 200
const MAX_HOSTS = 50
const MAX_VALUE = 100

function split(raw: string | null): string[] {
  return (raw ?? '')
    .split(',')
    .map(v => v.trim())
    .filter(Boolean)
}

/** The known values of a list parameter (deduplicated, in URL order); the others go to `ignored`. */
function known<T extends string>(param: string, raw: string | null, allowed: readonly T[], ignored: IgnoredValue[]): T[] {
  const out: T[] = []
  for (const value of split(raw)) {
    const match = allowed.find(a => a === value)
    if (match === undefined) ignored.push({ param, value: value.slice(0, MAX_VALUE) })
    else if (!out.includes(match)) out.push(match)
  }
  return out
}

/**
 * Reads the filters from a query string. Pure: it never throws and never trusts the input; the
 * second result lists every value that was ignored.
 */
export function parseUpdatesState(search: string): { filter: UpdatesFilter; ignored: IgnoredValue[] } {
  const p = new URLSearchParams(search)
  const ignored: IgnoredValue[] = []

  let sort = DEFAULT_SORT
  const rawSort = p.get('sort')
  if (rawSort) {
    const [key, direction = 'asc'] = rawSort.split(':')
    const sortKey = SORT_KEYS.find(k => k === key)
    if (sortKey && (direction === 'asc' || direction === 'desc')) sort = { key: sortKey, direction }
    else ignored.push({ param: 'sort', value: rawSort.slice(0, MAX_VALUE) })
  }

  let group = false
  const rawGroup = p.get('group')
  if (rawGroup) {
    if (rawGroup === 'server') group = true
    else ignored.push({ param: 'group', value: rawGroup.slice(0, MAX_VALUE) })
  }

  const hosts: string[] = []
  for (const value of split(p.get('host'))) {
    if (!hosts.includes(value) && hosts.length < MAX_HOSTS) hosts.push(value.slice(0, MAX_VALUE))
  }

  return {
    filter: {
      q: (p.get('q') ?? '').trim().slice(0, MAX_Q),
      type: known('type', p.get('type'), TYPE_VALUES, ignored),
      flag: known('flag', p.get('flag'), FLAG_VALUES, ignored),
      host: hosts,
      state: known('state', p.get('state'), STATE_VALUES, ignored),
      sort,
      group,
    },
    ignored,
  }
}

/** The query string (without "?") for a filter. Defaults are left out, so the empty filter is "". */
export function serializeUpdatesState(filter: UpdatesFilter): string {
  const p = new URLSearchParams()
  if (filter.q) p.set('q', filter.q)
  if (filter.type.length) p.set('type', filter.type.join(','))
  if (filter.flag.length) p.set('flag', filter.flag.join(','))
  if (filter.host.length) p.set('host', filter.host.join(','))
  if (filter.state.length) p.set('state', filter.state.join(','))
  if (filter.sort.key !== DEFAULT_SORT.key || filter.sort.direction !== DEFAULT_SORT.direction) {
    p.set('sort', `${filter.sort.key}:${filter.sort.direction}`)
  }
  if (filter.group) p.set('group', 'server')
  return p.toString()
}

/** The link to the updates page with this filter already applied. */
export function updatesHref(filter: UpdatesFilter): string {
  const query = serializeUpdatesState(filter)
  return query ? `/updates?${query}` : '/updates'
}

/** True when anything other than the default order is set, so "Clear filters" has something to clear. */
export function hasActiveFilter(filter: UpdatesFilter): boolean {
  return Boolean(filter.q) || filter.type.length > 0 || filter.flag.length > 0 || filter.host.length > 0 || filter.state.length > 0
}

/** The notice text for the ignored values of the URL. */
export function ignoredNotice(ignored: readonly IgnoredValue[]): string {
  const shown = ignored.slice(0, 5).map(i => `${i.param}=${i.value}`)
  const more = ignored.length > shown.length ? ` and ${ignored.length - shown.length} more` : ''
  return `Ignored unknown filter ${ignored.length === 1 ? 'value' : 'values'} in the link: ${shown.join(', ')}${more}.`
}
