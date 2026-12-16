import { Link } from 'react-router-dom'
import { useTimePreference } from '../../contexts/TimePreferenceProvider'
import { useFleetUpdates } from '../../hooks/useFleetUpdates'
import { useMinuteTick } from '../../hooks/useMinuteTick'
import {
  NOT_SUPPORTED_FILTER,
  TILE_ORDER,
  ageInWords,
  allItemsTotal,
  computeTiles,
  dataQuality,
  totalText,
  type DataQuality,
  type TileModel,
} from '../../utils/fleetUpdates'
import { EMPTY_FILTER, updatesHref } from '../../utils/updatesUrlState'
import type { UpdateHost } from '../../types/models'
import { ErrorPanel, QueryState, RelativeTime, Skeleton } from '../ui'

// PATCH-DASH-001 (FR-010 to FR-014): the five update tiles of the landing page. Each number comes
// from itemTotal over the same data the updates page uses, and each tile links to that page with
// the matching filter applied. A tile never shows a success colour for a number that old or
// missing data could be hiding.

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? '' : 's'}`
}

/** Plain words for how much of a tile's number could be missing. Empty when every host could say. */
export function tileCaveat(tile: TileModel, quality: DataQuality, ageNow: number): string[] {
  const lines: string[] = []
  if (tile.key !== 'cant_tell' && quality.cantTell > 0) {
    const oldest = ageInWords(quality.oldestReportAt, ageNow)
    lines.push(`${plural(quality.cantTell, 'host')} with old or unknown data${oldest ? `, oldest report ${oldest} ago` : ''}`)
  }
  if (tile.key === 'containers' && quality.containersUnchecked > 0) {
    lines.push(`${plural(quality.containersUnchecked, 'container')} could not be checked`)
  }
  // The count of hosts that never reported stands once, on the tile that is about those hosts.
  if (tile.key === 'cant_tell' && quality.withoutReport > 0) {
    lines.push(`${plural(quality.withoutReport, 'host')} with no report`)
  }
  return lines
}

function valueClass(tile: TileModel, quality: DataQuality): string {
  if (tile.value > 0) {
    if (tile.key === 'security') return 'text-danger-fg'
    if (tile.key === 'cant_tell') return 'text-warn-fg'
    return 'text-info-fg'
  }
  // Zero reads as good news only when at least one host could say and none is hiding something.
  // Containers that could not be checked hide outdated ones, so they also keep that tile neutral.
  const hiding = quality.cantTell > 0 || (tile.key === 'containers' && quality.containersUnchecked > 0)
  return quality.known > 0 && !hiding ? 'text-success-fg' : 'text-text'
}

function Tile({ tile, quality, ageNow }: { tile: TileModel; quality: DataQuality; ageNow: number }) {
  const caveat = tileCaveat(tile, quality, ageNow)
  return (
    <li className="relative min-w-0 rounded-lg border border-border bg-raised p-4 focus-within:ring-2 focus-within:ring-accent" data-testid={`update-tile-${tile.key}`}>
      <Link to={tile.href} className="block rounded outline-none after:absolute after:inset-0 after:content-['']" data-testid={`update-tile-link-${tile.key}`}>
        <span className="block text-sm text-text-muted">{tile.label}</span>
        <span className={`block text-2xl font-bold ${valueClass(tile, quality)}`}>{totalText(tile.value, quality, tile.key === 'cant_tell')}</span>
      </Link>
      {caveat.map(line => (
        <p key={line} className="mt-1 text-xs text-text-muted">
          {line}
        </p>
      ))}
      {tile.key === 'cant_tell' && quality.notSupported > 0 && (
        <p className="mt-1 text-xs text-text-muted">
          <Link to={updatesHref(NOT_SUPPORTED_FILTER)} className="relative z-10 text-link underline underline-offset-2">
            {quality.notSupported} not supported
          </Link>{' '}
          (no package data on those systems)
        </p>
      )}
    </li>
  )
}

function TilesSkeleton() {
  return (
    <ul className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
      {TILE_ORDER.map(key => (
        <li key={key} className="rounded-lg border border-border bg-raised p-4">
          <Skeleton className="h-4 w-24" />
          <Skeleton className="mt-2 h-7 w-12" />
        </li>
      ))}
    </ul>
  )
}

function TilesBody({ hosts, generatedAt, refreshFailed }: { hosts: UpdateHost[]; generatedAt: string; refreshFailed: boolean }) {
  const { now } = useTimePreference()
  useMinuteTick()
  const ageNow = now()
  const tiles = computeTiles(hosts)
  const quality = dataQuality(hosts)
  const all = allItemsTotal(hosts)
  return (
    <div className="space-y-2">
      <ul className="grid grid-cols-2 gap-4 sm:grid-cols-3 lg:grid-cols-5">
        {tiles.map(tile => (
          <Tile key={tile.key} tile={tile} quality={quality} ageNow={ageNow} />
        ))}
      </ul>
      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-text-muted">
        <Link to={updatesHref(EMPTY_FILTER)} className="text-link underline underline-offset-2" data-testid="update-all-items-link">
          {plural(all, 'outdated item')} across all hosts
        </Link>
        <span className="text-xs">
          Numbers as of <RelativeTime value={generatedAt} pastOnly />
        </span>
      </p>
      {refreshFailed && (
        <p role="status" className="text-xs text-warn-fg">
          The latest refresh failed. These numbers are from the last successful load.
        </p>
      )}
    </div>
  )
}

/** The five tiles and the all-items link. Loading shows placeholders; a failure shows an error, never zeros. */
export function UpdateTiles({ wsConnected = false }: { wsConnected?: boolean }) {
  const query = useFleetUpdates({ wsConnected })
  return (
    <section aria-labelledby="update-tiles-heading" className="min-w-0">
      <h2 id="update-tiles-heading" className="sr-only">
        Updates across the fleet
      </h2>
      <QueryState
        query={query}
        loading={<TilesSkeleton />}
        renderError={(error, retry) => <ErrorPanel title="Couldn't load update numbers" error={error} onRetry={retry} />}
      >
        {data => <TilesBody hosts={data.hosts} generatedAt={data.generated_at} refreshFailed={query.isError} />}
      </QueryState>
    </section>
  )
}
