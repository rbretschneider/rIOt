import type { DiskDrive, DiskDriveRegistryEntry } from '../types/models'

export interface PresentDrive {
  drive: DiskDrive
  /** The registry entry of this drive's serial; absent for drives without a serial, removable ones, or before the first registration. */
  entry?: DiskDriveRegistryEntry
}

export interface MergedDiskDrives {
  /** Drives in the latest telemetry, in telemetry order. */
  present: PresentDrive[]
  /** Registered drives that are not in the latest telemetry. */
  missing: DiskDriveRegistryEntry[]
}

/** The server trims agent serials before it keys the registry on them. */
function serialKey(serial: string | undefined): string {
  return (serial ?? '').trim()
}

/** Joins the latest telemetry drives with the registry by serial (DISK-HEALTH-001 FR-023, FR-024). */
export function mergeDiskDrives(drives: DiskDrive[], entries: DiskDriveRegistryEntry[]): MergedDiskDrives {
  const bySerial = new Map(entries.map(entry => [entry.serial, entry]))
  const presentSerials = new Set<string>()

  const present = drives.map(drive => {
    const key = serialKey(drive.serial)
    if (key !== '') {
      presentSerials.add(key)
    }
    return { drive, entry: key !== '' ? bySerial.get(key) : undefined }
  })
  const missing = entries.filter(entry => !presentSerials.has(entry.serial))
  return { present, missing }
}
