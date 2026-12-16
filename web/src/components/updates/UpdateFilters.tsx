import { useEffect, useState } from 'react'
import MultiSelectFilter from '../docker/MultiSelectFilter'
import { focusRing } from '../ui/focusRing'
import { Button } from '../ui'
import { FLAG_LABELS, STATE_LABELS, TYPE_LABELS } from '../../utils/fleetUpdates'
import {
  FLAG_VALUES,
  STATE_VALUES,
  TYPE_VALUES,
  hasActiveFilter,
  type UpdatesFilter,
} from '../../utils/updatesUrlState'
import type { UpdateHost } from '../../types/models'

/** The device page has no status rows, so it offers no filter for them. */
const ITEM_TYPE_VALUES = TYPE_VALUES.filter(value => value !== 'status')

function toggle<T>(list: readonly T[], value: T): T[] {
  return list.includes(value) ? list.filter(v => v !== value) : [...list, value]
}

function ToggleGroup<T extends string>({
  legend,
  values,
  selected,
  labels,
  onChange,
}: {
  legend: string
  values: readonly T[]
  selected: readonly T[]
  labels: Record<T, string>
  onChange: (next: T[]) => void
}) {
  return (
    <fieldset className="min-w-0">
      <legend className="mb-1 text-xs font-medium text-text-muted">{legend}</legend>
      <div className="flex flex-wrap gap-1.5">
        {values.map(value => {
          const on = selected.includes(value)
          return (
            <button
              key={value}
              type="button"
              aria-pressed={on}
              onClick={() => onChange(toggle(selected, value))}
              className={`rounded-md border px-2.5 py-1 text-xs font-medium ${focusRing} ${
                on ? 'border-border-strong bg-raised-2 text-text' : 'border-border text-text-muted hover:bg-raised-2 hover:text-text'
              }`}
            >
              {on && <span aria-hidden="true">{'✓ '}</span>}
              {labels[value]}
            </button>
          )
        })}
      </div>
    </fieldset>
  )
}

/**
 * Search, type, flag, state and host filters and the grouping switch of the updates page.
 * Everything is a native control: buttons with aria-pressed, a checkbox, a search box.
 */
export function UpdateFilters({
  filter,
  hosts,
  onChange,
  onSearch,
  compact = false,
}: {
  filter: UpdatesFilter
  hosts: readonly UpdateHost[]
  onChange: (next: UpdatesFilter) => void
  /** Typing replaces the history entry instead of adding one per keystroke. */
  onSearch: (next: UpdatesFilter) => void
  /** One host only (the device page): no server, host status or host state filter, and no grouping. */
  compact?: boolean
}) {
  const [text, setText] = useState(filter.q)
  // A back button or a shared link changes the URL from outside; keep the box in step.
  useEffect(() => {
    setText(current => (current.trim() === filter.q ? current : filter.q))
  }, [filter.q])

  return (
    <div className="space-y-3" data-testid="update-filters">
      <div className="flex flex-wrap items-end gap-3">
        <label className="min-w-0 flex-1 basis-56">
          <span className="mb-1 block text-xs font-medium text-text-muted">Search</span>
          <input
            type="search"
            value={text}
            maxLength={200}
            placeholder={compact ? 'Item, version or source' : 'Server, item, version or source'}
            onChange={event => {
              setText(event.target.value)
              onSearch({ ...filter, q: event.target.value.trim() })
            }}
            className={`w-full rounded-lg border border-border bg-surface px-3 py-2 text-sm text-text placeholder:text-text-muted ${focusRing}`}
          />
        </label>
        {!compact && (
          <>
            <MultiSelectFilter
              label="Server"
              options={hosts.map(h => ({ value: h.device_id, label: h.hostname }))}
              selected={filter.host}
              onChange={host => onChange({ ...filter, host })}
            />
            <label className="flex items-center gap-2 py-2 text-sm text-text">
              <input
                type="checkbox"
                checked={filter.group}
                onChange={event => onChange({ ...filter, group: event.target.checked })}
              />
              Group by server
            </label>
          </>
        )}
        {hasActiveFilter(filter) && (
          <Button variant="ghost" size="sm" onClick={() => onChange({ ...filter, q: '', type: [], flag: [], host: [], state: [] })}>
            Clear filters
          </Button>
        )}
      </div>
      <div className="flex flex-wrap gap-x-6 gap-y-3">
        <ToggleGroup legend="Type" values={compact ? ITEM_TYPE_VALUES : TYPE_VALUES} selected={filter.type} labels={TYPE_LABELS} onChange={type => onChange({ ...filter, type })} />
        <ToggleGroup legend="Flag" values={FLAG_VALUES} selected={filter.flag} labels={FLAG_LABELS} onChange={flag => onChange({ ...filter, flag })} />
        {!compact && (
          <ToggleGroup legend="Host state" values={STATE_VALUES} selected={filter.state} labels={STATE_LABELS} onChange={state => onChange({ ...filter, state })} />
        )}
      </div>
    </div>
  )
}
