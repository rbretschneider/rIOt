import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '../../test/renderWithProviders'
import { host } from '../../test/fleetUpdatesFixtures'
import { UpdateActions } from './UpdateActions'
import { REPAIR_NOT_UPDATED_NOTE, securityResultKind } from '../../utils/patchActions'
import type { UpdateHost } from '../../types/models'

const mock = vi.hoisted(() => ({ sendCommand: vi.fn(), getCommand: vi.fn(), cancelCommand: vi.fn() }))
vi.mock('../../api/client', () => ({ api: mock }))

const command = (over: Record<string, unknown> = {}) => ({
  id: 'cmd-1', device_id: 'dev-a', action: 'os_update', params: { mode: 'security_only' }, status: 'running',
  result_msg: '', duration_ms: null, exit_code: null, created_at: '', updated_at: '', ...over,
})

const ready = (over: Partial<UpdateHost> = {}) =>
  host('a', { actions: { security_only: { available: true }, selected: { available: false }, check: { available: true } }, ...over })

beforeEach(() => {
  vi.clearAllMocks()
  mock.sendCommand.mockResolvedValue(command())
  mock.getCommand.mockResolvedValue(command())
})

describe('[PATCH-DASH-001 AC-029] Security only asks first and then sends the mode alone', () => {
  it('opens a dialog on the click and sends nothing yet', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/security updates that rIOt can prove/)).toBeInTheDocument()
    expect(within(dialog).getByText(/host is not rebooted/)).toBeInTheDocument()
    expect(mock.sendCommand).not.toHaveBeenCalled()
  })

  it('sends os_update with exactly {mode: "security_only"} after the confirmation', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    await waitFor(() => expect(mock.sendCommand).toHaveBeenCalledExactlyOnceWith('dev-a', 'os_update', { mode: 'security_only' }))
  })

  it('sends nothing when the dialog is cancelled', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Cancel' }))
    expect(mock.sendCommand).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-029] a refusal is shown with the server\'s own text and sends nothing', () => {
  it('marks the button unavailable, names the reason and opens no dialog', async () => {
    const user = userEvent.setup()
    const refused = ready({
      actions: {
        security_only: { available: false, code: 'refused_helper_too_old', message: 'The maintenance helper on this host is too old. Re-run install.sh as root on this host.' },
        selected: { available: false }, check: { available: true },
      },
    })
    renderWithProviders(<UpdateActions host={refused} />)
    const button = screen.getByRole('button', { name: 'Security only' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription(/Re-run install\.sh as root/)
    await user.click(button)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(mock.sendCommand).not.toHaveBeenCalled()
  })

  it('names the agent when the agent is the old side', () => {
    const refused = ready({
      actions: { security_only: { available: false, code: 'refused_agent_too_old' }, selected: { available: false }, check: { available: true } },
    })
    renderWithProviders(<UpdateActions host={refused} />)
    expect(screen.getByTestId('security-only-reason')).toHaveTextContent('The agent must be updated to use this action.')
  })
})

describe('[PATCH-DASH-001 AC-061] the result is a success, a notice or a failure by its step', () => {
  const finished = (step: string, message: string, status = 'succeeded') =>
    command({ status, step, result_msg: message, exit_code: status === 'succeeded' ? 0 : 1 })

  it('shows an installed result as a plain status line', async () => {
    mock.sendCommand.mockResolvedValue(finished('installed', 'Installed 2 security updates.'))
    mock.getCommand.mockResolvedValue(finished('installed', 'Installed 2 security updates.'))
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    const line = await screen.findByTestId('security-result')
    expect(line).toHaveAttribute('data-kind', 'success')
    expect(line).toHaveTextContent('Installed 2 security updates.')
  })

  it('shows installed-but-left-out as a notice, not as a success and not as an error', async () => {
    const text = 'Installed 1 security update. 1 other update was left out: kernel or GPU: linux-image-demo.'
    mock.sendCommand.mockResolvedValue(finished('installed_left_out', text))
    mock.getCommand.mockResolvedValue(finished('installed_left_out', text))
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    const line = await screen.findByTestId('security-result')
    expect(line).toHaveAttribute('data-kind', 'notice')
    expect(line).toHaveTextContent('left out')
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('shows a failed run as an alert', async () => {
    const failed = finished('verify_failed', 'Failed: the result could not be verified.', 'failed')
    mock.sendCommand.mockResolvedValue(failed)
    mock.getCommand.mockResolvedValue(failed)
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Failed: the result could not be verified.')
  })

  it('classifies every step of the design and nothing else', () => {
    expect(securityResultKind('installed')).toBe('success')
    expect(securityResultKind('nothing_to_do')).toBe('success')
    expect(securityResultKind('installed_left_out')).toBe('notice')
    expect(securityResultKind('security_left_out')).toBe('notice')
    for (const failure of ['download_failed', 'install_failed', 'verify_failed', 'refused_busy', 'refused_refresh_failed']) {
      expect(securityResultKind(failure)).toBe('failure')
    }
    for (const other of [undefined, null, '', 'refreshed', 'reboot', 'Installed']) {
      expect(securityResultKind(other)).toBeNull()
    }
  })
})

describe('[PATCH-DASH-001 AC-064] Repair package state is shown only when the page suggests it', () => {
  it('is absent when no repair is suggested', () => {
    renderWithProviders(<UpdateActions host={ready({ repair_suggested: false })} />)
    expect(screen.queryByRole('button', { name: 'Repair package state' })).toBeNull()
  })

  it('asks first with two sentences, sends os_update repair, and says no pending update was installed', async () => {
    const done = command({ params: { mode: 'repair' }, status: 'succeeded', step: 'verify', result_msg: 'Package state repaired.', exit_code: 0 })
    mock.sendCommand.mockResolvedValue(done)
    mock.getCommand.mockResolvedValue(done)
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready({ repair_suggested: true })} />)
    await user.click(screen.getByRole('button', { name: 'Repair package state' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(/apt.s own repair of the package state/)).toBeInTheDocument()
    expect(within(dialog).getByText(/installs no pending update/)).toBeInTheDocument()
    expect(mock.sendCommand).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Repair package state' }))
    await waitFor(() => expect(mock.sendCommand).toHaveBeenCalledExactlyOnceWith('dev-a', 'os_update', { mode: 'repair' }))
    expect(await screen.findByTestId('repair-result')).toHaveTextContent(REPAIR_NOT_UPDATED_NOTE)
  })

  // Added by QA Engineer (round 3). Covers AC-029 / ADD 6.5: the result line of a repair keeps its line breaks too.
  it('shows the result of a repair with its line breaks', async () => {
    const done = command({ params: { mode: 'repair' }, status: 'succeeded', step: 'verify', result_msg: 'Package state repaired.\nNothing else was installed.', exit_code: 0 })
    mock.sendCommand.mockResolvedValue(done)
    mock.getCommand.mockResolvedValue(done)
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready({ repair_suggested: true })} />)
    await user.click(screen.getByRole('button', { name: 'Repair package state' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Repair package state' }))
    expect(await screen.findByTestId('repair-result')).toHaveClass('whitespace-pre-line')
  })

  it('is not offered for an offline host', () => {
    renderWithProviders(<UpdateActions host={ready({ repair_suggested: true, status: 'offline' })} />)
    expect(screen.queryByRole('button', { name: 'Repair package state' })).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-029] only one action runs at a time', () => {
  it('does not open a second dialog while a run is in progress', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready({ repair_suggested: true })} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    await waitFor(() => expect(mock.sendCommand).toHaveBeenCalledTimes(1))
    await user.click(screen.getByRole('button', { name: /Installing|Security only/ }))
    expect(screen.queryByRole('dialog')).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Repair package state' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-025] both dialogs name the server and the result follows the status', () => {
  it('names the host in the title of the Security only dialog', async () => {
    const user = userEvent.setup()
    const h = ready()
    renderWithProviders(<UpdateActions host={h} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(`Install security updates on ${h.hostname}?`)).toBeInTheDocument()
  })

  it('names the host in the title of the Repair dialog', async () => {
    const user = userEvent.setup()
    const h = ready({ repair_suggested: true })
    renderWithProviders(<UpdateActions host={h} />)
    await user.click(screen.getByRole('button', { name: 'Repair package state' }))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText(`Repair the package state on ${h.hostname}?`)).toBeInTheDocument()
  })

  it('does not style a failed command as a success even if the reported step says installed', async () => {
    const failed = command({ status: 'failed', step: 'installed', result_msg: 'Failed: odd report.', exit_code: 1 })
    mock.sendCommand.mockResolvedValue(failed)
    mock.getCommand.mockResolvedValue(failed)
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={ready()} />)
    await user.click(screen.getByRole('button', { name: 'Security only' }))
    await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Failed: odd report.')
    expect(screen.queryByTestId('security-result')).toBeNull()
  })

  // AC-029 / ADD 6.5: the lines of a result (changes, not installed, sources) are lines on the page.
  describe('a result of several lines keeps its line breaks', () => {
    const finished = (step: string, message: string, status = 'succeeded') =>
      command({ status, step, result_msg: message, exit_code: status === 'succeeded' ? 0 : 1 })
    const lines = 'Installed 1 package. 1 security update was not installed. Use Patch everything.\nInstalled: sec-a 1 -> 2.'

    it('for a success', async () => {
      const done = finished('installed', lines)
      mock.sendCommand.mockResolvedValue(done)
      mock.getCommand.mockResolvedValue(done)
      const user = userEvent.setup()
      renderWithProviders(<UpdateActions host={ready()} />)
      await user.click(screen.getByRole('button', { name: 'Security only' }))
      await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
      expect(await screen.findByTestId('security-result')).toHaveClass('whitespace-pre-line')
    })

    it('for a notice', async () => {
      const done = finished('installed_left_out', lines)
      mock.sendCommand.mockResolvedValue(done)
      mock.getCommand.mockResolvedValue(done)
      const user = userEvent.setup()
      renderWithProviders(<UpdateActions host={ready()} />)
      await user.click(screen.getByRole('button', { name: 'Security only' }))
      await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
      expect(await screen.findByTestId('security-result')).toHaveClass('whitespace-pre-line')
    })

    it('for a failure', async () => {
      const failed = finished('verify_failed', 'Failed: the result differs from the plan: sec-a.\nInstalled: sec-a 1 -> 2.', 'failed')
      mock.sendCommand.mockResolvedValue(failed)
      mock.getCommand.mockResolvedValue(failed)
      const user = userEvent.setup()
      renderWithProviders(<UpdateActions host={ready()} />)
      await user.click(screen.getByRole('button', { name: 'Security only' }))
      await user.click(await screen.findByRole('button', { name: 'Install security updates' }))
      expect(await screen.findByRole('alert')).toHaveClass('whitespace-pre-line')
    })
  })
})
