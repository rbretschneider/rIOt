import { describe, expect, it } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import DataTable from './DataTable'

type Row = { id: string; name: string; header?: boolean }

const rows: Row[] = [
  { id: 'h1', name: 'alpha', header: true },
  { id: 'r1', name: 'curl' },
  { id: 'r2', name: 'vim' },
]

const columns = [
  { key: 'name', title: 'Name', width: 200, render: (r: Row) => r.name },
  { key: 'id', title: 'ID', width: 100, render: (r: Row) => r.id },
]

describe('[PATCH-DASH-001 AC-015] DataTable full-width rows for group headers and status lines', () => {
  it('draws one cell that spans every column for a row that asks for it', () => {
    render(<DataTable rows={rows} columns={columns} rowKey={r => r.id} fullRow={r => (r.header ? <b>Group {r.name}</b> : undefined)} />)
    const header = screen.getByRole('row', { name: 'Group alpha' })
    const cells = header.querySelectorAll('td')
    expect(cells).toHaveLength(1)
    expect(cells[0]).toHaveAttribute('colspan', '2')
  })

  it('draws the normal cells for every other row', () => {
    render(<DataTable rows={rows} columns={columns} rowKey={r => r.id} fullRow={r => (r.header ? 'Group' : undefined)} />)
    const row = screen.getByRole('row', { name: /curl/ })
    expect(row.querySelectorAll('td')).toHaveLength(2)
    expect(within(row).getByText('r1')).toBeInTheDocument()
  })

  it('changes nothing for a caller that does not pass the prop', () => {
    render(<DataTable rows={rows} columns={columns} rowKey={r => r.id} />)
    for (const row of screen.getAllByRole('row').slice(1)) expect(row.querySelectorAll('td')).toHaveLength(2)
  })

  it('names the grid when asked to', () => {
    render(<DataTable rows={rows} columns={columns} rowKey={r => r.id} ariaLabel="Outdated items" />)
    expect(screen.getByRole('grid', { name: 'Outdated items' })).toBeInTheDocument()
  })
})

describe('[PATCH-DASH-001 AC-056] the scrolling area uses the repository scrollbar class', () => {
  it('has scrollbar-thin on the element that scrolls', () => {
    render(<DataTable rows={rows} columns={columns} rowKey={r => r.id} />)
    const scroller = screen.getByRole('grid').parentElement!
    expect(scroller).toHaveClass('overflow-auto', 'scrollbar-thin')
  })

  it('draws only a window of a long list', () => {
    const many: Row[] = Array.from({ length: 2000 }, (_, i) => ({ id: `r${i}`, name: `item ${i}` }))
    render(<DataTable rows={many} columns={columns} rowKey={r => r.id} />)
    const drawn = screen.getAllByRole('row').length - 1
    expect(drawn).toBeGreaterThan(0)
    expect(drawn).toBeLessThanOrEqual(200)
  })
})
