import { useRef, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import { errorMessage } from '../api/errors'
import { Button, ConfirmDialog, Timestamp, useToast } from './ui'
import type { DiskDrive, DiskDriveRegistryEntry } from '../types/models'
import { mergeDiskDrives, type PresentDrive } from '../utils/diskDrives'

/** The server rejects labels longer than this (diskhealth.MaxLabelLen). */
const MAX_LABEL_LENGTH = 64

interface DiskDrivesSectionProps {
  deviceId: string
  /** Drives of the latest telemetry snapshot. */
  drives: DiskDrive[]
  onTemperatureAlert: () => void
  /** Icon for the temperature alert button. */
  alertIcon: ReactNode
}

function formatSize(sizeGb: number): string {
  if (sizeGb >= 1000) {
    return `${(sizeGb / 1024).toFixed(2)} TB`
  }
  return sizeGb >= 1 ? `${sizeGb.toFixed(1)} GB` : `${(sizeGb * 1024).toFixed(0)} MB`
}

function formatPowerOn(hours: number): string {
  if (hours >= 8760) {
    return `${(hours / 8760).toFixed(1)}y`
  }
  return hours >= 720 ? `${(hours / 720).toFixed(0)}mo` : `${hours}h`
}

const TYPE_CLASSES: Record<string, string> = {
  NVMe: 'bg-purple-900/50 text-purple-400',
  SSD: 'bg-blue-900/50 text-blue-400',
  HDD: 'bg-gray-700 text-gray-300',
}

function healthClasses(health: string | undefined): string {
  if (health === 'PASSED') {
    return 'bg-emerald-900/50 text-emerald-400'
  }
  return health === 'FAILED' ? 'bg-red-900/50 text-red-400' : 'bg-gray-800 text-gray-500'
}

function tempClass(temp: number): string {
  if (temp > 55) {
    return 'text-red-400'
  }
  if (temp > 45) {
    return 'text-orange-400'
  }
  return temp > 35 ? 'text-amber-400' : 'text-emerald-400'
}

/** Disk Drives table of the device page: telemetry drives with an editable label, then registered drives that went missing. */
export default function DiskDrivesSection({ deviceId, drives, onTemperatureAlert, alertIcon }: DiskDrivesSectionProps) {
  const queryClient = useQueryClient()
  const { data: entries = [] } = useQuery({
    queryKey: ['disk-drives', deviceId],
    queryFn: () => api.getDiskDrives(deviceId),
  })
  const [forgetting, setForgetting] = useState<DiskDriveRegistryEntry | null>(null)
  const { present, missing } = mergeDiskDrives(drives, entries)
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['disk-drives', deviceId] })

  if (present.length === 0 && missing.length === 0) {
    return null
  }
  return (
    <div className="mb-4">
      <div className="flex items-center justify-between mb-2">
        <div className="flex items-center gap-3">
          <h3 className="text-xs font-semibold text-gray-400 uppercase tracking-wider">Disk Drives ({present.length})</h3>
          <span className="text-[10px] text-gray-500">SMART failure, rising bad sectors and missing drives notify through alert rules</span>
        </div>
        <button
          onClick={onTemperatureAlert}
          className="flex items-center gap-1.5 px-3 py-1.5 text-xs text-gray-400 hover:text-amber-400 border border-gray-700 hover:border-amber-600/50 rounded-md transition-colors"
        >
          {alertIcon} Temperature Alert
        </button>
      </div>
      <div className="overflow-x-auto scrollbar-thin">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-gray-500 text-xs border-b border-gray-800">
              <th className="py-2 pr-4 font-medium">Label</th>
              <th className="py-2 pr-4 font-medium">Name</th>
              <th className="py-2 pr-4 font-medium">Model</th>
              <th className="py-2 pr-4 font-medium">Serial</th>
              <th className="py-2 pr-4 font-medium">Size</th>
              <th className="py-2 pr-4 font-medium">Type</th>
              <th className="py-2 pr-4 font-medium">Health</th>
              <th className="py-2 pr-4 font-medium">Temp</th>
              <th className="py-2 pr-4 font-medium">Power On</th>
            </tr>
          </thead>
          <tbody>
            {present.map((item, i) => (
              <PresentDriveRow key={item.entry?.id ?? `${item.drive.name}-${i}`} item={item} deviceId={deviceId} onSaved={refresh} />
            ))}
            {missing.map(entry => (
              <MissingDriveRow key={entry.id} entry={entry} deviceId={deviceId} onForget={() => setForgetting(entry)} onSaved={refresh} />
            ))}
          </tbody>
        </table>
      </div>
      <ConfirmDialog
        open={forgetting !== null}
        title="Forget this drive?"
        message={forgetting ? `${forgetting.label || 'The drive'} with serial ${forgetting.serial} is no longer reported by this device. Forgetting removes it from the registry and stops missing-drive alerts for it. If it is seen again it is registered afresh, without its label.` : ''}
        confirmLabel="Forget drive"
        pendingLabel="Forgetting…"
        variant="danger"
        onConfirm={() => api.deleteDiskDrive(deviceId, forgetting!.id)}
        onClose={() => setForgetting(null)}
        onSuccess={refresh}
        successToast="Drive forgotten"
      />
    </div>
  )
}

function PresentDriveRow({ item, deviceId, onSaved }: { item: PresentDrive; deviceId: string; onSaved: () => void }) {
  const { drive: d, entry } = item
  return (
    <tr className="border-b border-gray-800/50 text-gray-300">
      <td className="py-1.5 pr-4 text-xs">
        {entry ? <LabelEditor entry={entry} deviceId={deviceId} onSaved={onSaved} /> : <span className="text-gray-600">-</span>}
      </td>
      <td className="py-1.5 pr-4 text-xs font-mono font-medium">{d.name}</td>
      <td className="py-1.5 pr-4 text-xs">{d.model || '-'}</td>
      <td className="py-1.5 pr-4 text-xs font-mono text-gray-500">{d.serial || '-'}</td>
      <td className="py-1.5 pr-4 text-xs">{formatSize(d.size_gb)}</td>
      <td className="py-1.5 pr-4 text-xs">
        {d.type && (
          <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${TYPE_CLASSES[d.type] ?? 'bg-gray-800 text-gray-400'}`}>{d.type}</span>
        )}
      </td>
      <td className="py-1.5 pr-4 text-xs">
        {d.smart_available ? (
          <span className={`px-1.5 py-0.5 rounded text-[10px] font-medium ${healthClasses(d.smart_health)}`}>
            {d.smart_health || 'UNKNOWN'}
            {(d.smart_reallocated != null && d.smart_reallocated > 0) && ` (${d.smart_reallocated} realloc)`}
            {(d.smart_pending_sector != null && d.smart_pending_sector > 0) && ` (${d.smart_pending_sector} pending)`}
            {(d.smart_offline_uncorrectable != null && d.smart_offline_uncorrectable > 0) && ` (${d.smart_offline_uncorrectable} offline)`}
          </span>
        ) : (
          <span className="text-gray-600">-</span>
        )}
      </td>
      <td className="py-1.5 pr-4 text-xs">
        {d.smart_temp != null ? <span className={tempClass(d.smart_temp)}>{d.smart_temp}&deg;C</span> : <span className="text-gray-600">-</span>}
      </td>
      <td className="py-1.5 pr-4 text-xs text-gray-400">
        {d.smart_power_on_hours != null ? formatPowerOn(d.smart_power_on_hours) : <span className="text-gray-600">-</span>}
      </td>
    </tr>
  )
}

interface MissingDriveRowProps {
  entry: DiskDriveRegistryEntry
  deviceId: string
  onForget: () => void
  onSaved: () => void
}

/** A registered drive that the device no longer reports: Missing badge, last-seen time and a Forget action. */
function MissingDriveRow({ entry, deviceId, onForget, onSaved }: MissingDriveRowProps) {
  return (
    <tr className="border-b border-gray-800/50 text-gray-300">
      <td className="py-1.5 pr-4 text-xs"><LabelEditor entry={entry} deviceId={deviceId} onSaved={onSaved} /></td>
      <td className="py-1.5 pr-4 text-xs font-mono font-medium">{entry.last_name || '-'}</td>
      <td className="py-1.5 pr-4 text-xs">{entry.model || '-'}</td>
      <td className="py-1.5 pr-4 text-xs font-mono text-gray-500">{entry.serial}</td>
      <td className="py-1.5 pr-4 text-xs" colSpan={3}>
        <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-red-900/50 text-red-400">Missing</span>
        <span className="ml-2 text-gray-500">last seen <Timestamp value={entry.last_seen_at} /></span>
      </td>
      <td className="py-1.5 pr-4 text-xs" colSpan={2}>
        <Button variant="danger" size="sm" onClick={onForget} aria-label={`Forget drive ${entry.serial}`}>Forget</Button>
      </td>
    </tr>
  )
}

interface LabelEditorProps {
  entry: DiskDriveRegistryEntry
  deviceId: string
  onSaved: () => void
}

/** Inline label editor: saves on Enter or when focus leaves, Escape reverts. */
function LabelEditor({ entry, deviceId, onSaved }: LabelEditorProps) {
  const toast = useToast()
  const [draft, setDraft] = useState<string | null>(null)
  // Enter and the blur that follows it must save once, not twice.
  const inFlight = useRef(false)
  const save = useMutation({
    mutationFn: (label: string) => api.setDiskDriveLabel(deviceId, entry.id, label),
    onSuccess: () => {
      setDraft(null)
      onSaved()
    },
    onError: (e: unknown) => {
      setDraft(null)
      toast.error("Couldn't save the label", errorMessage(e))
    },
    onSettled: () => {
      inFlight.current = false
    },
  })

  const commit = () => {
    if (draft === null || inFlight.current) {
      return
    }
    if (draft.trim() === entry.label) {
      setDraft(null)
      return
    }
    inFlight.current = true
    save.mutate(draft)
  }

  return (
    <input
      type="text"
      aria-label={`Label for drive ${entry.serial}`}
      value={draft ?? entry.label}
      maxLength={MAX_LABEL_LENGTH}
      placeholder="Add label"
      disabled={save.isPending}
      onChange={e => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={e => {
        if (e.key === 'Enter') {
          commit()
        } else if (e.key === 'Escape') {
          setDraft(null)
        }
      }}
      className="w-28 bg-gray-900 border border-gray-700 focus:border-sky-500 rounded px-2 py-1 text-xs text-gray-200 placeholder-gray-600 disabled:opacity-50"
    />
  )
}
