import { describe, expect, it, vi } from 'vitest'
import { AdminError, adminDiff, adminLoginHref, createAdminApi, newAdminRegistry, restoreRegistrySettings } from '../../app/lib/admin'

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

describe('private admin transport', () => {
  it.each(['validate', 'apply'] as const)('%s sends the current registry ID for upserts without mutating the draft', async (operation) => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({ valid: true }))
    const registry = { ...newAdminRegistry(), id: 'edited-id' }
    const proposal = { action: 'upsert_registry' as const, registry_id: 'old-id', registry, reason: 'Create or restore settings' }
    await createAdminApi(fetcher)[operation](proposal, 1)
    expect(JSON.parse(fetcher.mock.calls[0]![1]!.body as string)).toMatchObject({ registry_id: 'edited-id', registry: { id: 'edited-id' } })
    expect(proposal.registry_id).toBe('old-id')
    await createAdminApi(fetcher)[operation]({ action: 'upsert_registry', registry, reason: 'Edit settings' }, 1)
    expect(JSON.parse(fetcher.mock.calls[1]![1]!.body as string).registry_id).toBe('edited-id')
  })

  it('sends same-origin no-store requests with explicit concurrency and CSRF headers', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ revision: 4 }))
    const proposal = { action: 'reindex' as const, registry_id: 'team', reason: 'retry acquisition' }
    await createAdminApi(fetcher).apply(proposal, 3)
    expect(fetcher).toHaveBeenCalledTimes(1)
    const [url, options] = fetcher.mock.calls[0]!
    expect(url).toBe('/api/v1/admin/changes')
    expect(options).toMatchObject({ method: 'POST', cache: 'no-store', credentials: 'same-origin', redirect: 'error', body: JSON.stringify(proposal) })
    expect(options?.headers).toMatchObject({ 'If-Match': '"3"', 'X-Marketplace-Admin': '1', 'Content-Type': 'application/json' })
    expect((options?.headers as Record<string, string>)['Idempotency-Key']).toMatch(/^[a-f\d-]{36}$/)
    expect(Object.keys(options?.headers || {})).not.toContain('Authorization')
  })

  it('reads source reviews and posts one evidence-bound resource action', async () => {
    const fetcher = vi.fn<typeof fetch>().mockImplementation(async () => json({ resources: [] }))
    const api = createAdminApi(fetcher)
    await api.resources('private-source')
    await api.moderateResource('private-source', 'skill', 'review', { action: 'accept', review_token: 'sha256:review' })
    expect(fetcher.mock.calls[0]?.[0]).toBe('/api/v1/admin/registries/private-source/resources')
    expect(fetcher.mock.calls[1]?.[0]).toBe('/api/v1/admin/registries/private-source/resources/skill/review/moderation')
    expect(fetcher.mock.calls[1]?.[1]).toMatchObject({
      method: 'POST',
      body: JSON.stringify({ action: 'accept', review_token: 'sha256:review' }),
      credentials: 'same-origin',
      cache: 'no-store',
    })
    expect(fetcher.mock.calls[1]?.[1]?.headers).toMatchObject({ 'X-Marketplace-Admin': '1', 'Content-Type': 'application/json' })
    expect(Object.keys(fetcher.mock.calls[1]?.[1]?.headers || {})).not.toContain('If-Match')
    expect(Object.keys(fetcher.mock.calls[1]?.[1]?.headers || {})).not.toContain('Idempotency-Key')
  })

  it.each([[401, 'unauthenticated'], [403, 'forbidden'], [409, 'revision_conflict'], [409, 'idempotency_conflict'], [422, 'invalid_configuration']])('never retries %s %s', async (status, code) => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ code, message: 'Rejected', fields: { reason: 'Required' } }, Number(status)))
    await expect(createAdminApi(fetcher).apply({ action: 'pause', registry_id: 'team', reason: 'pause' }, 1)).rejects.toMatchObject({ code, fields: { reason: 'Required' } })
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('never automatically replays an ambiguous network outcome', async () => {
    const fetcher = vi.fn<typeof fetch>().mockRejectedValue(new TypeError('Failed to fetch'))
    await expect(createAdminApi(fetcher).apply({ action: 'pause', reason: 'pause' }, 1)).rejects.toMatchObject({ code: 'network_error' })
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('does not treat SSO HTML as a successful response', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response('<html>SSO</html>', { headers: { 'Content-Type': 'text/html' } }))
    await expect(createAdminApi(fetcher).session()).rejects.toBeInstanceOf(AdminError)
    expect(fetcher).toHaveBeenCalledTimes(1)
  })

  it('never invokes a fetcher on the server', async () => {
    const fetcher = vi.fn<typeof fetch>()
    vi.stubGlobal('window', undefined)
    try { await expect(createAdminApi(fetcher).session()).rejects.toMatchObject({ code: 'client_only' }); expect(fetcher).not.toHaveBeenCalled() }
    finally { vi.unstubAllGlobals() }
  })
})

describe('review and historical restoration', () => {
  it('restores only settings while retaining current identity history and lifecycle', () => {
    const current = { ...newAdminRegistry(), id: 'stable-id', slug: 'current', aliases: ['old'], historical_origins: ['https://old.example/r'], lifecycle: 'withdrawn', paused: true, withdrawn: true, retired: false, generation: 9, non_license_overrides: { max_files: 99 } }
    const previous = { ...newAdminRegistry(), id: 'stable-id', slug: 'previous', origin: 'https://git.example/repo', aliases: [], lifecycle: 'active', generation: 1, non_license_overrides: { max_files: 1 } }
    const restored = restoreRegistrySettings(current, previous)
    expect(restored).toMatchObject({ id: 'stable-id', slug: 'previous', origin: 'https://git.example/repo', aliases: ['old'], historical_origins: ['https://old.example/r'], lifecycle: 'withdrawn', paused: true, withdrawn: true, retired: false, generation: 9, non_license_overrides: { max_files: 99 } })
    expect([restored.paused, restored.withdrawn, restored.retired]).toEqual([true, true, false])
    restored.aliases?.push('new')
    expect(current.aliases).toEqual(['old'])
    expect(previous.lifecycle).toBe('active')
  })

  it('shows additions, removals and changed values without unchanged noise', () => {
    expect(adminDiff({ ref: 'main', removed: 'old', equal: 4 }, { ref: 'v2', added: true, equal: 4 })).toEqual([
      { field: 'added', before: 'Not set', after: 'true' },
      { field: 'ref', before: '"main"', after: '"v2"' },
      { field: 'removed', before: '"old"', after: 'Not set' },
    ])
  })
})

describe('admin sign-in and sign-out', () => {
  it('builds a login href only for validated admin paths', () => {
    expect(adminLoginHref('/marketplace/admin')).toBe(`/api/v1/admin/auth/login?next=${encodeURIComponent('/marketplace/admin')}`)
    expect(adminLoginHref('/marketplace/admin/registries/team/configuration')).toBe(`/api/v1/admin/auth/login?next=${encodeURIComponent('/marketplace/admin/registries/team/configuration')}`)
    for (const next of ['https://evil.test', '//evil.test', '/other', '/marketplace/adminx', '/marketplace/admin/../x', '/marketplace/admin/%2e%2e', '/marketplace/admin?x=1', '/marketplace/admin#x', '/marketplace/admin\\x']) {
      expect(adminLoginHref(next)).toBe(`/api/v1/admin/auth/login?next=${encodeURIComponent('/marketplace/admin')}`)
    }
  })

  it('rejects control characters and byte-overlong destinations', () => {
    const parse = (href: string) => new URL(href, 'http://marketplace.test').searchParams.get('next')
    for (const next of [
      `/marketplace/admin/x${'\x00'}y`,
      `/marketplace/admin/x${'\x07'}y`,
      `/marketplace/admin/x${'\x1f'}y`,
      `/marketplace/admin/x${'\x7f'}y`,
      `/marketplace/admin/${'a'.repeat(2030)}`,
      `/marketplace/admin/${'é'.repeat(1015)}`,
    ]) {
      expect(parse(adminLoginHref(next)), JSON.stringify(next.slice(0, 40))).toBe('/marketplace/admin')
    }
    for (const next of [`/marketplace/admin/${'a'.repeat(2029)}`, `/marketplace/admin/${'é'.repeat(1014)}x`]) {
      expect(parse(adminLoginHref(next))).toBe(next)
    }
  })

  it('sends logout as a protected same-origin POST without If-Match or idempotency key', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ code: 'signed_out' }))
    await createAdminApi(fetcher).logout()
    const [url, options] = fetcher.mock.calls[0]!
    expect(url).toBe('/api/v1/admin/auth/logout')
    expect(options).toMatchObject({ method: 'POST', credentials: 'same-origin', cache: 'no-store', redirect: 'error', body: '{}' })
    expect(options?.headers).toMatchObject({ 'X-Marketplace-Admin': '1', 'Content-Type': 'application/json' })
    expect(Object.keys(options?.headers || {})).not.toContain('If-Match')
    expect(Object.keys(options?.headers || {})).not.toContain('Idempotency-Key')
  })

  it('never retries logout', async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(json({ code: 'unauthenticated', message: 'x' }, 401))
    await expect(createAdminApi(fetcher).logout()).rejects.toMatchObject({ code: 'unauthenticated' })
    expect(fetcher).toHaveBeenCalledTimes(1)
  })
})
