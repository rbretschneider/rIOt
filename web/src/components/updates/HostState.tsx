import { useTimePreference } from '../../contexts/TimePreferenceProvider'
import { useMinuteTick } from '../../hooks/useMinuteTick'
import { formatTimestamp, parseInstant } from '../../utils/format'
import {
  STATE_LABELS,
  ageInWords,
  hostState,
  hostSummary,
  isListAgeOld,
  isReportOld,
  isUpToDate,
  statusSentences,
} from '../../utils/fleetUpdates'
import type { UpdateHost } from '../../types/models'
import { Badge, type BadgeTone } from '../ui'

// PATCH-DASH-001: how the dashboard says what it knows about one host's packages. Every string
// from the server (host name, OS name) is a React text node.

/** "3 days ago" in plain words, with the exact time (zone-labelled, 12-hour by default) as a tooltip. */
export function AgeText({ at, prefix, missing, old = false }: { at: string | null; prefix: string; missing: string; old?: boolean }) {
  const { zoneOpts, now } = useTimePreference()
  useMinuteTick()
  const instant = parseInstant(at)
  const age = ageInWords(at, now())
  if (!instant) return <span>{missing}</span>
  return (
    <time dateTime={instant.toISOString()} title={formatTimestamp(instant, zoneOpts)} className={old ? 'font-medium text-warn-fg' : undefined}>
      {age ? `${prefix} ${age} ago` : `${prefix} at a time that is ahead of the clock`}
      {old ? ' (old)' : ''}
    </time>
  )
}

function badgeFor(host: UpdateHost): { tone: BadgeTone; label: string; title: string } {
  const state = hostState(host)
  if (state === 'not_supported') {
    return { tone: 'neutral', label: STATE_LABELS.not_supported, title: 'rIOt does not collect package updates on this system.' }
  }
  if (state === 'cant_tell') {
    return { tone: 'warn', label: STATE_LABELS.cant_tell, title: 'The data is old, incomplete or missing, so rIOt cannot say whether this host is up to date.' }
  }
  if (isUpToDate(host)) {
    return { tone: 'success', label: 'Up to date', title: 'Recent data shows nothing out of date on this host.' }
  }
  return { tone: 'info', label: STATE_LABELS.known, title: 'rIOt has recent package data for this host.' }
}

/** The state of a host as a pill. "Up to date" appears only for a Known host with nothing out of date. */
export function HostStateBadge({ host }: { host: UpdateHost }) {
  const { tone, label, title } = badgeFor(host)
  return (
    <span title={title}>
      <Badge tone={tone}>{label}</Badge>
    </span>
  )
}

/** The reasons (all of them) or the Not supported sentence, with the ages the sentences name. */
export function HostStatusText({ host }: { host: UpdateHost }) {
  const { now } = useTimePreference()
  useMinuteTick()
  const sentences = statusSentences(host, now())
  const text = sentences.join(' · ')
  // The windowed table keeps one line per row and cuts a long one; the title carries the whole text.
  return <span title={text}>{text}</span>
}

/**
 * The block above the device table: state, the one-line summary, and both ages. Shown even when
 * nothing is pending, so a host that cannot say never looks like a host with nothing to do.
 */
export function HostStateDetails({ host }: { host: UpdateHost }) {
  const state = hostState(host)
  return (
    <div className="mb-4 space-y-1.5 text-sm" data-testid="host-state-details">
      <div className="flex flex-wrap items-center gap-2">
        <HostStateBadge host={host} />
        <span className="min-w-0 text-text break-words">{hostSummary(host)}</span>
      </div>
      {state === 'cant_tell' && (
        <p className="text-warn-fg">
          <HostStatusText host={host} />
        </p>
      )}
      {state !== 'not_supported' && (
        <p className="text-xs text-text-muted">
          <AgeText at={host.updates_at} prefix="Last report" missing="No report received" old={isReportOld(host)} />
          {' · '}
          <AgeText at={host.lists_refreshed_at} prefix="Package lists refreshed" missing="Package list age not reported" old={isListAgeOld(host)} />
        </p>
      )}
    </div>
  )
}
