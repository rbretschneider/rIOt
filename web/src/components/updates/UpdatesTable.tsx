import { useMemo, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import DataTable, { type Column } from '../docker/DataTable'
import { HostStateBadge, HostStatusText } from './HostState'
import { hostState, hostSummary, itemFlags, typeLabel, type TableRow } from '../../utils/fleetUpdates'
import { containerPath } from '../../utils/dockerUrlState'
import type { SortKey, UpdatesFilter } from '../../utils/updatesUrlState'
import type { UpdateHost, UpdateItem } from '../../types/models'

// PATCH-DASH-001 (ADD AD-012): the one table of outdated items, for /updates and for a device
// page. It draws only the rows in view (DataTable windows its rows), so a fleet with thousands
// of rows never puts thousands of rows into the document. Every string from the server is a
// React text node; nothing here builds HTML.

const NOT_REPORTED = 'Not reported'

function NotReported() {
  return <span className="italic text-text-muted">{NOT_REPORTED}</span>
}

/** Value of a package column: "Not reported" when a real package row has none, a dash elsewhere. */
function versionCell(item: UpdateItem, value: string | undefined): ReactNode {
  if (value) return <span className="font-mono text-xs">{value}</span>
  if (item.type === 'package' && !item.summary) return <NotReported />
  return (
    <span className="text-text-muted" aria-label="none">
      {'—'}
    </span>
  )
}

function ItemName({ host, item }: { host: UpdateHost; item: UpdateItem }) {
  if (item.summary) return <span className="italic text-text" title={item.name}>{item.name}</span>
  if (item.type === 'container') {
    return (
      <Link to={containerPath(host.device_id, item.name)} className="text-link underline underline-offset-2" title={`Open container ${item.name}`}>
        {item.name}
      </Link>
    )
  }
  if (item.type === 'agent') {
    return (
      <Link to={`/devices/${encodeURIComponent(host.device_id)}`} className="text-link underline underline-offset-2" title="Open the device page, where the agent is updated">
        {item.name}
      </Link>
    )
  }
  return <span className={item.type === 'package' ? 'font-mono text-xs' : undefined}>{item.name}</span>
}

function Chip({ children, title, className }: { children: ReactNode; title?: string; className: string }) {
  return (
    <span className={`mr-1.5 inline-block rounded px-1.5 py-0.5 text-[11px] font-medium ${className}`} title={title}>
      {children}
    </span>
  )
}

/** Flags as words, so no state depends on colour alone. */
function FlagsCell({ item }: { item: UpdateItem }) {
  const flags = itemFlags(item)
  return (
    <span>
      {flags.security && <Chip className="bg-danger-hover/20 text-danger-fg">Security</Chip>}
      {flags.securityUnknown && (
        <Chip className="bg-text-muted/20 text-text-muted" title="The agent did not say whether this is a security update">
          Security not reported
        </Chip>
      )}
      {item.class === 'kernel' && <Chip className="bg-warn/20 text-warn-fg" title="Kernel package">Kernel</Chip>}
      {item.class === 'gpu_driver' && <Chip className="bg-info/20 text-info-fg" title="GPU driver package">GPU driver</Chip>}
      {item.held && <Chip className="bg-text-muted/20 text-text" title="Held on this host">Held</Chip>}
      {item.family && !item.family.kernel && <Chip className="bg-text-muted/20 text-text-muted" title="Upgraded together with the rest of its family">{item.family.label}</Chip>}
      {item.family?.kernel && <Chip className="bg-warn/20 text-warn-fg" title="Kernel family">{item.family.label}</Chip>}
      {item.lists_out_of_date && (
        <Chip className="bg-warn/20 text-warn-fg" title="Read from package lists that are out of date">
          Lists out of date
        </Chip>
      )}
    </span>
  )
}

function GroupHeader({ host, total, showHostLink }: { host: UpdateHost; total: number; showHostLink: boolean }) {
  return (
    <span className="flex min-w-0 items-center gap-3 font-medium text-text">
      {showHostLink ? (
        <Link to={`/devices/${encodeURIComponent(host.device_id)}`} className="text-link underline underline-offset-2">
          {host.hostname}
        </Link>
      ) : (
        <span>{host.hostname}</span>
      )}
      <HostStateBadge host={host} />
      <span className="min-w-0 truncate text-xs font-normal text-text-muted" title={hostSummary(host)}>
        {hostSummary(host)}
      </span>
      <span className="ml-auto shrink-0 text-xs font-normal text-text-muted">{total === 1 ? '1 item' : `${total} items`}</span>
    </span>
  )
}

function StatusLine({ host, showHostName }: { host: UpdateHost; showHostName: boolean }) {
  const state = hostState(host)
  return (
    <span className="flex min-w-0 items-center gap-3">
      <HostStateBadge host={host} />
      {showHostName && (
        <Link to={`/devices/${encodeURIComponent(host.device_id)}`} className="font-medium text-link underline underline-offset-2">
          {host.hostname}
        </Link>
      )}
      <span className={`min-w-0 truncate ${state === 'cant_tell' ? 'text-warn-fg' : 'text-text-muted'}`}>
        <HostStatusText host={host} />
      </span>
    </span>
  )
}

export interface UpdatesTableProps {
  rows: TableRow[]
  filter: UpdatesFilter
  /** Called with the column key; the owner toggles direction. */
  onSort: (key: SortKey) => void
  /** False on the device page, where every row is the same host. */
  showServer?: boolean
  label: string
}

export function UpdatesTable({ rows, filter, onSort, showServer = true, label }: UpdatesTableProps) {
  const serverColumn = showServer && !filter.group
  const columns = useMemo<Column<TableRow>[]>(() => {
    const item = (row: TableRow) => (row.kind === 'item' ? row.item : null)
    const base: Column<TableRow>[] = [
      {
        key: 'item',
        title: 'Item',
        width: 230,
        pinned: true,
        render: row => {
          const it = item(row)
          return it ? <ItemName host={row.host} item={it} /> : null
        },
      },
    ]
    if (serverColumn) {
      base.push({
        key: 'server',
        title: 'Server',
        width: 130,
        render: row => (
          <Link to={`/devices/${encodeURIComponent(row.host.device_id)}`} className="text-link underline underline-offset-2">
            {row.host.hostname}
          </Link>
        ),
      })
    }
    base.push(
      { key: 'installed', title: 'Installed', width: 160, render: row => { const it = item(row); return it ? versionCell(it, it.installed) : null } },
      { key: 'available', title: 'Available', width: 160, render: row => { const it = item(row); return it ? versionCell(it, it.available) : null } },
      { key: 'type', title: 'Type', width: 100, render: row => { const it = item(row); return it ? typeLabel(it.type) : null } },
      { key: 'source', title: 'Source', width: 140, render: row => { const it = item(row); return it ? versionCell(it, it.source) : null } },
      { key: 'flags', title: 'Flags', width: 190, grow: true, render: row => { const it = item(row); return it ? <FlagsCell item={it} /> : null } },
    )
    return base
  }, [serverColumn])

  return (
    <DataTable<TableRow>
      ariaLabel={label}
      rows={rows}
      columns={columns}
      rowKey={r => r.key}
      sort={filter.sort}
      onSort={key => onSort(key as SortKey)}
      fullRow={row => {
        if (row.kind === 'group') return <GroupHeader host={row.host} total={row.total} showHostLink />
        if (row.kind === 'status') return <StatusLine host={row.host} showHostName={!filter.group && showServer} />
        return undefined
      }}
    />
  )
}
