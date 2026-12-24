import { describe, it, expect } from 'vitest'
import type { DiskDrive, DiskDriveRegistryEntry } from '../types/models'
import { mergeDiskDrives } from './diskDrives'

function drive(serial: string | undefined, name = 'sda'): DiskDrive {
  return { name, serial, size_bytes: 1, size_gb: 1 }
}

function entry(id: number, serial: string): DiskDriveRegistryEntry {
  return {
    id, device_id: 'dev-1', serial, label: '', model: 'WDC', last_name: 'sdb', bad_sectors: null,
    first_seen_at: '2026-12-24T10:00:00Z', last_seen_at: '2026-12-24T11:00:00Z', missing_since: null,
  }
}

describe('[DISK-HEALTH-001 AC-015] mergeDiskDrives', () => {
  it('pairs a telemetry drive with the registry entry of its serial', () => {
    const { present } = mergeDiskDrives([drive('S1')], [entry(7, 'S1')])
    expect(present).toHaveLength(1)
    expect(present[0].entry?.id).toBe(7)
  })

  it('lists registered drives that are absent from telemetry as missing', () => {
    const { present, missing } = mergeDiskDrives([drive('S1')], [entry(7, 'S1'), entry(8, 'S2')])
    expect(present).toHaveLength(1)
    expect(missing.map(m => m.serial)).toEqual(['S2'])
  })

  it('keeps drives without a serial or a registry entry, with no entry attached', () => {
    const { present, missing } = mergeDiskDrives([drive(undefined, 'mmcblk0'), drive('NEW')], [])
    expect(present.map(p => p.entry)).toEqual([undefined, undefined])
    expect(missing).toEqual([])
  })

  it('matches serials after trimming, as the server keys the registry on the trimmed serial', () => {
    const { present, missing } = mergeDiskDrives([drive('  S1 ')], [entry(7, 'S1')])
    expect(present[0].entry?.id).toBe(7)
    expect(missing).toEqual([])
  })

  it('reports every registered drive missing when telemetry has no drives', () => {
    const { present, missing } = mergeDiskDrives([], [entry(7, 'S1'), entry(8, 'S2')])
    expect(present).toEqual([])
    expect(missing).toHaveLength(2)
  })
})
