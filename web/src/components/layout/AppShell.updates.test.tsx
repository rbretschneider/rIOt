import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import { renderWithProviders } from '../../test/renderWithProviders'
import { AppShell } from './AppShell'

describe('[PATCH-DASH-001 AC-019] Updates is reachable from the navigation under Infrastructure', () => {
  const render = (route: string, dockerEnabled = true) =>
    renderWithProviders(
      <AppShell dockerEnabled={dockerEnabled}>
        <h1>Content</h1>
      </AppShell>,
      { route },
    )

  it('has an Updates link to /updates in the Infrastructure group, after Devices', () => {
    render('/')
    const nav = screen.getByRole('navigation', { name: 'Application' })
    const link = within(nav).getByRole('link', { name: 'Updates' })
    expect(link).toHaveAttribute('href', '/updates')
    const infrastructure = within(nav).getByText('Infrastructure').parentElement!
    const labels = within(infrastructure).getAllByRole('link').map(l => l.textContent)
    expect(labels).toEqual(['Overview', 'Devices', 'Updates'])
  })

  it('marks Updates as the current page on /updates, and nothing else', () => {
    render('/updates')
    const nav = screen.getByRole('navigation', { name: 'Application' })
    const current = within(nav).getAllByRole('link').filter(l => l.getAttribute('aria-current') === 'page')
    expect(current).toHaveLength(1)
    expect(current[0]).toHaveTextContent('Updates')
  })

  it('keeps the link when Docker is turned off', () => {
    render('/updates', false)
    expect(screen.getByRole('link', { name: 'Updates' })).toBeInTheDocument()
  })

  it('does not take over the Devices item on /updates', () => {
    render('/updates')
    expect(screen.getByRole('link', { name: 'Devices' })).not.toHaveAttribute('aria-current')
  })
})
