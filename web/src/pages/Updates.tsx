import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useTimePreference } from '../contexts/TimePreferenceProvider'
import { useFleetUpdates } from '../hooks/useFleetUpdates'
import { useMinuteTick } from '../hooks/useMinuteTick'
import { UpdateFilters } from '../components/updates/UpdateFilters'
import { UpdatesTable } from '../components/updates/UpdatesTable'
import { Button, EmptyState, ErrorPanel, PageHeader, QueryState, RelativeTime, Skeleton } from '../components/ui'
import {
  NOT_SUPPORTED_FILTER,
  ageInWords,
  arrangeRows,
  dataQuality,
  hostState,
  isUpToDate,
  matchingRows,
  rowsTotal,
  totalText,
  unknownHostIds,
} from '../utils/fleetUpdates'
import {
  hasActiveFilter,
  ignoredNotice,
  parseUpdatesState,
  serializeUpdatesState,
  updatesHref,
  type IgnoredValue,
  type SortKey,
  type UpdatesFilter,
} from '../utils/updatesUrlState'
import type { UpdateHost } from '../types/models'

// PATCH-DASH-001: the fleet updates page. One row per outdated item, one status row for every
// host that cannot say, filters in the URL. Reading only: no action buttons live here yet.

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? '' : 's'}`
}

function UpdatesSkeleton() {
  return (
    <div className="space-y-2">
      {Array.from({ length: 6 }, (_, i) => (
        <Skeleton key={i} className="h-10 w-full" />
      ))}
    </div>
  )
}

function UpdatesContent({
  hosts,
  generatedAt,
  filter,
  ignored,
  refreshFailed,
  onChange,
  onSearch,
}: {
  hosts: UpdateHost[]
  generatedAt: string
  filter: UpdatesFilter
  ignored: IgnoredValue[]
  refreshFailed: boolean
  onChange: (next: UpdatesFilter) => void
  onSearch: (next: UpdatesFilter) => void
}) {
  const { now } = useTimePreference()
  useMinuteTick()

  // A host ID that matches no host is ignored with a notice; it must not empty the table.
  const unknownHosts = unknownHostIds(filter, hosts)
  const notices = [...ignored, ...unknownHosts.map(value => ({ param: 'host', value: value.slice(0, 100) }))]
  const effective = useMemo<UpdatesFilter>(() => ({ ...filter, host: filter.host.filter(id => !unknownHosts.includes(id)) }), [filter, unknownHosts])

  const matched = useMemo(() => matchingRows(hosts, effective), [hosts, effective])
  const rows = useMemo(() => arrangeRows(matched, effective), [matched, effective])
  const total = rowsTotal(matched, effective)
  const quality = dataQuality(hosts)
  const hostRows = effective.type.length > 0 && effective.type.every(t => t === 'status')
  const statusRowCount = matched.filter(r => r.kind === 'status').length
  const filtered = hasActiveFilter(effective)
  // The all-clear needs at least one host that could say, and no failed refresh behind it.
  const everythingCurrent = !filtered && !refreshFailed && quality.known > 0 && quality.cantTell === 0 && hosts.every(h => hostState(h) === 'not_supported' || isUpToDate(h))
  const hiddenCantTell = filtered && effective.type.length > 0 && !effective.type.includes('status') && quality.cantTell > 0

  const toggleSort = (key: SortKey) =>
    onChange({
      ...filter,
      sort: { key, direction: filter.sort.key === key && filter.sort.direction === 'asc' ? 'desc' : 'asc' },
    })

  const oldest = ageInWords(quality.oldestReportAt, now())

  return (
    <div className="min-w-0 space-y-4">
      <UpdateFilters filter={filter} hosts={hosts} onChange={onChange} onSearch={onSearch} />

      {notices.length > 0 && (
        <p role="status" className="rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-sm text-warn-fg" data-testid="updates-ignored-notice">
          {ignoredNotice(notices)}
        </p>
      )}

      {refreshFailed && (
        <p role="status" className="rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-sm text-warn-fg">
          The latest refresh failed. This is the last successful load.
        </p>
      )}

      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <p className="text-sm text-text" aria-live="polite" data-testid="updates-total">
          <span className="text-lg font-semibold">{totalText(total, quality, hostRows)}</span>{' '}
          {hostRows ? (total === 1 ? 'host' : 'hosts') : total === 1 ? 'outdated item' : 'outdated items'}
          {!hostRows && statusRowCount > 0 && (
            <span className="text-text-muted">
              {' '}
              and {plural(statusRowCount, 'host status row')}
            </span>
          )}
        </p>
        <p className="text-xs text-text-muted">
          {plural(rows.length, 'row')}. Data as of{' '}
          <RelativeTime value={generatedAt} pastOnly />.
        </p>
      </div>

      {quality.cantTell > 0 && (
        <p className="text-sm text-warn-fg" data-testid="updates-cant-tell-note">
          {plural(quality.cantTell, 'host')} can&apos;t tell. Numbers include their last known data
          {oldest ? `; the oldest report is ${oldest} old` : ''}.{' '}
          {hiddenCantTell && (
            <Link to={updatesHref({ ...effective, type: ['status'], flag: [], state: ['cant_tell'] })} className="text-link underline underline-offset-2">
              Show those hosts
            </Link>
          )}
        </p>
      )}

      {hosts.length === 0 ? (
        <EmptyState title="No devices yet" description="Updates appear here once a device with the agent is enrolled." />
      ) : rows.length === 0 ? (
        filtered ? (
          <EmptyState title="Nothing matches this filter" description="Change the filters, or clear them to see everything.">
            <Button variant="secondary" className="mt-2" onClick={() => onChange({ ...filter, q: '', type: [], flag: [], host: [], state: [] })}>
              Clear filters
            </Button>
          </EmptyState>
        ) : !refreshFailed && hosts.every(isUpToDate) ? (
          <EmptyState
            title="Everything is up to date"
            description="Every host reports recent package data and nothing is waiting."
          />
        ) : (
          <EmptyState
            title="No outdated items are listed"
            description="The server does not call every host up to date, but it lists nothing that is out of date."
          />
        )
      ) : (
        <>
          {everythingCurrent && matched.every(r => r.kind === 'status') && (
            <p className="text-sm text-success-fg" data-testid="updates-all-current">
              Everything rIOt can check is up to date.
            </p>
          )}
          {!filtered && quality.known === 0 && quality.cantTell === 0 && quality.notSupported > 0 && (
            <p className="text-sm text-text-muted" data-testid="updates-nothing-collected">
              rIOt collects no package data on these systems, so there is nothing to compare.
            </p>
          )}
          <UpdatesTable rows={rows} filter={effective} onSort={toggleSort} label="Outdated items" />
        </>
      )}

      {quality.notSupported > 0 && !hostRows && (
        <p className="text-xs text-text-muted">
          {plural(quality.notSupported, 'host')} not supported (rIOt collects no package data there).{' '}
          <Link to={updatesHref(NOT_SUPPORTED_FILTER)} className="text-link underline underline-offset-2">
            Show them
          </Link>
        </p>
      )}
    </div>
  )
}

export default function Updates() {
  const [searchParams, setSearchParams] = useSearchParams()
  const query = useFleetUpdates()
  const parsed = useMemo(() => parseUpdatesState(searchParams.toString()), [searchParams])

  const write = (next: UpdatesFilter, replace: boolean) => {
    setSearchParams(serializeUpdatesState(next), { replace })
  }

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader title="Updates" description="Everything that is out of date, on every server." />
      <QueryState
        query={query}
        loading={<UpdatesSkeleton />}
        renderError={(error, retry) => <ErrorPanel title="Couldn't load updates" error={error} onRetry={retry} />}
      >
        {data => (
          <UpdatesContent
            hosts={data.hosts}
            generatedAt={data.generated_at}
            filter={parsed.filter}
            ignored={parsed.ignored}
            refreshFailed={query.isError}
            onChange={next => write(next, false)}
            onSearch={next => write(next, true)}
          />
        )}
      </QueryState>
    </div>
  )
}
