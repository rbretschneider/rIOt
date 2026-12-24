import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, fireEvent, waitFor, within } from '@testing-library/react'
import type { DiskDrive, DiskDriveRegistryEntry } from '../types/models'
import { ApiError } from '../api/errors'
import { renderWithProviders } from '../test/renderWithProviders'

const mockGetDiskDrives = vi.fn()
const mockSetLabel = vi.fn()
const mockDelete = vi.fn()

vi.mock('../api/client', async importOriginal => {
  const actual = await importOriginal<typeof import('../api/client')>()
  return {
    ...actual,
    api: {
      getDiskDrives: (...args: unknown[]) => mockGetDiskDrives(...args),
      setDiskDriveLabel: (...args: unknown[]) => mockSetLabel(...args),
      deleteDiskDrive: (...args: unknown[]) => mockDelete(...args),
    },
  }
})

import DiskDrivesSection from './DiskDrivesSection'

const DEVICE = 'dev-1'

function drive(serial: string, overrides: Partial<DiskDrive> = {}): DiskDrive {
  return { name: 'sda', model: 'WDC WUH721414ALE6L4', serial, size_bytes: 1, size_gb: 14000, type: 'HDD', smart_available: true, smart_health: 'PASSED', ...overrides }
}

function entry(id: number, serial: string, overrides: Partial<DiskDriveRegistryEntry> = {}): DiskDriveRegistryEntry {
  return {
    id, device_id: DEVICE, serial, label: '', model: 'WDC WUH721414ALE6L4', last_name: 'sdc', bad_sectors: 0,
    first_seen_at: '2026-12-01T10:00:00Z', last_seen_at: '2026-12-24T11:30:00Z', missing_since: null, ...overrides,
  }
}

function renderSection(drives: DiskDrive[], entries: DiskDriveRegistryEntry[]) {
  mockGetDiskDrives.mockResolvedValue(entries)
  return renderWithProviders(
    <DiskDrivesSection deviceId={DEVICE} drives={drives} onTemperatureAlert={() => {}} alertIcon={null} />,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('[DISK-HEALTH-001 AC-015] Disk Drives table shows label and serial', () => {
  it('shows each drive serial and its label in an editable field', async () => {
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA', { label: 'parity' })])

    const input = await screen.findByLabelText('Label for drive SER-AAA')
    expect(input).toHaveValue('parity')
    expect(screen.getByText('SER-AAA')).toBeInTheDocument()
  })

  it('shows no label field for a drive without a registry entry', async () => {
    renderSection([drive('')], [])

    await screen.findByText('Disk Drives (1)')
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  })

  it('shows offline-uncorrectable sectors in the health badge', async () => {
    renderSection([drive('SER-AAA', { smart_offline_uncorrectable: 4 })], [entry(1, 'SER-AAA')])

    expect(await screen.findByText(/4 offline/)).toBeInTheDocument()
  })
})

describe('[DISK-HEALTH-001 AC-015] saving a label', () => {
  it('saves on Enter with the typed label', async () => {
    mockSetLabel.mockResolvedValue(entry(1, 'SER-AAA', { label: 'd3' }))
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA')])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.change(input, { target: { value: 'd3' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    await waitFor(() => expect(mockSetLabel).toHaveBeenCalledWith(DEVICE, 1, 'd3'))
  })

  it('saves on blur', async () => {
    mockSetLabel.mockResolvedValue(entry(1, 'SER-AAA', { label: 'd3' }))
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA')])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.change(input, { target: { value: 'd3' } })
    fireEvent.blur(input)

    await waitFor(() => expect(mockSetLabel).toHaveBeenCalledWith(DEVICE, 1, 'd3'))
  })

  it('does not call the server when the label is unchanged', async () => {
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA', { label: 'd3' })])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.focus(input)
    fireEvent.blur(input)

    expect(mockSetLabel).not.toHaveBeenCalled()
  })

  it('Escape reverts the edit without saving', async () => {
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA', { label: 'd3' })])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.change(input, { target: { value: 'changed' } })
    fireEvent.keyDown(input, { key: 'Escape' })
    fireEvent.blur(input)

    expect(input).toHaveValue('d3')
    expect(mockSetLabel).not.toHaveBeenCalled()
  })

  it('clearing the field sends the empty label', async () => {
    mockSetLabel.mockResolvedValue(entry(1, 'SER-AAA'))
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA', { label: 'd3' })])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.change(input, { target: { value: '' } })
    fireEvent.blur(input)

    await waitFor(() => expect(mockSetLabel).toHaveBeenCalledWith(DEVICE, 1, ''))
  })

  it('shows the server error and puts the stored label back when saving fails', async () => {
    mockSetLabel.mockRejectedValue(new ApiError(400, 'label must contain printable characters only'))
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA', { label: 'd3' })])
    const input = await screen.findByLabelText('Label for drive SER-AAA')

    fireEvent.change(input, { target: { value: 'bad' } })
    fireEvent.blur(input)

    expect(await screen.findByText('label must contain printable characters only')).toBeInTheDocument()
    await waitFor(() => expect(input).toHaveValue('d3'))
  })

  it('limits the field to the 64 characters the server accepts', async () => {
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA')])

    const input = await screen.findByLabelText('Label for drive SER-AAA')

    expect(input).toHaveAttribute('maxlength', '64')
  })
})

describe('[DISK-HEALTH-001 AC-015] missing drives', () => {
  it('lists a registered drive that telemetry no longer reports, with a Missing badge and last-seen time', async () => {
    renderSection([drive('SER-AAA')], [entry(1, 'SER-AAA'), entry(2, 'SER-GONE', { label: 'parity' })])

    expect(await screen.findByText('Missing')).toBeInTheDocument()
    expect(screen.getByText('SER-GONE')).toBeInTheDocument()
    expect(screen.getByLabelText('Label for drive SER-GONE')).toHaveValue('parity')
    expect(screen.getByText(/2026-12-24 11:30:00 UTC/)).toBeInTheDocument()
    expect(screen.getByText('Disk Drives (1)')).toBeInTheDocument()
  })

  it('renders the table when every drive is missing and telemetry lists none', async () => {
    renderSection([], [entry(2, 'SER-GONE')])

    expect(await screen.findByText('Missing')).toBeInTheDocument()
  })

  it('renders nothing when there are neither drives nor registry entries', async () => {
    renderSection([], [])

    await waitFor(() => expect(mockGetDiskDrives).toHaveBeenCalled())
    expect(screen.queryByText(/Disk Drives/)).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })

  it('Forget asks for confirmation and does nothing until it is given', async () => {
    renderSection([], [entry(2, 'SER-GONE')])

    fireEvent.click(await screen.findByRole('button', { name: 'Forget drive SER-GONE' }))

    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Forget this drive?')).toBeInTheDocument()
    expect(mockDelete).not.toHaveBeenCalled()
  })

  it('Forget deletes the entry once confirmed', async () => {
    mockDelete.mockResolvedValue(undefined)
    renderSection([], [entry(2, 'SER-GONE')])

    fireEvent.click(await screen.findByRole('button', { name: 'Forget drive SER-GONE' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Forget drive' }))

    await waitFor(() => expect(mockDelete).toHaveBeenCalledWith(DEVICE, 2))
  })

  it('cancelling the confirmation keeps the drive', async () => {
    renderSection([], [entry(2, 'SER-GONE')])

    fireEvent.click(await screen.findByRole('button', { name: 'Forget drive SER-GONE' }))
    const dialog = await screen.findByRole('dialog')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    expect(mockDelete).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })
})
