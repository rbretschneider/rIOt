import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import SecurityScoreModal from './SecurityScoreModal'
import { SECURITY_MODE_LABEL } from '../utils/patchFlow'
import type { SecurityScoreResult } from '../types/models'

const score: SecurityScoreResult = {
  overall_score: 60,
  max_score: 100,
  grade: 'C',
  evaluated_at: '2026-12-15T11:00:00Z',
  categories: [
    {
      category: 'patching',
      label: 'Patching',
      score: 5,
      max_score: 20,
      findings: [
        { id: 'no-security-updates', category: 'patching', severity: 'warning', title: 'Pending security updates', description: '3 pending', remediation: 'Apply', weight: 10, passed: false },
        { id: 'pending-updates-low', category: 'patching', severity: 'info', title: 'Pending updates', description: '9 pending', remediation: 'Apply', weight: 5, passed: false },
      ],
    },
  ],
}

describe('[PATCH-DASH-001 AC-035] the old security mode is never labelled "Security only"', () => {
  it('reads "Upgrade without adding packages (not security-only)"', () => {
    expect(SECURITY_MODE_LABEL).toBe('Upgrade without adding packages (not security-only)')
    render(<SecurityScoreModal score={score} onClose={() => {}} canCommand onRunCommand={() => {}} />)
    expect(screen.getByRole('button', { name: SECURITY_MODE_LABEL })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Security only$/i })).toBeNull()
    expect(screen.queryByText('Patch Now')).toBeNull()
  })

  it('still sends the old mode when it is confirmed, and says in the confirmation that it is not security-only', async () => {
    const run = vi.fn()
    render(<SecurityScoreModal score={score} onClose={() => {}} canCommand onRunCommand={run} />)
    await userEvent.click(screen.getByRole('button', { name: SECURITY_MODE_LABEL }))
    expect(screen.getByText(/It is not security-only/)).toBeInTheDocument()
    expect(
      screen.getByText(/This upgrades installed packages without adding new ones\./),
      'the first sentence of the old-mode confirmation',
    ).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Yes' }))
    expect(run).toHaveBeenCalledWith('os_update', { mode: 'security' })
  })

  it('does not say it installs only security updates', () => {
    render(<SecurityScoreModal score={score} onClose={() => {}} canCommand onRunCommand={() => {}} />)
    expect(screen.queryByText(/install pending security updates/)).toBeNull()
  })

  it('keeps the full-system button as it was', async () => {
    const run = vi.fn()
    render(<SecurityScoreModal score={score} onClose={() => {}} canCommand onRunCommand={run} />)
    await userEvent.click(screen.getByRole('button', { name: 'Update All' }))
    await userEvent.click(screen.getByRole('button', { name: 'Yes' }))
    expect(run).toHaveBeenCalledWith('os_update', { mode: 'full' })
  })
})
