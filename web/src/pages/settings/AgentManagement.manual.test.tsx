import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import AgentManagement from './AgentManagement'
import { api } from '../../api/client'
import { ToastProvider } from '../../components/ui'

vi.mock('../../api/settings', () => ({
  settingsApi: {
    getAutomationConfig: vi.fn().mockResolvedValue({ os_patch: { mode: 'off' }, docker_update: { mode: 'off' } }),
    saveAutomationConfig: vi.fn(),
  },
}))

vi.mock('../../api/client', () => ({
  api: {
    getAgentVersions: vi.fn(),
    getServerUpdate: vi.fn(),
    getDevices: vi.fn().mockResolvedValue([]),
    bulkUpdateAgents: vi.fn(),
  },
}))

vi.mock('../../hooks/useFeatures', () => ({ useFeatures: () => ({ isEnabled: () => true }) }))

function show() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <ToastProvider><AgentManagement /></ToastProvider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(api.getServerUpdate).mockResolvedValue({ latest_version: '2.0.5' } as never)
})

describe('AC-027: the version table leaves out manual devices', () => {
  it('asks to update count minus manual devices and shows the manual number', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 5, manual: 2 }])
    show()
    expect(await screen.findByText('2 manual update')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Update All' }))
    expect(await screen.findByText(/Send an update command to all 3 devices running 2\.0\.4/)).toBeInTheDocument()
  })

  it('has no Update All button when only manual devices run that version', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 2, manual: 2 }])
    show()
    expect(await screen.findByText('2 manual update')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Update All' })).toBeNull()
  })

  it('says "3 sent, 2 skipped (manual update)" after the update', async () => {
    vi.mocked(api.getAgentVersions).mockResolvedValue([{ version: '2.0.4', count: 5, manual: 2 }])
    vi.mocked(api.bulkUpdateAgents).mockResolvedValue({ sent: 3, skipped: 0, total: 5, manual: 2 })
    show()
    await userEvent.click(await screen.findByRole('button', { name: 'Update All' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Update all' }))
    expect(await screen.findByText('3 sent, 2 skipped (manual update)')).toBeInTheDocument()
  })
})
