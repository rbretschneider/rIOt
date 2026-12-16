import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import OSIcon from './OSIcon'

describe('[DEVICE-OS-001] OSIcon', () => {
  it.each([
    ['linux', 'debian 13.8', 'Linux: debian 13.8'],
    ['macos', 'darwin 15.6.1', 'macOS: darwin 15.6.1'],
    ['windows', undefined, 'Windows'],
  ] as const)('names %s for screen readers and in the tooltip', (os_family, os_name, label) => {
    render(<OSIcon device={{ os_family, os_name }} />)
    expect(screen.getByRole('img', { name: label })).toBeInTheDocument()
    expect(screen.getByTitle(label)).toBeInTheDocument()
  })

  it('shows a dash when the OS is unknown', () => {
    render(<OSIcon device={{}} />)
    expect(screen.queryByRole('img')).toBeNull()
    expect(screen.getByTitle('Operating system not reported')).toHaveTextContent('-')
  })
})
