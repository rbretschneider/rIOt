import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '../../test/renderWithProviders'
import { ApiError } from '../../api/errors'
import { host } from '../../test/fleetUpdatesFixtures'
import { UpdateActions } from './UpdateActions'
import { AUTO_PATCH_CHECK_NOTE, refusalFromError, refusalText } from '../../utils/patchActions'
import type { UpdateHost } from '../../types/models'

// Added by QA Engineer (PATCH-DASH-001 slice 6). Kills the mutants that survived the developer's tests.

const mock = vi.hoisted(() => ({ sendCommand: vi.fn(), getCommand: vi.fn(), cancelCommand: vi.fn() }))
vi.mock('../../api/client', () => ({ api: mock }))

const command = (over: Record<string, unknown> = {}) => ({
  id: 'cmd-1', device_id: 'dev-a', action: 'os_check_updates', params: {}, status: 'running',
  result_msg: '', duration_ms: null, exit_code: null, created_at: '', updated_at: '', ...over,
})
const available = (over: Partial<UpdateHost> = {}) =>
  host('a', { actions: { security_only: { available: false }, selected: { available: false }, check: { available: true } }, ...over })

beforeEach(() => {
  vi.clearAllMocks()
  mock.sendCommand.mockResolvedValue(command())
  mock.getCommand.mockResolvedValue(command())
})

describe('[PATCH-DASH-001 AC-026] the text of a refusal that comes back from the command endpoint is text, never HTML', () => {
  it('renders the message of a 4xx answer as text', async () => {
    const user = userEvent.setup()
    mock.sendCommand.mockRejectedValue(new ApiError(429, '<img src=x onerror=alert(1)> wait', 'refused_check_too_soon', { retry_after_s: 60 }))
    const { container } = renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    const alert = await screen.findByRole('alert')
    expect(container.querySelector('img')).toBeNull()
    expect(alert).toHaveTextContent('<img src=x onerror=alert(1)> wait')
  })

  it('renders the message of the page answer (the autopatch note stays fixed text)', () => {
    const { container } = renderWithProviders(<UpdateActions host={available({ auto_patch: true })} />)
    expect(container.querySelector('[data-testid="check-now-autopatch-note"]')?.textContent).toBe(AUTO_PATCH_CHECK_NOTE)
  })
})

describe('[PATCH-DASH-001 AC-026] words of the host refusals', () => {
  it('has the sentence of the FRD for every host-level code', () => {
    expect(refusalText('refused_patching_off')).toBe('Patching is turned off on this agent (commands.allow_patching: false).')
    expect(refusalText('refused_helper_too_old')).toBe('The maintenance helper on this host is too old. Re-run install.sh as root on this host.')
    expect(refusalText('refused_agent_too_old')).toBe('The agent must be updated to use this action.')
    expect(refusalText('refused_not_apt')).toBe('This action is only supported on apt hosts.')
    expect(refusalText('refused_offline')).toBe('This host is offline.')
    expect(refusalText('refused_busy')).toBe('Nothing was installed. Another package operation is running on this host.')
    expect(refusalText('refused_run_limit')).toContain('Try again later')
  })

  it('takes a code of the command endpoint with no message as plain words, and ignores any other error', () => {
    expect(refusalFromError(new ApiError(403, '', 'refused_patching_off'))).toBe('Patching is turned off on this agent (commands.allow_patching: false).')
    expect(refusalFromError(new ApiError(500, 'boom', 'internal'))).toBeNull()
    expect(refusalFromError(new Error('network'))).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-025] one command at a time, and the button comes back', () => {
  it('ignores a second click while the first is only being sent', async () => {
    const user = userEvent.setup()
    let resolve: (c: unknown) => void = () => {}
    mock.sendCommand.mockReturnValue(new Promise(r => { resolve = r }))
    renderWithProviders(<UpdateActions host={available()} />)
    const button = screen.getByRole('button', { name: 'Check now' })
    await user.click(button)
    await user.click(screen.getByRole('button', { name: /Checking/ }))
    await user.click(screen.getByRole('button', { name: /Checking/ }))
    expect(mock.sendCommand).toHaveBeenCalledTimes(1)
    resolve(command())
  })

  it('offers the button again when the command ends, and sends a new command for a new click', async () => {
    const user = userEvent.setup()
    mock.sendCommand.mockResolvedValueOnce(command({ id: 'cmd-1' })).mockResolvedValueOnce(command({ id: 'cmd-2' }))
    mock.getCommand.mockResolvedValue(command({ status: 'completed', result_msg: 'Lists refreshed, nothing installed', exit_code: 0 }))
    renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    await screen.findByText(/Lists refreshed, nothing installed/)
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check now' })).not.toBeDisabled())
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    await waitFor(() => expect(mock.sendCommand).toHaveBeenCalledTimes(2))
  })

  it('shows the result text of a command the agent refused', async () => {
    const user = userEvent.setup()
    mock.getCommand.mockResolvedValue(command({ status: 'failed', result_msg: 'Checked recently. Try again in 4 minutes.', exit_code: 1 }))
    renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(await screen.findByText(/Checked recently\. Try again in 4 minutes\./)).toBeInTheDocument()
  })
})
