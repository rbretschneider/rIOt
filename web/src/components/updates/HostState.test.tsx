import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { HostStateBadge, HostStateDetails, HostStatusText } from './HostState'
import { TestProviders } from '../../test/renderWithProviders'
import { NOW, cantTellHost, daysAgo, host, item, notSupportedHost, upToDateHost } from '../../test/fleetUpdatesFixtures'
import type { ReactElement } from 'react'

const view = (ui: ReactElement) => render(<TestProviders timeZone={{ now: () => NOW }}>{ui}</TestProviders>)

describe('[PATCH-DASH-001 AC-009] the state pill', () => {
  it('says "Up to date" only for a Known host with nothing outdated', () => {
    view(<HostStateBadge host={upToDateHost('a')} />)
    expect(screen.getByText('Up to date')).toBeInTheDocument()
  })

  it('says "Known" for a Known host with an outdated item, never "Up to date"', () => {
    view(<HostStateBadge host={host('a', { items: [item({ id: 'agent', type: 'agent', name: 'rIOt agent' })] })} />)
    expect(screen.getByText('Known')).toBeInTheDocument()
    expect(screen.queryByText('Up to date')).toBeNull()
  })

  it('says "Can\'t tell" and gives a tooltip that explains it', () => {
    view(<HostStateBadge host={cantTellHost('a', ['no_data'])} />)
    expect(screen.getByText("Can't tell").parentElement).toHaveAttribute('title', expect.stringContaining('cannot say whether this host is up to date'))
  })

  it('says "Not supported"', () => {
    view(<HostStateBadge host={notSupportedHost('a')} />)
    expect(screen.getByText('Not supported')).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-005] the age of the report and of the lists is visible and marked old', () => {
  it('writes both ages in words with the exact time as a tooltip, and marks old ones', () => {
    view(<HostStateDetails host={cantTellHost('a', ['report_old', 'list_age_old'], { updates_at: daysAgo(2), lists_refreshed_at: daysAgo(9) })} />)
    const report = screen.getByText('Last report 2 days ago (old)')
    expect(report.tagName).toBe('TIME')
    expect(report).toHaveAttribute('dateTime', new Date(NOW - 2 * 86_400_000).toISOString())
    expect(report.getAttribute('title')).toMatch(/2026-12-13/)
    expect(screen.getByText('Package lists refreshed 9 days ago (old)')).toBeInTheDocument()
  })

  it('does not mark fresh ages as old', () => {
    view(<HostStateDetails host={upToDateHost('a')} />)
    expect(screen.getByText('Last report 5 minutes ago')).toBeInTheDocument()
    expect(screen.queryByText(/\(old\)/)).toBeNull()
  })

  it('says when there is no list age or no report', () => {
    view(<HostStateDetails host={cantTellHost('a', ['no_data', 'list_age_unknown'], { updates_at: null, lists_refreshed_at: null })} />)
    expect(screen.getByText('No report received')).toBeInTheDocument()
    expect(screen.getByText('Package list age not reported')).toBeInTheDocument()
  })

  it('shows a time that lies ahead of the clock as such, not as a negative age', () => {
    view(<HostStateDetails host={cantTellHost('a', ['list_age_future'], { lists_refreshed_at: new Date(NOW + 3_600_000).toISOString() })} />)
    expect(screen.getByText(/Package lists refreshed at a time that is ahead of the clock/)).toBeInTheDocument()
  })

  it('shows times in the 12-hour display when that is the preference', () => {
    render(
      <TestProviders timeZone={{ now: () => NOW, storage: { getItem: k => (k === 'riot-time-zone' ? 'UTC' : k === 'riot-hour-cycle' ? '12h' : null), setItem: () => {} } }}>
        <HostStateDetails host={upToDateHost('a')} />
      </TestProviders>,
    )
    expect(screen.getByText('Last report 5 minutes ago').getAttribute('title')).toMatch(/11:55(:00)?\s?AM/)
  })
})

describe('[PATCH-DASH-001 AC-008] all reasons are shown, one sentence each', () => {
  it('joins them with a middle dot', () => {
    view(<HostStatusText host={cantTellHost('a', ['lists_stale', 'check_failed'])} />)
    expect(screen.getByText('Package lists out of date · Package check failed')).toBeInTheDocument()
  })

  it('gives the Not supported sentence in the details block, and no ages', () => {
    view(<HostStateDetails host={notSupportedHost('a')} />)
    expect(screen.getByTestId('host-state-details')).toHaveTextContent('Not supported: rIOt does not collect package updates on this system')
    expect(screen.queryByText(/Last report/)).toBeNull()
  })
})
