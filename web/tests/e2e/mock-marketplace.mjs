import { createHash } from 'node:crypto'
import { createServer } from 'node:http'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

const port = Number(process.env.E2E_MOCK_PORT || 4311)
const appOrigin = process.env.E2E_APP_ORIGIN || 'http://127.0.0.1:4321'
const landingFixtures = process.env.E2E_LANDING_FIXTURE_PATH
  ? JSON.parse(readFileSync(resolve(process.cwd(), process.env.E2E_LANDING_FIXTURE_PATH), 'utf8'))
  : undefined
const browserBase = landingFixtures?.browser_base ?? `${appOrigin}/marketplace`
const digest = `sha256:${'a'.repeat(64)}`
const hostileDescription = 'Deploy safely & review <script>alert("xss")</script>'
const inspectionDigest = `sha256:${'d'.repeat(64)}`
const primaryDigest = `sha256:${'e'.repeat(64)}`
const notesDigest = `sha256:${'f'.repeat(64)}`
const configDigest = `sha256:${'1'.repeat(64)}`
const primaryContent = '# Safe review\n\n[docs](https://example.com/docs)\n\nRun `agent-marketplace status` first.\n\n```sh\nagent-marketplace install example\n```\n\n![remote image](https://evil.invalid/pixel.png)\n\n<div>raw HTML</div>\n<script>alert("xss")</script>\n'
const notesContent = '# Additional notes\n\n<script>alert("support-xss")</script>\n'
const configContent = '{"html":"<script>escaped</script>"}'
const scopedTheme = {
  registry_id: 'team-tools', registry_slug: 'team-tools', kind: 'herdr-app/theme', name: 'midnight-theme',
  revision: `sha256:${'b'.repeat(64)}`, content_digest: `sha256:${'b'.repeat(64)}`,
  description: 'A curated Herdr theme.',
  published_evidence: {
    target_id: 'herdr-app', profile_revision: `sha256:${'1'.repeat(64)}`, package_revision: `sha256:${'2'.repeat(64)}`,
    verification: { outcome: 'not-configured', verified: false },
    manual_setup: ['Select the theme in Herdr app settings'],
    requires: [{ kind: 'herdr-app/mod', name: 'pane-switcher' }],
    findings: [{ code: 'executable-script', severity: 'warn', message: 'Review the shipped script.' }],
  },
}
const scopedThemeContent = JSON.stringify({ name: scopedTheme.name })
const scopedThemeContentDigest = `sha256:${createHash('sha256').update(scopedThemeContent).digest('hex')}`

const items = landingFixtures?.items ?? [
  {
    registry_id: 'team-tools',
    registry_slug: 'team-tools',
    kind: 'skill',
    name: 'secure-review',
    revision: digest,
    content_digest: digest,
    description: hostileDescription,
    metadata: { owner: 'platform' },
    installation_count: 7,
  },
  {
    registry_id: 'team-tools',
    registry_slug: 'team-tools',
    kind: 'command',
    name: 'deploy-preview',
    revision: `sha256:${'b'.repeat(64)}`,
    content_digest: `sha256:${'b'.repeat(64)}`,
    description: 'Deploy a preview environment.',
    availability: 'revoked',
  },
]
const longRelationsItem = {
  registry_id: 'team-tools',
  registry_slug: 'team-tools',
  kind: 'skill',
  name: 'long-relations',
  revision: `sha256:${'c'.repeat(64)}`,
  content_digest: `sha256:${'c'.repeat(64)}`,
  description: 'A detail-only resource for long relationship lists.',
}
const pluginItem = {
  registry_id: 'team-tools',
  registry_slug: 'team-tools',
  kind: 'plugin',
  name: 'golden-path',
  revision: `sha256:${'3'.repeat(64)}`,
  content_digest: `sha256:${'3'.repeat(64)}`,
  description: 'Automate team reviews.',
}
const pluginSearch = [pluginItem, { ...pluginItem, kind: 'skill', description: 'Independent golden-path skill.' }]

const registry = landingFixtures?.registries?.[0] ?? {
  id: 'team-tools',
  slug: 'team-tools',
  aliases: [],
  origins: ['https://example.invalid/team-tools.git'],
  ref: 'main',
  roots: [{ path: 'skills' }],
  acquisition: 'mirror',
  publisher: { name: 'Platform Team' },
  license: 'MIT',
  listed: true,
}
const registries = landingFixtures?.registries ?? [registry]

const registrySummaries = landingFixtures
  ? registries.map(({ id, slug }) => ({ id, slug }))
  : [
  { id: registry.id, slug: registry.slug },
  { id: 'community-tools', slug: 'community-tools' },
  { id: 'registry-with-an-extremely-long-name', slug: 'registry-with-an-extremely-long-name' },
  ...Array.from({ length: 37 }, (_, index) => {
    const number = String(index + 4).padStart(2, '0')
    return { id: `registry-${number}`, slug: `registry-${number}-platform-tools` }
  }),
]

const wellKnown = {
  instance_id: landingFixtures?.instance_id ?? 'e2e-marketplace',
  version: 'v4.0.0-e2e',
  canonical_url: landingFixtures?.canonical_url ?? appOrigin,
  api_base: `http://127.0.0.1:${port}/api/v1`,
  browser_base: browserBase,
  browser_latest_route_template: `${browserBase}/r/{registry}/{kind}/{name}`,
  browser_exact_route_template: `${browserBase}/r/{registry}/{kind}/{name}/revisions/{revision}`,
  api_versions: ['v1'],
  artifact_schema_versions: ['v1'],
  resource_kinds: ['skill', 'command', 'subagent', 'hook', 'mcpserver', 'collection', ...(!landingFixtures ? ['plugin'] : [])],
  acquisition_modes: ['index-only', 'mirror'],
  features: ['search', 'registry-history', 'inspection'],
}

function resource(item, contentDigest = item.content_digest, revocation, prerequisites = false) {
  const coordinate = { marketplace: 'e2e-marketplace', registry: item.registry_id, kind: item.kind, name: item.name }
  const reason = revocation?.reason ?? (revocation === undefined && item.name === 'deploy-preview' ? 'security review' : '')
  return {
    coordinate,
    content_digest: contentDigest,
    archive_digest: `sha256:${'c'.repeat(64)}`,
    license: 'MIT',
    description: item.description,
    ...(item.published_evidence ? { published_evidence: item.published_evidence } : {}),
    assessment: item.assessment
      ? { ...item.assessment, coordinate, content_digest: contentDigest }
      : {
          coordinate,
          content_digest: contentDigest,
          assessment_digest: `sha256:${'6'.repeat(64)}`,
          analyzer_version: 'e2e-analyzer-2',
          policy_digest: `sha256:${'7'.repeat(64)}`,
          decision: 'allow',
          findings: item.name === 'secure-review' ? [{ code: 'remote-reference', severity: 'warn', policy: 'network-policy', location: { path: 'SKILL.md', line: 1, column: 1, start_byte: 0, end_byte: 1 }, message: 'External reference requires review.' }] : [],
          inspection_manifest_digest: inspectionDigest,
          assessed_at: '2026-01-02T03:04:05Z',
          ...(item.name === 'secure-review' && contentDigest === digest ? { advisory_reports: [{ tool: 'skillspector', version: '2.13.6', status: 'partial', findings: [{ code: 'SC4', severity: 'high', summary: 'Dependency risk detected.', path: 'support/requirements.txt' }] }] } : {}),
        },
    occurrence: { coordinate, content_digest: contentDigest, commit: '8'.repeat(40), manifest_digest: `sha256:${'5'.repeat(64)}` },
    ...(item.name === 'secure-review' ? { source: { repository_url: 'https://github.com/Adyen/agent-skills.git', path: 'skills/secure-review/SKILL.md', commit: '8'.repeat(40) } } : {}),
    ...(reason ? { revocation: { kind: 'revision', target_id: contentDigest, reason, applied_at: '2026-01-03T03:04:05Z' } } : {}),
    ...(prerequisites ? {
      requires: [
        { kind: 'skill', name: 'base-checks', resolved: { registry: 'team-tools', kind: 'skill', name: 'base-checks' } },
        { kind: 'command', name: 'audit-export', registry: 'https://example.invalid/tools.git', path: 'commands/audit' },
        { kind: 'subagent', name: 'missing-helper' },
      ],
      required_by: [
        { registry: 'team-tools', kind: 'collection', name: 'security-starter' },
        { registry: `registry-${'w'.repeat(120)}`, kind: 'skill', name: 'lint-check' },
      ],
    } : {}),
  }
}

function sendJson(response, status, payload) {
  const body = JSON.stringify(payload)
  response.writeHead(status, {
    'Access-Control-Allow-Origin': appOrigin,
    'Access-Control-Allow-Methods': 'GET, OPTIONS',
    'Access-Control-Allow-Headers': 'content-type, X-Agent-Marketplace-Features, X-Agent-Marketplace-Plugins',
    'Content-Type': 'application/json; charset=utf-8',
    'Content-Length': Buffer.byteLength(body),
  })
  response.end(body)
}

function decodeSegment(value) {
  try {
    return decodeURIComponent(value)
  } catch {
    return ''
  }
}

function search(url, allowPlace, pluginAware) {
  const q = (url.searchParams.get('q') || '').trim().toLowerCase()
  const kind = url.searchParams.get('kind') || ''
  const registryIDs = url.searchParams.getAll('registry').map(value => value.trim()).filter(Boolean)
  const offset = Math.max(Number(url.searchParams.get('offset') || 0), 0)
  const limit = Math.min(Math.max(Number(url.searchParams.get('limit') || 12), 1), 100)
  const candidates = [
    ...items,
    ...(!landingFixtures && allowPlace && q === scopedTheme.name ? [scopedTheme] : []),
    ...(!landingFixtures && (q === pluginItem.name || kind === 'plugin') ? pluginSearch : []),
  ]
  const filtered = candidates.filter(item => {
    if (!pluginAware && item.kind === 'plugin') return false
    const matchesQuery = !q || `${item.name} ${item.description}`.toLowerCase().includes(q)
    return matchesQuery && (!kind || item.kind === kind) && (!registryIDs.length || registryIDs.includes(item.registry_id))
  })
  const sorted = url.searchParams.get('sort') === 'installations'
    ? [...filtered].sort((a, b) => (b.installation_count ?? 0) - (a.installation_count ?? 0))
    : filtered
  return { items: sorted.slice(offset, offset + limit), total: filtered.length, offset, limit }
}

const server = createServer((request, response) => {
  if (request.method === 'OPTIONS') {
    response.writeHead(204, {
      'Access-Control-Allow-Origin': appOrigin,
      'Access-Control-Allow-Methods': 'GET, OPTIONS',
      'Access-Control-Allow-Headers': 'content-type, X-Agent-Marketplace-Features, X-Agent-Marketplace-Plugins',
    })
    response.end()
    return
  }
  if (request.method !== 'GET') {
    sendJson(response, 405, { error: 'method not allowed' })
    return
  }

  const url = new URL(request.url || '/', `http://127.0.0.1:${port}`)
  const parts = url.pathname.split('/').filter(Boolean).map(decodeSegment)
  const allowPlace = request.headers['x-agent-marketplace-features'] === 'adapter-place-v1'
  const pluginAware = request.headers['x-agent-marketplace-plugins'] === '1'
  if (url.pathname === '/.well-known/agent-marketplace.json') {
    const resource_kinds = wellKnown.resource_kinds.filter(kind => pluginAware || kind !== 'plugin')
    return sendJson(response, 200, { ...wellKnown, resource_kinds })
  }
  if (parts.join('/') === 'api/v1/search') return sendJson(response, 200, search(url, allowPlace, pluginAware))
  if (parts.join('/') === 'api/v1/instance') return sendJson(response, 200, { id: 'e2e-operator', name: 'E2E Marketplace', canonical_url: landingFixtures?.canonical_url ?? appOrigin, version: 'v4.0.0-e2e' })
  if (parts.join('/') === 'api/v1/registries') return sendJson(response, 200, registrySummaries)
  if (parts.length === 4 && parts[0] === 'api' && parts[1] === 'v1' && parts[2] === 'registries') {
    const record = registries.find(candidate => candidate.id === parts[3])
    return record ? sendJson(response, 200, record) : sendJson(response, 404, { error: 'registry not found' })
  }
  if (parts.length === 5 && parts[0] === 'api' && parts[1] === 'v1' && parts[2] === 'registries' && parts[4] === 'history') {
    return registries.some(candidate => candidate.id === parts[3]) ? sendJson(response, 200, []) : sendJson(response, 404, { error: 'registry not found' })
  }
  if (parts.length >= 6 && parts[0] === 'api' && parts[1] === 'v1' && parts[2] === 'resources') {
    if (parts[3] === pluginItem.registry_id && parts[4] === pluginItem.kind && parts[5] === pluginItem.name) {
      const revoked = `sha256:${'4'.repeat(64)}`
      const blocked = `sha256:${'5'.repeat(64)}`
      const revisions = [pluginItem.content_digest, revoked, blocked].map(revision => {
        const detail = resource(pluginItem, revision, revision === revoked ? { reason: 'operator review' } : undefined)
        if (revision === blocked) detail.assessment.decision = 'reject'
        detail.plugin = {
          version: '1.0.0',
          members: [
            { kind: 'skill', name: 'package-skill' },
            { kind: 'subagent', name: 'package-agent' },
            { kind: 'command', name: 'package-command' },
            { kind: 'hook', name: 'package-hook' },
          ],
        }
        return detail
      })
      if (parts[6] === 'revisions' && !parts[7]) return sendJson(response, 200, revisions)
      const revision = revisions.find(detail => detail.content_digest === (parts[7] ?? pluginItem.content_digest))
      if (!revision) return sendJson(response, 404, { error: 'revision not found' })
      if (!parts[8]) return sendJson(response, 200, revision)
      if (parts[8] !== 'inspection' || revision.content_digest !== pluginItem.content_digest) return sendJson(response, 404, { error: 'inspection unavailable' })
      const content = JSON.stringify(revision.plugin)
      if (parts[9] === 'content' && (!parts[10] || parts[10] === primaryDigest)) return sendJson(response, 200, revision.plugin)
      if (parts[9]) return sendJson(response, 404, { error: 'content not found' })
      return sendJson(response, 200, { schema_version: 'v1', coordinate: revision.coordinate, revision_digest: revision.content_digest, primary_path: 'PLUGIN.json', files: [
        { path: 'PLUGIN.json', content_digest: primaryDigest, media_type: 'application/json', size: Buffer.byteLength(content), inspection_class: 'text' },
        { path: 'support/SKILL.md', content_digest: notesDigest, media_type: 'application/octet-stream', size: 13, inspection_class: 'metadata' },
      ] })
    }
    const scopedRequest = !landingFixtures
      && allowPlace
      && parts[3] === scopedTheme.registry_id
      && url.pathname.split('/')[5] === 'herdr-app%2Ftheme'
      && parts[5] === scopedTheme.name
    const item = scopedRequest
      ? scopedTheme
      : items.find(candidate => candidate.registry_id === parts[3] && candidate.kind === parts[4] && candidate.name === parts[5])
        ?? (parts[3] === longRelationsItem.registry_id && parts[4] === longRelationsItem.kind && parts[5] === longRelationsItem.name ? longRelationsItem : undefined)
    if (!item) return sendJson(response, 404, { error: 'resource not found' })
    const previousDigest = `sha256:${'9'.repeat(64)}`
    const requestedRevision = parts[6] === 'revisions' ? (parts[7] || item.content_digest) : item.content_digest
    if (parts[6] === 'revisions' && parts[7] === undefined) {
      return sendJson(response, 200, [resource(item), resource(item, previousDigest, item.name === 'secure-review' ? { reason: 'superseded policy' } : undefined)])
    }
    if (parts[6] === 'revisions' && ![item.content_digest, previousDigest].includes(requestedRevision)) return sendJson(response, 404, { error: 'revision not found' })
    if (parts[8] === 'inspection') {
      if (scopedRequest) {
        if (parts[9] === 'content') {
          if (parts[10] !== undefined && parts[10] !== scopedThemeContentDigest) return sendJson(response, 404, { error: 'content not found' })
          return sendJson(response, 200, { name: scopedTheme.name })
        }
        return sendJson(response, 200, {
          schema_version: 'v1',
          coordinate: { marketplace: 'e2e-marketplace', registry: scopedTheme.registry_id, kind: scopedTheme.kind, name: scopedTheme.name },
          revision_digest: requestedRevision,
          primary_path: 'ADAPTER-RESOURCE.json',
          files: [{ path: 'ADAPTER-RESOURCE.json', content_digest: scopedThemeContentDigest, media_type: 'application/json', size: Buffer.byteLength(scopedThemeContent), inspection_class: 'text' }],
        })
      }
      if (parts[9] === 'content') {
        if (parts[10] === notesDigest) {
          response.writeHead(200, { 'Access-Control-Allow-Origin': appOrigin, 'Content-Type': 'text/markdown', 'X-Content-Type-Options': 'nosniff' })
          return response.end(notesContent)
        }
        if (parts[10] === configDigest) {
          response.writeHead(200, { 'Access-Control-Allow-Origin': appOrigin, 'Content-Type': 'application/json', 'X-Content-Type-Options': 'nosniff' })
          return response.end(configContent)
        }
        response.writeHead(200, { 'Access-Control-Allow-Origin': appOrigin, 'Content-Type': 'text/markdown', 'X-Content-Type-Options': 'nosniff' })
        return response.end(primaryContent)
      }
      return sendJson(response, 200, { schema_version: 'v1', coordinate: { marketplace: 'e2e-marketplace', registry: item.registry_id, kind: item.kind, name: item.name }, revision_digest: requestedRevision, primary_path: 'SKILL.md', files: [
        { path: 'SKILL.md', content_digest: primaryDigest, media_type: 'text/markdown', size: Buffer.byteLength(primaryContent), inspection_class: 'text' },
        { path: 'support/notes.md', content_digest: notesDigest, media_type: 'text/markdown', size: Buffer.byteLength(notesContent), inspection_class: 'text' },
        { path: 'support/config.json', content_digest: configDigest, media_type: 'application/json', size: Buffer.byteLength(configContent), inspection_class: 'text' },
        { path: 'support/tool.bin', content_digest: `sha256:${'2'.repeat(64)}`, media_type: 'application/octet-stream', size: 4, inspection_class: 'metadata' },
      ] })
    }
    const revision = resource(item, requestedRevision, requestedRevision === previousDigest && item.name === 'secure-review' ? { reason: 'superseded policy' } : undefined, item.name === 'secure-review')
    if (parts[6] === undefined && item.name === longRelationsItem.name) {
      revision.requires = Array.from({ length: 257 }, (_, index) => {
        const name = `required-${String(index).padStart(3, '0')}`
        return { kind: 'skill', name, ...(index === 256 ? { resolved: { registry: 'team-tools', kind: 'skill', name } } : {}) }
      })
      revision.required_by = Array.from({ length: 257 }, (_, index) => ({
        registry: 'team-tools',
        kind: 'skill',
        name: `dependent-${String(index).padStart(3, '0')}`,
      }))
    }
    return sendJson(response, 200, revision)
  }
  sendJson(response, 404, { error: 'not found' })
})

server.listen(port, '127.0.0.1', () => {
  process.stdout.write(`Mock Marketplace listening on http://127.0.0.1:${port}\n`)
})
