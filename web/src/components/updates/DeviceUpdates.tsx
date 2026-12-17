import { useMemo, useState } from 'react'
import { useFleetUpdates } from '../../hooks/useFleetUpdates'
import { Button, ErrorPanel, QueryState, Skeleton } from '../ui'
import { HostStateDetails } from './HostState'
import { UpdateActions } from './UpdateActions'
import { UpdateFilters } from './UpdateFilters'
import { UpdatesTable } from './UpdatesTable'
import { arrangeRows, hostState, isUpToDate, matchingRows, rowsTotal } from '../../utils/fleetUpdates'
import { EMPTY_FILTER, hasActiveFilter, type SortKey, type UpdatesFilter } from '../../utils/updatesUrlState'
import type { UpdateHost } from '../../types/models'

// PATCH-DASH-001 (FR-024): the updates table of one device, on the device page. It shows the
// host's state and both ages even when nothing is pending. Held packages, the hold-enforcement
// warning and the extra-updater list stay with the page that owns them.

function HostTable({ host, refreshFailed }: { host: UpdateHost; refreshFailed: boolean }) {
  const [filter, setFilter] = useState<UpdatesFilter>(EMPTY_FILTER)
  // The state above says why a host cannot tell; a second status row here would only repeat it.
  const matched = useMemo(() => matchingRows([host], filter).filter(r => r.kind === 'item'), [host, filter])
  const rows = useMemo(() => arrangeRows(matched, filter), [matched, filter])
  const total = rowsTotal(matched, filter)
  const toggleSort = (key: SortKey) =>
    setFilter(f => ({ ...f, sort: { key, direction: f.sort.key === key && f.sort.direction === 'asc' ? 'desc' : 'asc' } }))

  return (
    <div className="space-y-3">
      {refreshFailed && (
        <p role="status" className="rounded-md border border-warn/40 bg-warn/10 px-3 py-2 text-sm text-warn-fg">
          The latest refresh failed. This is the last successful load, so its state may be out of date.
        </p>
      )}
      <HostStateDetails host={host} />
      <UpdateActions host={host} />
      {hostState(host) !== 'not_supported' && (
        <>
          <UpdateFilters filter={filter} hosts={[host]} onChange={setFilter} onSearch={setFilter} compact />
          <p className="text-sm text-text" aria-live="polite" data-testid="device-updates-total">
            <span className="font-semibold">{total}</span> {total === 1 ? 'outdated item' : 'outdated items'}
          </p>
          {rows.length === 0 ? (
            <div className="rounded-md border border-border px-4 py-6 text-center text-sm text-text-muted" data-testid="device-updates-empty">
              {hasActiveFilter(filter) ? (
                <>
                  <p>Nothing matches this filter.</p>
                  <Button variant="secondary" size="sm" className="mt-2" onClick={() => setFilter({ ...filter, q: '', type: [], flag: [] })}>
                    Clear filters
                  </Button>
                </>
              ) : isUpToDate(host) && !refreshFailed ? (
                <p>Everything is up to date on this host.</p>
              ) : (
                <p>No outdated items are known. The state above says why.</p>
              )}
            </div>
          ) : (
            <UpdatesTable rows={rows} filter={filter} onSort={toggleSort} showServer={false} label="Outdated items on this device" />
          )}
        </>
      )}
    </div>
  )
}

export function DeviceUpdates({ deviceId, wsConnected = false }: { deviceId: string; wsConnected?: boolean }) {
  const query = useFleetUpdates({ deviceId, wsConnected })
  return (
    <QueryState
      query={query}
      loading={<Skeleton lines={3} />}
      renderError={(error, retry) => <ErrorPanel title="Couldn't load updates for this device" error={error} onRetry={retry} />}
    >
      {data =>
        data.hosts[0] ? (
          <HostTable host={data.hosts[0]} refreshFailed={query.isError} />
        ) : (
          <p className="text-sm text-text-muted">The server returned no update entry for this device.</p>
        )
      }
    </QueryState>
  )
}
