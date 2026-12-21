import { describe, expect, it } from 'vitest'
import { apiPath, createMarketplaceApi, devApiProxyTargets, isRasterMediaType, isResourceKind, normalizeApiBase, resourceInspectionContentPath, resourceInspectionPath, resourcePath, resourceRevisionPath, resourceRevisionsPath, selectMarketplaceApiBase, selectMarketplaceFetcher, selectMarketplacePublicApiBase, serializeSearchQuery, registryHistoryPath, registryPath, wellKnownPath } from '../../app/lib/api'
import { RESOURCE_KINDS } from '../../app/types/marketplace'
import { ApiValidationError, MAX_ASSESSMENT_FINDINGS, MAX_RESOURCE_REVISION_ENTRIES, MAX_REGISTRY_HISTORY_ENTRIES, normalizeInspectionManifest, normalizeMarketplace, normalizeResourceRevision, normalizeResourceRevisions, normalizeSearchResult, normalizeRegistry, normalizeRegistryHistory, normalizeRegistrySummaries, normalizeWellKnown } from '../../app/lib/validation'
import type { ApiFetcher, FetchOptions, SearchParams } from '../../app/types/marketplace'

function revisionPayload(contentDigest: string, overrides: Record<string, unknown> = {}) {
  const coordinate = { marketplace: 'marketplace', registry: 'team/tools', kind: 'skill', name: 'code review' }
  return {
    coordinate,
    content_digest: contentDigest,
    assessment: {
      coordinate, content_digest: contentDigest, assessment_digest: 'sha256:' + '1'.repeat(64), analyzer_version: 'analyzer-v2',
      policy_digest: 'sha256:' + '2'.repeat(64), decision: 'allow', findings: [], inspection_manifest_digest: 'sha256:' + '3'.repeat(64), assessed_at: '2026-01-02T03:04:05Z',
    },
    occurrence: { coordinate, content_digest: contentDigest, commit: 'a'.repeat(40), manifest_digest: 'sha256:' + '4'.repeat(64) },
    ...overrides,
  }
}

const params: SearchParams = {
  q: 'code review & deploy',
  kind: 'skill',
  registry: ['team/tools', 'community'],
  offset: 24,
  limit: 24,
}

describe('Marketplace API URL handling', () => {
  it('requires the running version in Marketplace metadata', () => {
    expect(normalizeMarketplace({ id: 'market', name: 'Marketplace', canonical_url: 'https://market.example', version: 'v4.0.0' })).toMatchObject({ version: 'v4.0.0' })
    expect(() => normalizeMarketplace({ id: 'market', name: 'Marketplace', canonical_url: 'https://market.example' })).toThrow(/version/)

    const discovery = {
      instance_id: 'market', canonical_url: 'https://market.example', api_base: '/api/v1', version: 'v4.0.0',
      api_versions: ['v1'], artifact_schema_versions: ['v1'], resource_kinds: ['skill'], acquisition_modes: ['mirror'], features: [],
    }
    expect(normalizeWellKnown(discovery)).toMatchObject({ version: 'v4.0.0' })
    const { version: _version, ...missingVersion } = discovery
    expect(() => normalizeWellKnown(missingVersion)).toThrow(/version/)
  })

  it('validates the canonical resource kinds', () => {
    for (const kind of RESOURCE_KINDS) expect(isResourceKind(kind)).toBe(true)
    expect(isResourceKind('mcp')).toBe(false)
    expect(isResourceKind('rule')).toBe(false)
  })

  it.each([
    ['/', ''],
    ['/api/v1', '/api/v1'],
    ['/api/v1/', '/api/v1'],
    ['https://market.example/api/v1/', 'https://market.example/api/v1'],
  ])('normalizes %s to %s', (input, output) => {
    expect(normalizeApiBase(input)).toBe(output)
  })

  it('does not duplicate the OpenAPI server prefix', () => {
    expect(apiPath('/api/v1', '/search')).toBe('/api/v1/search')
    expect(apiPath('/', '/search')).toBe('/api/v1/search')
    expect(apiPath('https://market.example/api/v1', '/search')).toBe('https://market.example/api/v1/search')
    expect(wellKnownPath('/api/v1')).toBe('/.well-known/agent-marketplace.json')
  })

  it('serializes supported search filters and pagination', () => {
    expect(serializeSearchQuery(params)).toEqual({
      q: 'code review & deploy',
      kind: 'skill',
      registry: ['team/tools', 'community'],
      offset: 24,
      limit: 24,
      sort: 'installations',
    })
  })

  it('always requests installation ordering for browser searches', () => {
    for (const p of [
      { q: '', kind: '', registry: [], offset: 0, limit: 25 },
      { q: 'review', kind: '', registry: [], offset: 0, limit: 25 },
      { q: '', kind: '', registry: [], offset: 50, limit: 25 },
    ] as SearchParams[]) {
      expect(serializeSearchQuery(p).sort).toBe('installations')
    }
  })

  it.each(['//evil.example', 'ftp://evil.example', 'https://user:pass@evil.example', 'https://market.example?x=1', 'https://market.example#x', '/api/v1?x=1', '/api/\u0000'])('bounds malformed API bases: %s', value => {
    expect(normalizeApiBase(value)).toBe('')
  })

  it('keeps the internal API base server-only', () => {
    expect(selectMarketplaceApiBase(true, '/', 'http://api:8080')).toBe('http://api:8080')
    expect(selectMarketplaceApiBase(false, '/', 'http://api:8080')).toBe('/')
    expect(selectMarketplaceApiBase(true, '/', '')).toBe('/')
  })

  it('routes an absolute development API base through the same-origin proxy', () => {
    expect(selectMarketplacePublicApiBase(true, 'http://localhost:8081')).toBe('/')
    expect(selectMarketplacePublicApiBase(false, 'https://api.example')).toBe('https://api.example')
    expect(selectMarketplacePublicApiBase(true, '/')).toBe('/')
    expect(devApiProxyTargets('https://market.example/prefix')).toEqual({
      api: 'https://market.example/prefix/api/v1',
      wellKnown: 'https://market.example/prefix/.well-known/agent-marketplace.json',
    })
    expect(devApiProxyTargets('https://market.example/prefix/api/v1')).toEqual({
      api: 'https://market.example/prefix/api/v1',
      wellKnown: 'https://market.example/prefix/.well-known/agent-marketplace.json',
    })
    expect(devApiProxyTargets('https://market.example/prefix?token=secret')).toBeNull()
  })

  it('uses request-bound fetch only for SSR relative API bases', () => {
    const requestFetcher: ApiFetcher = async <T>() => 'request' as T
    const clientFetcher: ApiFetcher = async <T>() => 'client' as T
    expect(selectMarketplaceFetcher(true, '/', requestFetcher, clientFetcher)).toBe(requestFetcher)
    expect(selectMarketplaceFetcher(true, 'https://api.example', requestFetcher, clientFetcher)).toBe(clientFetcher)
    expect(selectMarketplaceFetcher(false, '/', requestFetcher, clientFetcher)).toBe(clientFetcher)
  })

  it('builds the documented encoded resource route and validates API payloads', async () => {
    const digest = 'sha256:' + 'b'.repeat(64)
    expect(resourcePath('/api/v1', 'team/tools', 'skill', 'code review')).toBe('/api/v1/resources/team%2Ftools/skill/code%20review')
    expect(resourceRevisionPath('/api/v1', 'team/tools', 'skill', 'code review', digest)).toBe('/api/v1/resources/team%2Ftools/skill/code%20review/revisions/sha256%3A' + 'b'.repeat(64))
    const api = createMarketplaceApi(async () => revisionPayload(digest))
    await expect(api.getResource('team/tools', 'skill', 'code review')).resolves.toMatchObject({ content_digest: digest })
  })

  it('lists bounded exact revisions and preserves revocation metadata', async () => {
    const latestDigest = 'sha256:' + 'a'.repeat(64)
    const revokedDigest = 'sha256:' + 'b'.repeat(64)
    expect(resourceRevisionsPath('/api/v1', 'team/tools', 'skill', 'code review')).toBe('/api/v1/resources/team%2Ftools/skill/code%20review/revisions')
    const latest = revisionPayload(latestDigest)
    const payload = [
      { ...latest, assessment: { ...latest.assessment, findings: [{ code: 'review', severity: 'warn' }] } },
      revisionPayload(revokedDigest, { revocation: { kind: 'revision', target_id: revokedDigest, reason: 'policy', applied_at: '2026-01-03T03:04:05Z' } }),
    ]
    const api = createMarketplaceApi(async request => request.endsWith('/revisions') ? payload : payload[0])
    const revisions = await api.listResourceRevisions('team/tools', 'skill', 'code review')
    expect(revisions).toMatchObject([
      { content_digest: latestDigest },
      { content_digest: revokedDigest, revocation: { reason: 'policy' } },
    ])
    expect(revisions[0]?.assessment.findings).toBeUndefined()
    expect(() => normalizeResourceRevisions(Array.from({ length: MAX_RESOURCE_REVISION_ENTRIES + 1 }, () => payload[0]), { kind: 'skill', name: 'code review' })).toThrow(/at most 100 entries/)
  })

  it('builds registry discovery paths and validates registry/history payloads', async () => {
    expect(registryPath('/api/v1', 'team/tools')).toBe('/api/v1/registries/team%2Ftools')
    expect(registryHistoryPath('/api/v1', 'team/tools')).toBe('/api/v1/registries/team%2Ftools/history')

    const registryPayload = {
      id: 'registry-id',
      slug: 'team-tools',
      aliases: ['old-team-tools'],
      origins: ['https://git.example/team/tools.git'],
      ref: 'main',
      roots: [{ path: 'skills', source_harness: 'factory' }],
      acquisition: 'mirror',
      publisher: { name: '<publisher>', url: '<not-a-link>' },
      license: 'MIT',
      listed: true,
    }
    const historyPayload = [{
      registry_id: 'registry-id',
      ref: 'main',
      roots: [{ path: 'skills', source_harness: 'factory' }],
      commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
      registry_revision_manifest_digest: 'sha256:' + 'a'.repeat(64),
      acquisition: 'mirror',
      occurred_at: '2026-01-02T03:04:05Z',
    }]
    const registrySummaries = [{ id: 'registry-id', slug: 'team-tools' }]
    const api = createMarketplaceApi(async request => request.endsWith('/history') ? historyPayload : request.endsWith('/registries') ? registrySummaries : registryPayload)
    await expect(api.listRegistries()).resolves.toEqual(registrySummaries)
    await expect(api.getRegistry('team/tools')).resolves.toMatchObject({ slug: 'team-tools', publisher: { name: '<publisher>' } })
    await expect(api.getRegistryHistory('team/tools')).resolves.toMatchObject([{ commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' }])
    expect(() => normalizeRegistrySummaries([{ id: '', slug: 'team-tools' }])).toThrow(ApiValidationError)
  })

  it('accepts only canonical registry occurrence fields and digests', () => {
    const base = {
      registry_id: 'registry-id', ref: 'main', roots: [{ path: 'skills', source_harness: 'factory' }], registry_revision_manifest_digest: 'sha256:' + 'b'.repeat(64), acquisition: 'index-only', occurred_at: '2026-01-02T03:04:05Z',
    }
    const commit = 'c'.repeat(40)
    expect(normalizeRegistryHistory([{ ...base, commit }])[0].commit).toBe(commit)
    expect(() => normalizeRegistryHistory([{ ...base, commit: 'go-commit' }])).toThrow(/canonical Git commit/)
    expect(() => normalizeRegistryHistory([{ ...base, revision_commit: 'legacy-commit' }])).toThrow(/revision_commit.*unsupported/)
    expect(() => normalizeRegistryHistory([{ ...base, commit, revision_commit: 'legacy-commit' }])).toThrow(/revision_commit.*unsupported/)
    expect(() => normalizeRegistryHistory([{ ...base, commit, registry_revision_manifest_digest: 'sha256:manifest123' }])).toThrow(/SHA-256 digest/)
    expect(() => normalizeRegistryHistory([{ ...base, commit, acquisition: 'index' }])).toThrow(/unsupported/)
    expect(() => normalizeRegistryHistory(Array.from({ length: MAX_REGISTRY_HISTORY_ENTRIES + 1 }, () => ({ ...base, commit })))).toThrow(/at most 1000 entries/)
  })

  it('bounds hostile registry metadata and history fields', () => {
    expect(() => normalizeRegistry({ id: 'id', slug: 'slug', origins: ['x'.repeat(4097)], ref: 'main', roots: [], acquisition: 'mirror', listed: true })).toThrow(ApiValidationError)
    expect(() => normalizeRegistryHistory([{ registry_id: 'id', ref: 'main', commit: '<script>', registry_revision_manifest_digest: 'digest', acquisition: 'mirror', occurred_at: 'not-a-date' }])).toThrow(ApiValidationError)
  })

  it('rejects a revision response whose digest or coordinate differs from the request', async () => {
    const requestedDigest = 'sha256:' + 'd'.repeat(64)
    const returnedDigest = 'sha256:' + 'e'.repeat(64)
    const api = createMarketplaceApi(async () => revisionPayload(returnedDigest))

    await expect(api.getResourceRevision('team/tools', 'skill', 'code review', requestedDigest)).rejects.toThrow(/does not match requested digest/)

    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest), { registryId: 'other-registry', kind: 'skill', name: 'code review', contentDigest: requestedDigest })).toThrow(/coordinate.registry does not match/)

    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest, { coordinate: { registry: 'team/tools', kind: 'skill', name: 'code review' } }))).toThrow(/coordinate.marketplace/)
    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest, { archive_digest: 'sha256:archive' }))).toThrow(/archive_digest.*SHA-256 digest/)
    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest, { coordinate: { marketplace: 'marketplace', registry: 'team/tools', kind: 'rule', name: 'code review' } }))).toThrow(/coordinate.kind is unsupported/)
    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest, { acquisition: 'index' }))).toThrow(/acquisition is unsupported/)
    expect(() => normalizeResourceRevision(revisionPayload(requestedDigest, { findings: [] }))).toThrow(/findings is unsupported/)
    expect(() => normalizeResourceRevision({ coordinate: revisionPayload(requestedDigest).coordinate, content_digest: requestedDigest })).toThrow(/assessment must be an object/)
    const mismatched = revisionPayload(requestedDigest)
    mismatched.assessment.content_digest = returnedDigest
    expect(() => normalizeResourceRevision(mismatched)).toThrow(/assessment.content_digest does not match/)
  })

  // spec: marketplace-web-ui/readers-can-compare-tool-reports
  it('retains advisory reports when normalizing exact resource revisions', () => {
    const digest = 'sha256:' + 'a'.repeat(64)
    const base = revisionPayload(digest)
    const advisoryReports = [{
      tool: 'skillspector',
      version: '2.13.6',
      status: 'partial',
      findings: [{ code: 'SC4', severity: 'high', summary: 'Dependency risk detected.', path: 'support/requirements.txt' }],
    }]

    const normalized = normalizeResourceRevision({
      ...base,
      assessment: { ...base.assessment, advisory_reports: advisoryReports },
    })
    expect(normalized.assessment.advisory_reports).toEqual(advisoryReports)
    expect(() => normalizeResourceRevision({
      ...base,
      assessment: { ...base.assessment, advisory_reports: [{ ...advisoryReports[0], status: 'unknown' }] },
    })).toThrow(/assessment\.advisory_reports\[0\]\.status is unsupported/)
  })

  it('accepts the analyzer finding budget and rejects larger responses', () => {
    const digest = 'sha256:' + 'a'.repeat(64)
    const base = revisionPayload(digest)
    const finding = { code: 'review', severity: 'warn', message: 'Review this file.' }
    const atLimit = {
      ...base,
      assessment: { ...base.assessment, findings: Array.from({ length: MAX_ASSESSMENT_FINDINGS }, () => finding) },
    }

    expect(normalizeResourceRevision(atLimit).assessment.findings).toHaveLength(MAX_ASSESSMENT_FINDINGS)
    expect(() => normalizeResourceRevision({
      ...atLimit,
      assessment: { ...atLimit.assessment, findings: [...atLimit.assessment.findings, finding] },
    })).toThrow(/assessment\.findings must be a bounded array of at most 1000 entries/)
  })

  it('preserves optional source provenance on detail and revision-list payloads', () => {
    const digest = 'sha256:' + 'a'.repeat(64)
    const source = { repository_url: 'https://github.com/Adyen/agent-skills.git', path: 'skills/review/SKILL.md', commit: 'b'.repeat(40) }
    expect(normalizeResourceRevision(revisionPayload(digest, { source })).source).toEqual(source)
    expect(normalizeResourceRevisions([revisionPayload(digest, { source })], { kind: 'skill', name: 'code review' })[0]?.source).toEqual(source)
    expect(normalizeResourceRevision(revisionPayload(digest)).source).toBeUndefined()
    expect(() => normalizeResourceRevision(revisionPayload(digest, { source: 'github.com/Adyen/agent-skills' }))).toThrow(ApiValidationError)
    expect(() => normalizeResourceRevision(revisionPayload(digest, { source: { repository_url: source.repository_url, commit: source.commit } }))).toThrow(ApiValidationError)
    expect(() => normalizeResourceRevision(revisionPayload(digest, { source: { ...source, commit: 'main' } }))).toThrow(ApiValidationError)
  })

  it('selects text and raster response handling for inspection content', async () => {
    expect(isRasterMediaType('image/png')).toBe(true)
    expect(isRasterMediaType('application/json')).toBe(false)
    const calls: Array<{ request: string; responseType?: string }> = []
    const api = createMarketplaceApi(async <T>(request: string, options?: { responseType?: string }) => {
      calls.push({ request, responseType: options?.responseType })
      return 'body' as T
    }, '/api/v1')
    await api.getResourceInspectionContent('registry', 'skill', 'review', 'sha256:' + 'a'.repeat(64), 'application/json')
    await api.getResourceInspectionFile('registry', 'skill', 'review', 'sha256:' + 'a'.repeat(64), 'sha256:' + 'b'.repeat(64), 'image/png')
    expect(calls.map(call => call.responseType)).toEqual(['text', 'blob'])
  })

  it('builds exact inspection paths and validates bounded projection metadata', async () => {
    const digest = 'sha256:' + 'f'.repeat(64)
    expect(resourceInspectionPath('/api/v1', 'registry', 'skill', 'review', digest)).toBe('/api/v1/resources/registry/skill/review/revisions/sha256%3A' + 'f'.repeat(64) + '/inspection')
    expect(resourceInspectionContentPath('/api/v1', 'registry', 'skill', 'review', digest)).toContain('/inspection/content')
    const payload = {
      schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'skill', name: 'review' }, revision_digest: digest, primary_path: 'SKILL.md',
      files: [{ path: 'SKILL.md', content_digest: digest, media_type: 'text/markdown', size: 10, inspection_class: 'text' }],
    }
    const api = createMarketplaceApi(async () => payload)
    await expect(api.getResourceInspection('registry', 'skill', 'review', digest)).resolves.toMatchObject({ primary_path: 'SKILL.md' })
    expect(() => normalizeInspectionManifest({ ...payload, files: [{ ...payload.files[0], media_type: 'text/plain' }] })).toThrow(/primary media policy/)
    expect(() => normalizeInspectionManifest({ ...payload, files: [{ ...payload.files[0] }, { ...payload.files[0], path: 'support/COMMAND.md' }] })).toThrow(/path is not canonical/)
    expect(() => normalizeInspectionManifest({ ...payload, findings: [{ code: 'warn', severity: 'warn' }] })).toThrow(/findings are unsupported/)
  })

  describe('scoped package inspection', () => {
    const revision = `sha256:${'f'.repeat(64)}`
    const scoped = { registry: 'registry', kind: 'herdr-app/theme', name: 'midnight-theme' } as const
    const ordinary = { registry: 'registry', kind: 'skill', name: 'review' } as const
    const makeManifest = (coordinate = scoped as typeof scoped | typeof ordinary, primaryPath = 'ADAPTER-RESOURCE.json') => ({
      schema_version: 'v1', coordinate: { marketplace: 'marketplace', ...coordinate }, revision_digest: revision, primary_path: primaryPath,
      files: [{ path: primaryPath, content_digest: revision, media_type: 'application/json', size: 25, inspection_class: 'text' }],
    })
    const manifest = makeManifest()
    const expected = { ...scoped, contentDigest: revision }

    it.each([
      ['a target profile', { coordinate: { ...manifest.coordinate, kind: 'adapter' } }, /inspection kind is unsupported/],
      ['a noncanonical primary path', { primary_path: 'SKILL.md', files: [{ ...manifest.files[0], path: 'SKILL.md' }] }, /inspection primary path is invalid/],
      ['a noncanonical primary media type', { files: [{ ...manifest.files[0], media_type: 'text/markdown' }] }, /primary media policy is not canonical/],
      ['a different scoped kind', { coordinate: { ...manifest.coordinate, kind: 'herdr-app/mod' } }, /coordinate.kind does not match/],
      ['a different name', { coordinate: { ...manifest.coordinate, name: 'other-theme' } }, /coordinate.name does not match/],
    ])('rejects %s even if the rest of the scoped manifest is valid', (_label, overrides, message) => {
      expect(() => normalizeInspectionManifest({ ...manifest, ...overrides }, expected)).toThrow(message)
    })

    it('opts into each scoped inspection read without changing ordinary reads', async () => {
      const calls: Array<{ request: string, options?: FetchOptions }> = []
      const fetcher: ApiFetcher = async <T>(request: string, options?: FetchOptions) => {
        calls.push({ request, options })
        if (!request.endsWith('/inspection')) return 'body' as T
        if (request.includes('/herdr-app%2Ftheme/')) return manifest as T
        const baseManifest = makeManifest(ordinary, 'SKILL.md')
        baseManifest.files[0]!.media_type = 'text/markdown'
        return baseManifest as T
      }
      const api = createMarketplaceApi(fetcher, '/api/v1')
      for (const { registry, kind, name } of [scoped, ordinary]) {
        await expect(api.getResourceInspection(registry, kind, name, revision)).resolves.toMatchObject({ coordinate: { kind, name }, primary_path: kind === 'skill' ? 'SKILL.md' : 'ADAPTER-RESOURCE.json' })
        await api.getResourceInspectionContent(registry, kind, name, revision)
        await api.getResourceInspectionFile(registry, kind, name, revision, revision)
      }
      const feature = { 'X-Agent-Marketplace-Features': 'adapter-place-v1' }
      expect(calls.map(({ options }) => options?.headers)).toEqual([feature, feature, feature, undefined, undefined, undefined])
    })
  })

  it('accepts API-only well-known metadata without browser templates', () => {
    const metadata = normalizeWellKnown({
      instance_id: 'api-only', version: 'v4.0.0', canonical_url: 'https://api.example', api_base: '/api/v1',
      api_versions: ['v1'], artifact_schema_versions: ['v1'], resource_kinds: ['skill'],
      acquisition_modes: ['mirror'], features: [],
    })
    expect(metadata.browser_base).toBeUndefined()
    expect(metadata.browser_latest_route_template).toBeUndefined()
    expect(metadata.browser_exact_route_template).toBeUndefined()
    expect(() => normalizeWellKnown({
      instance_id: 'partial', version: 'v4.0.0', canonical_url: 'https://api.example', api_base: '/api/v1', browser_base: 'https://web.example',
      api_versions: ['v1'], artifact_schema_versions: ['v1'], resource_kinds: ['skill'], acquisition_modes: ['mirror'], features: [],
    })).toThrow(/browser fields must be provided together/)
    expect(() => normalizeWellKnown({
      instance_id: 'mismatch', version: 'v4.0.0', canonical_url: 'https://api.example', api_base: '/api/v1', browser_base: 'https://web.example',
      browser_latest_route_template: 'https://other.example/r/{registry}/{kind}/{name}', browser_exact_route_template: 'https://web.example/r/{registry}/{kind}/{name}/revisions/{revision}',
      api_versions: ['v1'], artifact_schema_versions: ['v1'], resource_kinds: ['skill'], acquisition_modes: ['mirror'], features: [],
    })).toThrow(/route templates do not match/)
  })

  it('turns malformed discovery payloads into bounded validation errors', () => {
    expect(() => normalizeWellKnown({ instance_id: 'x' })).toThrow(ApiValidationError)
    expect(() => normalizeWellKnown({ instance_id: 'x', version: 'v4.0.0', canonical_url: 'https://example.com', api_base: '/api/v1', browser_base: 'https://example.com', browser_latest_route_template: 'https://example.com/r/{registry}/{kind}/{name}', browser_exact_route_template: 'https://example.com/r/{registry}/{kind}/{name}/revisions/{revision}', api_versions: [], artifact_schema_versions: ['v1'], resource_kinds: ['skill'], acquisition_modes: ['mirror'], features: [] })).toThrow(/api_versions must not be empty/)
    expect(() => normalizeSearchResult({ items: [{ name: '<unbounded>' }], total: 0, offset: 0, limit: 10 })).toThrow(ApiValidationError)
    expect(() => normalizeSearchResult({ items: [{ registry_id: 'registry', kind: 'skill', name: 'review', revision: 'refs/heads/main', content_digest: 'sha256:' + 'a'.repeat(64) }], total: 1, offset: 0, limit: 10 })).toThrow(/revision.*SHA-256 digest/)
    expect(() => normalizeRegistry({ id: 'id', slug: 'slug', origins: ['https://example.com/repo'], ref: 'main', roots: [], acquisition: 'mirror', listed: true })).toThrow(/roots must not be empty/)
    expect(() => normalizeSearchResult({ items: [], total: -1, offset: 0, limit: 10 })).toThrow(/bounded non-negative integer/)
  })
})

describe('search result availability', () => {
  const digest = 'sha256:' + 'a'.repeat(64)
  const search = (availability?: unknown) => normalizeSearchResult({
    items: [{ registry_id: 'registry', kind: 'skill', name: 'review', revision: digest, content_digest: digest, ...(availability === undefined ? {} : { availability }) }],
    total: 1,
    offset: 0,
    limit: 10,
  })

  it('keeps every availability value this client understands', () => {
    for (const value of ['available', 'blocked', 'revoked']) {
      expect(search(value).items[0]?.availability).toBe(value)
    }
  })

  it('leaves availability absent when the server does not report it', () => {
    expect(search().items[0]?.availability).toBeUndefined()
  })

  it('drops an availability value a newer server may add instead of failing the response', () => {
    const result = search('quarantined')
    expect(result.items[0]?.availability).toBeUndefined()
    expect(result.items[0]?.name).toBe('review')
  })

  it('rejects a malformed non-string availability', () => {
    expect(() => search(7)).toThrow(ApiValidationError)
  })
})

// spec: marketplace-browser/browser-displays-counts-while-preserving-filtered-pagination
describe('search result installation counts', () => {
  const digest = 'sha256:' + 'a'.repeat(64)
  const search = (count?: unknown) => normalizeSearchResult({
    items: [{ registry_id: 'registry', kind: 'skill', name: 'review', revision: digest, content_digest: digest, ...(count === undefined ? {} : { installation_count: count }) }],
    total: 1,
    offset: 0,
    limit: 10,
  })

  it('preserves absent, zero, and positive counts distinctly', () => {
    expect(search().items[0]?.installation_count).toBeUndefined()
    expect(search(0).items[0]?.installation_count).toBe(0)
    expect(search(7).items[0]?.installation_count).toBe(7)
  })

  it.each([-1, 1.5, '3', null, {}])('rejects a malformed installation count: %s', value => {
    expect(() => search(value)).toThrow(ApiValidationError)
  })

  it('accepts counts above the default integer bound but rejects unsafe integers', () => {
    expect(search(1_000_000_001).items[0]?.installation_count).toBe(1_000_000_001)
    expect(() => search(Number.MAX_SAFE_INTEGER + 1)).toThrow(ApiValidationError)
  })
})

describe('resource revision prerequisites', () => {
  const digest = 'sha256:' + 'a'.repeat(64)
  const requires = [
    { kind: 'skill', name: 'lint', resolved: { registry: 'team-tools', kind: 'skill', name: 'lint' } },
    { kind: 'command', name: 'fmt', registry: 'upstream/tools', path: 'commands/fmt' },
    { kind: 'subagent', name: 'helper' },
  ]
  const requiredBy = [{ registry: 'team-tools', kind: 'collection', name: 'bundle' }]

  // spec: marketplace-web-ui/requires-entries-carry-one-badge-each
  it('carries requires entries with every optional field through normalization', () => {
    expect(normalizeResourceRevision(revisionPayload(digest, { requires })).requires).toEqual(requires)
  })

  // spec: marketplace-web-ui/required-by-shows-dependents-none-or-unknown
  it('carries required_by relations through normalization', () => {
    expect(normalizeResourceRevision(revisionPayload(digest, { requires: [], required_by: requiredBy })).required_by).toEqual(requiredBy)
  })

  // spec: marketplace-web-ui/absent-prerequisite-data-shows-no-sections
  it('keeps absent fields absent and empty arrays empty', () => {
    const absent = normalizeResourceRevision(revisionPayload(digest))
    expect(absent.requires).toBeUndefined()
    expect(absent.required_by).toBeUndefined()
    const empty = normalizeResourceRevision(revisionPayload(digest, { requires: [], required_by: [] }))
    expect(empty.requires).toEqual([])
    expect(empty.required_by).toEqual([])
  })

  it.each([
    ['an unsupported requirement kind', { requires: [{ kind: 'collection', name: 'bundle' }] }, /requires\[0\]\.kind is unsupported/],
    ['a requirement without a name', { requires: [{ kind: 'skill' }] }, /requires\[0\]\.name/],
    ['a non-array requires value', { requires: 'lint' }, /requires must be an array/],
    ['a non-array required_by value', { required_by: 'lint' }, /required_by must be an array/],
    ['a resolved relation without a registry', { requires: [{ kind: 'skill', name: 'lint', resolved: { kind: 'skill', name: 'lint' } }] }, /requires\[0\]\.resolved\.registry/],
    ['a dependent without a kind', { required_by: [{ registry: 'team-tools', name: 'bundle' }] }, /required_by\[0\]\.kind/],
  ])('rejects %s', (_label, overrides, error) => {
    expect(() => normalizeResourceRevision(revisionPayload(digest, overrides))).toThrow(error)
  })

  it('validates the complete plugin inventory independently of the findings limit', () => {
    const revision = revisionPayload(digest)
    revision.coordinate.kind = 'plugin'
    const members = Array.from({ length: 1001 }, (_, index) => ({ kind: 'mcpserver', name: `server-${index}` }))
    const payload = { ...revision, plugin: { members } }
    expect(normalizeResourceRevision(payload).plugin?.members.at(-1)?.name).toBe('server-1000')
    members.push({ kind: 'collection', name: 'invalid' })
    expect(() => normalizeResourceRevision(payload)).toThrow(/plugin member.kind is unsupported/)
  })

  it('normalizes complete prerequisite and dependent lists beyond the former client cap', () => {
    const requirements = Array.from({ length: 257 }, (_, index) => ({ kind: 'skill', name: `required-${index}` }))
    const requiredBy = Array.from({ length: 257 }, (_, index) => ({ registry: `registry-${index}`, kind: 'skill', name: `dependent-${index}` }))
    const normalized256 = normalizeResourceRevision(revisionPayload(digest, { requires: requirements.slice(0, 256), required_by: requiredBy.slice(0, 256) }))
    expect(normalized256.requires).toHaveLength(256)
    expect(normalized256.required_by).toHaveLength(256)
    const normalized = normalizeResourceRevision(revisionPayload(digest, { requires: requirements, required_by: requiredBy }))
    expect(normalized.requires).toHaveLength(257)
    expect(normalized.required_by).toHaveLength(257)

    const malformedRequirement = [...requirements, { kind: 'collection', name: 'unsupported' }]
    const malformedDependent = [...requiredBy, { registry: 'registry-last', kind: 'unsupported', name: 'invalid' }]
    expect(() => normalizeResourceRevision(revisionPayload(digest, { requires: malformedRequirement }))).toThrow(/requires\[257\]\.kind is unsupported/)
    expect(() => normalizeResourceRevision(revisionPayload(digest, { required_by: malformedDependent }))).toThrow(/required_by\[257\]\.kind is unsupported/)
  })
})
