import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

describe('[PATCH-DASH-001 AC-017] getFleetUpdates', () => {
  const originalFetch = globalThis.fetch

  beforeEach(() => {
    vi.restoreAllMocks()
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  async function getApi() {
    return (await import('./client')).api
  }

  it('asks for the whole fleet with the session cookie', async () => {
    const body = { generated_at: '2026-12-15T12:00:00Z', hosts: [] }
    globalThis.fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: () => Promise.resolve(body) })
    const api = await getApi()
    await expect(api.getFleetUpdates()).resolves.toEqual(body)
    expect(fetch).toHaveBeenCalledWith('/api/v1/fleet/updates', { credentials: 'same-origin' })
  })

  it('limits the answer to one device and encodes its ID', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({ ok: true, status: 200, json: () => Promise.resolve({ generated_at: '', hosts: [] }) })
    const api = await getApi()
    await api.getFleetUpdates('a b&c=d')
    expect(fetch).toHaveBeenCalledWith('/api/v1/fleet/updates?device=a%20b%26c%3Dd', { credentials: 'same-origin' })
  })

  it('throws on a server error and never returns an empty answer', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({ ok: false, status: 500, statusText: 'Internal Server Error', json: () => Promise.resolve({}) })
    const api = await getApi()
    await expect(api.getFleetUpdates()).rejects.toMatchObject({ status: 500 })
  })

  it('throws not-found for an unknown device', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({ ok: false, status: 404, statusText: 'Not Found', json: () => Promise.resolve({ code: 'device_not_found' }) })
    const api = await getApi()
    await expect(api.getFleetUpdates('ghost')).rejects.toMatchObject({ status: 404 })
  })
})

describe('[PATCH-DASH-001 AC-026] sendCommand keeps the code and the wait of a refusal', () => {
  const originalFetch = globalThis.fetch
  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  it('carries the refusal code and Retry-After in the error, and posts no parameters', async () => {
    globalThis.fetch = vi.fn().mockResolvedValue({
      ok: false, status: 429, headers: new Headers({ 'Retry-After': '180' }),
      json: () => Promise.resolve({ error: 'Checked recently. Try again in 3 minutes.', code: 'refused_check_too_soon' }),
    })
    const { api } = await import('./client')
    await expect(api.sendCommand('dev-1', 'os_check_updates', {})).rejects.toMatchObject({
      status: 429, code: 'refused_check_too_soon', message: 'Checked recently. Try again in 3 minutes.', detail: { retry_after_s: 180 },
    })
    const [, init] = vi.mocked(fetch).mock.calls[0]
    expect(JSON.parse(String((init as RequestInit).body))).toEqual({ action: 'os_check_updates', params: {} })
  })
})
