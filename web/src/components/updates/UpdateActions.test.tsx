import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { makeTestQueryClient, renderWithProviders } from '../../test/renderWithProviders'
import { FLEET_UPDATES_KEY } from '../../hooks/useFleetUpdates'
import { ApiError } from '../../api/errors'
import { host } from '../../test/fleetUpdatesFixtures'
import { UpdateActions } from './UpdateActions'
import type { UpdateHost } from '../../types/models'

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

describe('[PATCH-DASH-001 AC-025] Check now is sent at once, with no parameters and no confirmation (FR-026)', () => {
  it('sends os_check_updates with empty params on one click and opens no dialog', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(mock.sendCommand).toHaveBeenCalledExactlyOnceWith('dev-a', 'os_check_updates', {})
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('says it installs nothing', () => {
    renderWithProviders(<UpdateActions host={available()} />)
    expect(screen.getByText('Refreshes the package lists. Installs nothing.')).toBeInTheDocument()
  })

  it('does not send a second command while the first is running', async () => {
    const user = userEvent.setup()
    renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    await waitFor(() => expect(screen.getByRole('button', { name: /Checking/ })).toBeDisabled())
    expect(mock.sendCommand).toHaveBeenCalledTimes(1)
  })
})

describe('[PATCH-DASH-001 AC-026] (FR-027) a refusal is shown in plain words, by the server\'s own text', () => {
  it('shows the server message under a button that is marked unavailable and sends nothing when pressed', async () => {
    const user = userEvent.setup()
    const refused = available({ actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_check_too_soon', message: 'Checked recently. Try again in 6 minutes.', retry_after_s: 360 } } })
    renderWithProviders(<UpdateActions host={refused} />)
    const button = screen.getByRole('button', { name: 'Check now' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription('Checked recently. Try again in 6 minutes.')
    await user.click(button)
    expect(mock.sendCommand).not.toHaveBeenCalled()
  })

  it('stays reachable by keyboard so the reason can be found', async () => {
    const user = userEvent.setup()
    const refused = available({ actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_patching_off', message: 'Patching is turned off on this agent (commands.allow_patching: false).' } } })
    renderWithProviders(<UpdateActions host={refused} />)
    await user.tab()
    expect(screen.getByRole('button', { name: 'Check now' })).toHaveFocus()
  })

  it('writes plain words from the code when the answer has no message, never the code itself', () => {
    const refused = available({ actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_agent_too_old' } } })
    renderWithProviders(<UpdateActions host={refused} />)
    expect(screen.getByTestId('check-now-reason')).toHaveTextContent('The agent must be updated to use this action.')
    expect(screen.queryByText(/refused_/)).toBeNull()
  })

  it('shows an unknown code as a generic sentence, not as the code', () => {
    const refused = available({ actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_something_new' } } })
    renderWithProviders(<UpdateActions host={refused} />)
    expect(screen.getByTestId('check-now-reason')).toHaveTextContent('This action cannot be started on this host right now.')
  })

  it('shows the refusal of the command endpoint when the page was out of date', async () => {
    const user = userEvent.setup()
    mock.sendCommand.mockRejectedValue(new ApiError(429, 'Checked recently. Try again in 3 minutes.', 'refused_check_too_soon', { retry_after_s: 180 }))
    renderWithProviders(<UpdateActions host={available()} />)
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Checked recently. Try again in 3 minutes.')
  })

  it('renders server text as text, never as HTML', () => {
    const refused = available({ actions: { security_only: { available: false }, selected: { available: false }, check: { available: false, code: 'refused_busy', message: '<img src=x onerror=alert(1)> busy' } } })
    const { container } = renderWithProviders(<UpdateActions host={refused} />)
    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByTestId('check-now-reason')).toHaveTextContent('<img src=x onerror=alert(1)> busy')
  })
})

describe('[PATCH-DASH-001 AC-041] automatic patching is named next to Check now', () => {
  it('shows the sentence when the host has automatic patching on', () => {
    renderWithProviders(<UpdateActions host={available({ auto_patch: true })} />)
    expect(screen.getByTestId('check-now-autopatch-note')).toHaveTextContent('Automatic patching is on for this host.')
  })

  it('shows no sentence when it is off', () => {
    renderWithProviders(<UpdateActions host={available({ auto_patch: false })} />)
    expect(screen.queryByTestId('check-now-autopatch-note')).toBeNull()
  })
})

describe('[PATCH-DASH-001 AC-025] what happens after Check now ends or is refused', () => {
  it('asks for the fleet answer again when the server refused, so the page shows the new state', async () => {
    const user = userEvent.setup()
    const queryClient = makeTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    mock.sendCommand.mockRejectedValue(new ApiError(429, 'Checked recently. Try again in 3 minutes.', 'refused_check_too_soon'))
    renderWithProviders(<UpdateActions host={available()} />, { queryClient })
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(invalidate).toHaveBeenCalledWith({ queryKey: [FLEET_UPDATES_KEY] })
  })

  it('shows the progress of the command without a link to an activity page, and the button returns when it ended', async () => {
    const user = userEvent.setup()
    const queryClient = makeTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    mock.sendCommand.mockResolvedValue(command({ id: 'cmd-9' }))
    mock.getCommand.mockResolvedValue(command({ id: 'cmd-9', status: 'succeeded', result_msg: 'Lists refreshed, nothing installed.' }))
    renderWithProviders(<UpdateActions host={available()} />, { queryClient })
    await user.click(screen.getByRole('button', { name: 'Check now' }))
    expect(await screen.findByText('Lists refreshed, nothing installed.')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /View steps and output/ })).toBeNull()
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check now' })).toBeEnabled())
    expect(mock.getCommand).toHaveBeenCalledWith('dev-a', 'cmd-9')
    expect(invalidate).toHaveBeenCalledWith({ queryKey: [FLEET_UPDATES_KEY] })
  })
})
