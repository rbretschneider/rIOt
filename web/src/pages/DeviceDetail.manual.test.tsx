import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import DeviceDetail from './DeviceDetail'
import { api } from '../api/client'
import { renderWithProviders } from '../test/renderWithProviders'

vi.mock('../api/client', () => ({
  api: {
    getDevice: vi.fn(),
    getEvents: vi.fn(),
    getServerUpdate: vi.fn(),
    getPatchStatus: vi.fn(),
    getDeviceAlertRules: vi.fn(),
    getDeviceLogs: vi.fn(),
    getHeartbeatHistory: vi.fn(),
    getSecurityScore: vi.fn(),
    sendCommand: vi.fn(),
    deleteDevice: vi.fn(),
  },
}))

vi.mock('../hooks/useDevices', () => ({ useDevices: () => ({ wsConnected: false }) }))
vi.mock('../hooks/useFeatures', () => ({ useFeatures: () => ({ isEnabled: () => true }) }))

function response(over: Record<string, unknown>) {
  return {
    device: {
      id: 'dev-1', hostname: 'laptop-01', short_id: 'abc123', arch: 'arm64', status: 'online', agent_version: '2.0.4',
      primary_ip: '192.0.2.10', tags: [], docker_available: false, auto_patch: false,
      last_heartbeat: '2026-12-15T11:59:00Z', created_at: '2026-10-01T00:00:00Z', updated_at: '2026-12-15T00:00:00Z',
      ...over,
    },
    latest_telemetry: null,
    agent_connected: true,
  }
}

function show() {
  return renderWithProviders(<DeviceDetail />, { route: '/devices/dev-1', path: '/devices/:id', showLocation: true })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.getEvents).mockResolvedValue([])
  vi.mocked(api.getServerUpdate).mockResolvedValue({ latest_version: '2.0.5' } as never)
  vi.mocked(api.getPatchStatus).mockResolvedValue([])
  vi.mocked(api.getDeviceAlertRules).mockResolvedValue([])
  vi.mocked(api.getDeviceLogs).mockResolvedValue([])
  vi.mocked(api.getHeartbeatHistory).mockResolvedValue([])
  vi.mocked(api.getSecurityScore).mockResolvedValue(null as never)
})

describe('AC-028: a manual macOS device page', () => {
  beforeEach(() => {
    vi.mocked(api.getDevice).mockResolvedValue(response({
      os_family: 'macos', manual_update: true, manual_update_reason: 'no_launcher',
    }) as never)
  })

  it('shows "Manual update", the reason in plain words and no update button', async () => {
    show()
    const panel = await screen.findByTestId('manual-update')
    expect(within(panel).getByRole('heading', { name: 'Manual update' })).toBeInTheDocument()
    expect(within(panel).getByTestId('manual-update-reason')).toHaveTextContent(/not started by the rIOt launcher/)
    expect(screen.queryByRole('button', { name: /Update Agent/ })).toBeNull()
  })

  it('shows the fixed download link and exactly the sudo command', async () => {
    show()
    const panel = await screen.findByTestId('manual-update')
    expect(within(panel).getByRole('link', { name: 'install-macos.sh' })).toHaveAttribute(
      'href', 'https://github.com/rbretschneider/rIOt/releases/latest/download/install-macos.sh')
    expect(within(panel).getByText('sudo /bin/bash ./install-macos.sh')).toBeInTheDocument()
    expect(panel).not.toHaveTextContent(/--server|--key|-Server|-Key/)
  })

  it('keeps the steps visible when the device is offline', async () => {
    vi.mocked(api.getDevice).mockResolvedValue(response({
      status: 'offline', os_family: 'macos', manual_update: true, manual_update_reason: 'no_launcher',
    }) as never)
    show()
    expect(await screen.findByTestId('manual-update')).toBeInTheDocument()
  })

  it('scrolls the command box with the thin scrollbar', async () => {
    show()
    const code = within(await screen.findByTestId('manual-update')).getByText('sudo /bin/bash ./install-macos.sh')
    expect(code.closest('pre')).toHaveClass('overflow-x-auto', 'scrollbar-thin')
  })
})

describe('AC-028: a manual Windows device page', () => {
  it('shows the Administrator PowerShell command and the .ps1 link, with no reason for an old agent', async () => {
    vi.mocked(api.getDevice).mockResolvedValue(response({
      os_family: 'windows', manual_update: true, manual_update_reason: '',
    }) as never)
    show()
    const panel = await screen.findByTestId('manual-update')
    expect(within(panel).getByRole('link', { name: 'install-windows.ps1' })).toHaveAttribute(
      'href', 'https://github.com/rbretschneider/rIOt/releases/latest/download/install-windows.ps1')
    expect(within(panel).getByText('powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\\install-windows.ps1')).toBeInTheDocument()
    expect(panel).toHaveTextContent('Administrator PowerShell')
    expect(within(panel).queryByTestId('manual-update-reason')).toBeNull()
  })
})

describe('AC-028: an updatable device is unchanged', () => {
  it('keeps the Update Agent button and shows no manual panel', async () => {
    vi.mocked(api.getDevice).mockResolvedValue(response({ os_family: 'linux', manual_update: false, manual_update_reason: '' }) as never)
    show()
    expect(await screen.findByRole('button', { name: /Update Agent/ })).toBeInTheDocument()
    expect(screen.queryByTestId('manual-update')).toBeNull()
  })

  it('treats an older server without the fields as updatable', async () => {
    vi.mocked(api.getDevice).mockResolvedValue(response({}) as never)
    show()
    expect(await screen.findByRole('button', { name: /Update Agent/ })).toBeInTheDocument()
    expect(screen.queryByTestId('manual-update')).toBeNull()
  })
})
