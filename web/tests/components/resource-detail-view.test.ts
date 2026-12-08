import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ResourceDetailView from '../../app/components/ResourceDetailView.vue'

import ResourceFingerprint from '../../app/components/ResourceFingerprint.vue'
import CommandBlock from '../../app/components/CommandBlock.vue'

const stubs = {
  // Rendered for real: it is derived from untrusted digest input.
  ResourceFingerprint,
  RegistryOverview: defineComponent({ setup: () => () => h('section', 'Registry details') }),
  // Rendered for real: it decides whether the command is shown at all.
  CommandBlock,
  NuxtLink: defineComponent({ props: { to: { type: [String, Object], default: '' } }, setup(props, { attrs, slots }) { return () => h('a', { ...attrs, href: String(props.to) }, slots.default?.()) } }),
  UIcon: defineComponent({ setup: () => () => h('span') }),
  UBadge: defineComponent({ setup(_, { attrs, slots }) { return () => h('span', attrs, slots.default?.()) } }),
  UButton: defineComponent({ setup(_, { attrs, slots }) { return () => h('button', attrs, slots.default?.()) } }),
}

const digest = 'sha256:' + 'c'.repeat(64)

const coordinate = { marketplace: 'marketplace', registry: 'team/tools', kind: 'skill' as const, name: 'review' }
const assessmentBase = {
  coordinate,
  content_digest: digest,
  assessment_digest: 'sha256:' + '1'.repeat(64),
  analyzer_version: 'analyzer-v2',
  policy_digest: 'sha256:' + '2'.repeat(64),
  decision: 'allow' as const,
  inspection_manifest_digest: 'sha256:' + '3'.repeat(64),
  assessed_at: '2026-01-02T03:04:05Z',
}
const occurrence = { coordinate, content_digest: digest, commit: 'a'.repeat(40), manifest_digest: 'sha256:' + '4'.repeat(64) }
const source = { repository_url: 'https://github.com/Adyen/agent-skills.git', path: 'skills/review/SKILL.md', commit: 'b'.repeat(40) }
const revocation = { kind: 'revision' as const, target_id: digest, reason: 'security', applied_at: '2026-01-03T03:04:05Z' }
const resource = {
  coordinate,
  content_digest: digest,
  archive_digest: 'sha256:' + 'a'.repeat(64),
  license: 'Apache-2.0',
  assessment: { ...assessmentBase, findings: [{ code: 'metadata-check', severity: 'low', policy: 'content-policy', message: '<script>not markup</script>' }] },
  occurrence,
}

describe('ResourceDetailView', () => {
  beforeEach(() => {
    vi.stubGlobal('useRuntimeConfig', () => ({ public: { docsEnabled: false } }))
  })
  afterEach(() => { vi.unstubAllGlobals() })

  // spec: marketplace-web-ui/marketplace-links-to-locally-hosted-documentation-when-enabled
  it.each([
    [false, 'https://agent-marketplace.io/docs'],
    [true, '/docs/'],
  ])('uses the configured documentation destination for CLI setup (%s)', (docsEnabled, destination) => {
    vi.stubGlobal('useRuntimeConfig', () => ({ public: { docsEnabled } }))
    const wrapper = mount(ResourceDetailView, {
      props: { resource, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example/marketplace/' },
      global: { stubs },
    })
    expect(wrapper.get('a[aria-label="Set up CLI (opens in a new tab)"]').attributes('href')).toBe(destination)
    wrapper.unmount()
  })

  // spec: marketplace-web-ui/skill-and-command-detail-titles-use-the-slash-motif
  // spec: marketplace-web-ui/other-resource-detail-titles-remain-unprefixed
  it('prefixes only skill and command detail titles with the decorative slash', () => {
    for (const [kind, prefixed] of [
      ['skill', true],
      ['command', true],
      ['subagent', false],
      ['hook', false],
      ['mcpserver', false],
      ['collection', false],
    ] as const) {
      const wrapper = mount(ResourceDetailView, {
        props: {
          resource: { ...resource, coordinate: { ...coordinate, kind } },
          registry: 'team-tools', kind, name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        },
        global: { stubs },
      })

      expect(wrapper.get('h1').text()).toBe(prefixed ? '/review' : 'review')
      if (prefixed) {
        const slash = wrapper.get('[data-testid="resource-title-slash"]')
        expect(slash.text()).toBe('/')
        expect(slash.attributes('aria-hidden')).toBe('true')
        expect(slash.classes()).toContain('am-brand-slash')
        expect(slash.classes()).toContain('am-brand-slash--title')
      }
      else {
        expect(wrapper.find('[data-testid="resource-title-slash"]').exists()).toBe(false)
      }
    }
  })

  // spec: marketplace-web-ui/installable-resource-exposes-compact-actions
  it('prioritizes identity, installation, and default content before tabbed supporting details', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'team/tools', kind: 'skill', name: 'review' }, revision_digest: digest, primary_path: 'SKILL.md',
          files: [{ path: 'SKILL.md', content_digest: digest, media_type: 'text/markdown', size: 10, inspection_class: 'text' }],
        },
        primaryContent: '# Review\n\nResource instructions.',
        revisions: [resource],
      },
      global: { stubs },
    })

    expect(wrapper.get('h1').text()).toBe('/review')
    expect(wrapper.find('[data-testid="revision-summary"]').exists()).toBe(false)
    const revisionRow = wrapper.get('[data-testid="revision-row"]')
    expect(revisionRow.get('[data-testid="revision-label"]').text()).toBe('Revision (latest)')
    expect(revisionRow.get('[data-testid="revision-id"]').text()).toBe('c'.repeat(12))
    expect(revisionRow.find('[data-testid="scanned-group"]').exists()).toBe(false)
    expect(revisionRow.find('[data-testid="source-group"]').exists()).toBe(false)
    expect(revisionRow.get('button[aria-label^="Copy revision"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="installation-panel"]').text()).not.toContain('exact version')
    expect(wrapper.get('#installation-heading').text()).toBe('Install')
    expect(wrapper.get('button[aria-label^="Copy pinned CLI"]').text()).toBe('Copy')
    expect(wrapper.find('button[aria-label^="Copy detail URL"]').exists()).toBe(false)
    expect(wrapper.get('button[aria-label^="Copy revision"]').exists()).toBe(true)
    const setupLink = wrapper.get('a[href="https://agent-marketplace.io/docs"]')
    expect(setupLink.text()).toBe('Set up CLI')
    expect(setupLink.attributes('target')).toBe('_blank')
    expect(setupLink.attributes('rel')).toContain('noopener')
    expect(setupLink.attributes('aria-label')).toContain('opens in a new tab')

    const installPosition = wrapper.html().indexOf('data-testid="installation-panel"')
    const tabsPosition = wrapper.html().indexOf('role="tablist"')
    const contentPosition = wrapper.html().indexOf('data-testid="safe-markdown"')
    expect(installPosition).toBeLessThan(tabsPosition)
    expect(tabsPosition).toBeLessThan(contentPosition)

    const tabs = wrapper.findAll('[role="tab"]')
    expect(tabs.map(tab => tab.text())).toEqual(['Content', 'Security', 'Revisions', 'Registry', 'Technical details'])
    expect(tabs[0]?.attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[data-testid="safe-markdown"]').text()).toContain('Resource instructions.')
    expect(wrapper.find('[aria-labelledby="security-tab"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('security finding')

    await tabs[1]!.trigger('click')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('metadata-check')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Scanned Jan 2, 2026')
    expect(wrapper.find('[data-testid="safe-markdown"]').exists()).toBe(false)
  })

  // spec: marketplace-web-ui/forge-hosted-source-links-to-the-pinned-resource-file
  it('shows a GitHub source as the first header item linked to the pinned file', () => {
    const wrapper = mount(ResourceDetailView, {
      props: { resource: { ...resource, source }, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example' },
      global: { stubs },
    })

    const revisionRow = wrapper.get('[data-testid="revision-row"]')
    expect(revisionRow.element.firstElementChild?.getAttribute('data-testid')).toBe('source-group')
    expect(revisionRow.get('[data-testid="source-label"]').text()).toBe('Source')
    const link = revisionRow.get('[data-testid="source-link"]')
    expect(link.attributes('href')).toBe(`https://github.com/Adyen/agent-skills/blob/${source.commit}/skills/review/SKILL.md`)
    expect(link.attributes('target')).toBe('_blank')
    expect(link.attributes('rel')).toBe('noopener noreferrer')
    expect(link.text()).toBe('Adyen/agent-skills')
    expect(link.attributes('aria-label')).toBe('View source of review in Adyen/agent-skills (opens in a new tab)')
    expect(revisionRow.get('[data-testid="source-path"]').text()).toBe('skills/review/SKILL.md')
    expect(revisionRow.get('[data-testid="source-path"]').attributes('title')).toBe('skills/review/SKILL.md')
  })

  // spec: marketplace-web-ui/other-host-source-links-to-the-repository
  it('links a source on another host to its repository and still shows the path', () => {
    const wrapper = mount(ResourceDetailView, {
      props: { resource: { ...resource, source: { ...source, repository_url: 'https://git.example/internal/resources.git' } }, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example' },
      global: { stubs },
    })

    const revisionRow = wrapper.get('[data-testid="revision-row"]')
    expect(revisionRow.get('[data-testid="source-link"]').attributes('href')).toBe('https://git.example/internal/resources')
    expect(revisionRow.get('[data-testid="source-link"]').text()).toBe('internal/resources')
    expect(revisionRow.get('[data-testid="source-path"]').text()).toBe('skills/review/SKILL.md')
  })

  // spec: marketplace-web-ui/resource-without-source-provenance-omits-the-origin
  it('omits the source item when the revision reports no provenance', () => {
    const wrapper = mount(ResourceDetailView, {
      props: { resource, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example' },
      global: { stubs },
    })

    expect(wrapper.find('[data-testid="source-group"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="revision-row"]').element.firstElementChild?.getAttribute('data-testid')).toBe('revision-group')
  })

  it('labels an older selected revision and links to the current revision', () => {
    const currentDigest = 'sha256:' + 'd'.repeat(64)
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource,
        currentRevisionDigest: currentDigest,
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        revisions: [{ ...resource, content_digest: currentDigest }],
      },
      global: { stubs },
    })

    expect(wrapper.find('[data-testid="revision-summary"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Newer revision available')
    expect(wrapper.get(`a[href="/r/team-tools/skill/review/revisions/${encodeURIComponent(currentDigest)}"]`).text()).toBe('Newer revision available')
  })

  it('shows read-only provenance, findings, and digest-pinned actions as text', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: { resource, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example' },
      global: { stubs },
    })

    expect(wrapper.get('h1').text()).toBe('/review')
    expect(wrapper.get('code').text()).toContain(`/revisions/sha256%3A${'c'.repeat(64)}`)
    expect(wrapper.find('button[aria-label^="Copy detail URL"]').exists()).toBe(false)
    expect(wrapper.find('script').exists()).toBe(false)
    expect(wrapper.find('[onerror]').exists()).toBe(false)
    expect(wrapper.find('[aria-live="polite"]').exists()).toBe(true)
    expect(wrapper.findAll('h1')).toHaveLength(1)

    await wrapper.findAll('[role="tab"]')[1]!.trigger('click')
    expect(wrapper.text()).toContain('analyzer-v2')
    expect(wrapper.text()).toContain('<script>not markup</script>')
    expect(wrapper.text()).toContain('Severity: low')
    expect(wrapper.text()).toContain('Policy: content-policy')

    await wrapper.findAll('[role="tab"]')[4]!.trigger('click')
    expect(wrapper.text()).toContain('Apache-2.0')
    expect(wrapper.find('button[aria-label="Copy License"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label="Copy Archive digest"]').exists()).toBe(true)
    expect(wrapper.findAll('h2').length).toBeGreaterThan(0)
  })

  it('describes automated policy results without presenting them as an endorsement', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, assessment: { ...assessmentBase, findings: [] } },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    expect(wrapper.text()).not.toContain('No findings reported')
    await wrapper.findAll('[role="tab"]')[1]!.trigger('click')
    expect(wrapper.text()).toContain('Allowed by marketplace policy')
    expect(wrapper.text()).toContain('Automated scan: no issues detected')
    expect(wrapper.text()).toContain('Scanned Jan 2, 2026')
  })

  it('keeps the install command without rendering a detail URL action', () => {
    const wrapper = mount(ResourceDetailView, {
      props: { resource, registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: '' },
      global: { stubs },
    })

    expect(wrapper.get('code').text()).toBe(`agent-marketplace install "https://market.example/r/team-tools/skill/review/revisions/${encodeURIComponent(digest)}"`)
    expect(wrapper.find('button[aria-label^="Copy detail URL"]').exists()).toBe(false)
  })

  it('renders exact digest revision links and preserves revoked history state', async () => {
    const previousDigest = 'sha256:' + 'd'.repeat(64)
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        revisions: [
          { ...resource, content_digest: previousDigest, revocation: { ...revocation, reason: 'policy' } },
        ],
      },
      global: { stubs },
    })

    await wrapper.findAll('[role="tab"]')[2]!.trigger('click')
    const history = wrapper.get('[aria-labelledby="revisions-tab"]')
    expect(history.get(`a[href="/r/registry/skill/review/revisions/${encodeURIComponent(previousDigest)}?tab=revisions"]`).exists()).toBe(true)
    expect(history.text()).toContain('Revoked')
    expect(history.text()).toContain('Latest')
    expect(history.get(`a[href="/r/registry/skill/review/revisions/${encodeURIComponent(digest)}?tab=revisions"]`).attributes('aria-current')).toBe('page')
  })

  it.each([
    ['an index-only skill', 'index-only', 'skill'],
    ['a collection', 'mirror', 'collection'],
  ] as const)('keeps an archive-free revision available for %s', async (_, acquisition, kind) => {
    const { archive_digest: _archiveDigest, ...withoutArchive } = resource
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: withoutArchive,
        registry: 'registry', kind, name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        acquisition,
        revisions: [withoutArchive],
      },
      global: { stubs },
    })

    await wrapper.findAll('[role="tab"]')[2]!.trigger('click')
    const history = wrapper.get('[aria-labelledby="revisions-tab"]')
    expect(history.text()).toContain('Available')
    expect(history.text()).not.toContain('No installable artifact')
  })

  it('renders collection members as linked resources before exposing the raw manifest', async () => {
    const memberDigest = 'sha256:' + '8'.repeat(64)
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, coordinate: { ...coordinate, kind: 'collection', name: 'bundle' } },
        registry: 'registry', kind: 'collection', name: 'bundle', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'collection', name: 'bundle' }, revision_digest: digest, primary_path: 'COLLECTION.json',
          files: [{ path: 'COLLECTION.json', content_digest: digest, media_type: 'application/json', size: 100, inspection_class: 'text' }],
        },
        primaryContent: JSON.stringify({ members: [{ kind: 'skill', name: 'review', registry_id: 'registry', revision: memberDigest }] }),
        relatedResources: [{ registry_id: 'registry', kind: 'skill', name: 'review', revision: memberDigest, content_digest: memberDigest, description: 'Reviews changes before merge.' }],
      },
      global: { stubs },
    })

    expect(wrapper.get('[data-testid="collection-members"]').text()).toContain('review')
    expect(wrapper.get('[data-testid="collection-members"]').text()).toContain('Skill')
    expect(wrapper.get('[data-testid="collection-members"]').text()).toContain('Reviews changes before merge.')
    expect(wrapper.get(`a[href="/r/registry/skill/review/revisions/${encodeURIComponent(memberDigest)}"]`).exists()).toBe(true)
    expect(wrapper.find('[data-testid="escaped-raw"]').exists()).toBe(false)

    await wrapper.get('[aria-label="Content view"]').findAll('button')[1]!.trigger('click')
    expect(wrapper.get('[data-testid="escaped-raw"]').text()).toContain('"members"')
  })

  it('renders only sanitized Markdown and an escaped raw view from the inspection projection', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, assessment: { ...assessmentBase, findings: [{ code: 'remote-reference', severity: 'warn', policy: 'network-policy', message: '<script>finding</script>', location: { path: 'SKILL.md', line: 1, column: 2 } }] } },
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'skill', name: 'review' }, revision_digest: digest, primary_path: 'SKILL.md',
          files: [{ path: 'SKILL.md', content_digest: digest, media_type: 'text/markdown', size: 44, inspection_class: 'text' }],
        },
        primaryContent: '# Hello\n\n[docs](https://example.com/docs)\n\n![remote image](https://evil.invalid/pixel.png)\n\n<div>raw HTML</div>\n<script>alert(1)</script>',
      },
      global: { stubs },
    })

    expect(wrapper.get('[data-testid="safe-markdown"]').classes()).toContain('marketplace-markdown')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).toContain('<h1>Hello</h1>')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).not.toContain('<script>')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).not.toContain('<img')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).not.toContain('evil.invalid')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).toContain('href="https://example.com/docs"')

    await wrapper.get('[aria-label="Content view"]').findAll('button')[1]!.trigger('click')
    expect(wrapper.get('[data-testid="escaped-raw"]').html()).toContain('&lt;script&gt;')
    expect(wrapper.get('[data-testid="escaped-raw"] mark').attributes('aria-label')).toContain('remote-reference (warn)')

    await wrapper.findAll('[role="tab"]')[1]!.trigger('click')
    expect(wrapper.text()).toContain('View highlighted range')
    expect(wrapper.text()).toContain('remote-reference')
    expect(wrapper.text()).toContain('Severity: warn')
    expect(wrapper.text()).toContain('Policy: network-policy')
    expect(wrapper.text()).toContain('SKILL.md:1-2')
  })

  it('lazily fetches selected text files by exact digest and reports unavailable files', async () => {
    const primaryDigest = digest
    const notesDigest = 'sha256:' + 'd'.repeat(64)
    const configDigest = 'sha256:' + 'e'.repeat(64)
    const unavailableDigest = 'sha256:' + 'f'.repeat(64)
    const calls: Array<{ path: string; digest: string }> = []
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'skill', name: 'review' }, revision_digest: digest, primary_path: 'SKILL.md',
          files: [
            { path: 'SKILL.md', content_digest: primaryDigest, media_type: 'text/markdown', size: 10, inspection_class: 'text' },
            { path: 'support/notes.md', content_digest: notesDigest, media_type: 'text/markdown', size: 20, inspection_class: 'text' },
            { path: 'support/config.json', content_digest: configDigest, media_type: 'application/json', size: 20, inspection_class: 'text' },
            { path: 'support/tool.bin', content_digest: unavailableDigest, media_type: 'application/octet-stream', size: 4, inspection_class: 'metadata' },
            { path: 'support/missing.txt', content_digest: 'sha256:' + 'b'.repeat(64), media_type: 'text/plain', size: 4, inspection_class: 'text' },
          ],
        },
        primaryContent: '# Primary',
        loadInspectionFile: async file => {
          calls.push({ path: file.path, digest: file.content_digest })
          if (file.path.endsWith('notes.md')) return '# Notes\n\n<script>removed</script>'
          if (file.path.endsWith('config.json')) return '{"value":"<script>escaped</script>"}'
          throw new Error('unavailable')
        },
      },
      global: { stubs },
    })

    const selector = wrapper.get('select[aria-label="Inspection file"]')
    expect(selector.element.value).toBe(primaryDigest)
    expect(calls).toEqual([])

    await selector.setValue(notesDigest)
    await flushPromises()
    expect(calls).toEqual([{ path: 'support/notes.md', digest: notesDigest }])
    expect(wrapper.get('[data-testid="safe-markdown"]').text()).toContain('Notes')
    expect(wrapper.get('[data-testid="safe-markdown"]').html()).not.toContain('<script>')

    await selector.setValue(configDigest)
    await flushPromises()
    expect(calls.at(-1)).toEqual({ path: 'support/config.json', digest: configDigest })
    expect(wrapper.find('[data-testid="safe-markdown"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="escaped-selected-raw"]').html()).toContain('&lt;script&gt;')
    expect(wrapper.find('[aria-label="Content view"]').exists()).toBe(false)
    expect(wrapper.find('script').exists()).toBe(false)

    await selector.setValue('sha256:' + 'b'.repeat(64))
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toContain('unavailable')
    expect(wrapper.find('script').exists()).toBe(false)
  })

  it('shows all-kind metadata without rendering SVG or binary bodies', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, coordinate: { ...resource.coordinate, kind: 'command', name: 'build' } },
        registry: 'registry', kind: 'command', name: 'build', canonicalUrl: 'https://market.example', browserBase: 'https://market.example', apiBase: '/',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'command', name: 'build' }, revision_digest: digest, primary_path: 'COMMAND.md',
          files: [
            { path: 'COMMAND.md', content_digest: digest, media_type: 'text/plain', size: 4, inspection_class: 'text' },
            { path: 'support/diagram.svg', content_digest: 'sha256:' + 'd'.repeat(64), media_type: 'application/octet-stream', size: 12, inspection_class: 'metadata' },
          ],
        },
        primaryContent: 'make',
      },
      global: { stubs },
    })
    expect(wrapper.text()).toContain('COMMAND.md')
    await wrapper.findAll('[role="tab"]')[4]!.trigger('click')
    expect(wrapper.text()).toContain('Binary metadata (not rendered)')
    expect(wrapper.find('img').exists()).toBe(false)
    // No SVG may come from the payload. The only SVG allowed in the tree is the
    // locally generated fingerprint, which is derived from the digest string
    // and never from file content, so assert that every svg present is that.
    const svgs = wrapper.findAll('svg')
    expect(svgs.length).toBeGreaterThan(0)
    for (const svg of svgs) {
      expect(svg.attributes('aria-label')).toContain('Content fingerprint')
    }
  })

  // spec: marketplace-web-ui/other-unavailable-reasons-remain-concise
  it('summarizes revoked content without duplicate installation controls', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, revocation },
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const notice = wrapper.get('[data-testid="unavailable-notice"]')
    expect(notice.text()).toContain('Not available')
    expect(notice.text()).toContain('This revision has been revoked and can no longer be installed.')
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label^="Copy pinned CLI"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/docs/"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label^="Copy detail URL"]').exists()).toBe(false)
    expect(wrapper.findAll('button').filter(button => button.text() === 'View security details')).toHaveLength(0)
  })

  // spec: marketplace-web-ui/policy-blocked-resource-links-to-security-details
  it('calls a policy-rejected revision blocked and links to security details', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, archive_digest: undefined, assessment: { ...assessmentBase, decision: 'reject', findings: [{ code: 'shell-exec', severity: 'reject', policy: 'reject', message: 'executes a shell' }] } },
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    expect(wrapper.text()).toContain('Blocked by policy')
    expect(wrapper.text()).not.toContain('Available')
    const notice = wrapper.get('[data-testid="unavailable-notice"]')
    expect(notice.text()).toContain('Not available')
    expect(notice.text()).toContain('This revision cannot be installed because it did not pass the Marketplace security policy.')
    expect(notice.text()).not.toMatch(/assessment|artifact|serving/i)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.find('code').exists()).toBe(false)
    expect(wrapper.find('button[aria-label^="Copy pinned CLI"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/docs/"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label^="Copy detail URL"]').exists()).toBe(false)
    expect(wrapper.get('[aria-live="polite"]').text()).toContain('Install status for review: Blocked by policy.')

    const securityAction = notice.get('button')
    expect(securityAction.text()).toBe('View security details')
    await securityAction.trigger('click')
    expect(wrapper.get('#security-tab').attributes('aria-selected')).toBe('true')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Marketplace analyzer')
  })

  it('reports a revision with no stored artifact as not installable without claiming a policy block', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, archive_digest: undefined },
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    expect(wrapper.text()).toContain('No installable artifact')
    expect(wrapper.text()).not.toContain('Blocked by policy')
    expect(wrapper.find('code').exists()).toBe(false)
    const notice = wrapper.get('[data-testid="unavailable-notice"]')
    expect(notice.text()).toContain('Not available')
    expect(notice.text()).toContain('This revision is available for inspection only and cannot be installed from this Marketplace.')
    expect(wrapper.find('button[aria-label^="Copy pinned CLI"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/docs/"]').exists()).toBe(false)
  })

  it('gives each history row the status its own revision record supports', async () => {
    const rejectedDigest = 'sha256:' + 'd'.repeat(64)
    const strippedDigest = 'sha256:' + 'e'.repeat(64)
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        revisions: [
          { ...resource, content_digest: rejectedDigest, archive_digest: undefined, assessment: { ...assessmentBase, decision: 'reject', findings: [{ code: 'shell-exec', severity: 'reject', policy: 'reject' }] } },
          { ...resource, content_digest: strippedDigest, archive_digest: undefined, assessment: { ...assessmentBase, findings: [] } },
        ],
      },
      global: { stubs },
    })

    await wrapper.findAll('[role="tab"]')[2]!.trigger('click')
    const rows = wrapper.get('[aria-labelledby="revisions-tab"]').findAll('li')
    expect(rows.map(row => row.text())).toEqual([
      expect.stringContaining('Blocked by policy'),
      expect.stringContaining('No installable artifact'),
      expect.stringContaining('Available'),
    ])
    expect(rows[2]?.text()).toContain('Latest')
  })

  // spec: marketplace-web-ui/readers-can-compare-tool-reports
  it('shows separate policy and tool reports while preserving built-in range navigation', async () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          assessment: {
            ...assessmentBase,
            findings: [{ code: 'remote-reference', severity: 'warn', policy: 'network-policy', message: 'references a remote host', location: { path: 'SKILL.md', start_byte: 0, end_byte: 5 } }],
            advisory_reports: [{
              tool: 'skillspector',
              version: '2.13.6',
              status: 'partial',
              reason: 'coverage_gaps',
              findings: [{ code: 'SC4', severity: 'high', summary: 'Dependency risk detected.', path: 'support/requirements.txt' }],
            }, {
              tool: 'second-analyzer',
              status: 'partial',
              findings: [{ code: 'SA1', severity: 'warn', summary: 'Review the dependency declaration.', path: 'support/requirements.txt' }],
            }],
          },
        },
        registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
        inspection: {
          schema_version: 'v1', coordinate: { marketplace: 'marketplace', registry: 'registry', kind: 'skill', name: 'review' }, revision_digest: digest, primary_path: 'SKILL.md',
          files: [{ path: 'SKILL.md', content_digest: digest, media_type: 'text/markdown', size: 44, inspection_class: 'text' }],
        },
        primaryContent: '# Hello',
        initialTab: 'security',
      },
      global: { stubs },
    })

    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Marketplace policy')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Marketplace analyzer')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('analyzer-v2')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('SkillSpector')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('2.13.6')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Partial coverage')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Dependency risk detected.')
    expect(wrapper.get('[aria-labelledby="security-tab"]').findAll('h3').map(heading => heading.text())).toContain('second-analyzer')
    expect(wrapper.get('[aria-label="second-analyzer findings"]').text()).toContain('Review the dependency declaration.')
    expect(wrapper.get('[aria-labelledby="security-tab"]').text()).toContain('Allowed by marketplace policy')
    expect(wrapper.findAll('[aria-label="Security findings"] > li')).toHaveLength(1)
    expect(wrapper.get('[aria-label="Security findings"]').text()).toContain('SKILL.md')
    const range = wrapper.get('[aria-label="Security findings"]').get('button')
    expect(range.text()).toBe('View highlighted range')
    await range.trigger('click')
    expect(wrapper.get('#content-tab').attributes('aria-selected')).toBe('true')
  })

  // spec: marketplace-web-ui/legacy-or-unavailable-skillspector-reports-are-not-shown-as-clean
  it.each([
    ['legacy skill revision', undefined, 'No SkillSpector report for this revision'],
    ['complete scan', [{ tool: 'skillspector', version: '2.13.6', status: 'complete', findings: [] }], 'No findings reported.'],
    ['complete scan with caveats', [{ tool: 'skillspector', status: 'complete_with_caveats', findings: [] }], 'No findings reported.'],
    ['partial scan', [{ tool: 'skillspector', status: 'partial', findings: [] }], 'Partial coverage'],
    ['failed scan', [{ tool: 'skillspector', version: '2.13.6', status: 'failed', findings: [] }], 'Scan failed'],
    ['not-run scan', [{ tool: 'skillspector', status: 'not_run', findings: [] }], 'Not run'],
  ])('%s is distinct from a clean SkillSpector result', async (_label, reports, expected) => {
    const assessment = { ...assessmentBase, findings: [], ...(reports === undefined ? {} : { advisory_reports: reports }) }
    const wrapper = mount(ResourceDetailView, {
      props: { resource: { ...resource, assessment }, registry: 'registry', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example', initialTab: 'security' },
      global: { stubs },
    })
    const panel = wrapper.get('[aria-labelledby="security-tab"]')
    const paragraphs = panel.findAll('p').map(paragraph => paragraph.text())
    expect(panel.text()).toContain(expected)
    expect(panel.text()).not.toContain('No SkillSpector findings')
    if (reports === undefined) {
      expect(panel.text()).not.toContain('Scan failed')
    } else {
      expect(paragraphs).toContain('This report does not affect Marketplace policy.')
      if (expected === 'No findings reported.') expect(paragraphs).toContain(expected)
      else expect(panel.text()).not.toContain('No findings reported.')
    }
  })

  // spec: marketplace-web-ui/non-skill-resources-retain-their-applicable-analysis
  it('does not claim that SkillSpector analyzed a non-skill resource', () => {
    const command = { ...resource, coordinate: { ...coordinate, kind: 'command' as const } }
    const wrapper = mount(ResourceDetailView, {
      props: { resource: command, registry: 'registry', kind: 'command', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example', initialTab: 'security' },
      global: { stubs },
    })
    const panel = wrapper.get('[aria-labelledby="security-tab"]')
    expect(panel.text()).toContain('Marketplace analyzer')
    expect(panel.text()).not.toContain('SkillSpector')
    expect(panel.text()).not.toContain('No SkillSpector report for this revision')
  })

  // spec: marketplace-web-ui/requires-entries-carry-one-badge-each
  it('lists prerequisites in response order with resolved, external, and unresolved badges', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [
            { kind: 'skill', name: 'lint', resolved: { kind: 'skill', name: 'lint', registry: 'team-tools' } },
            { kind: 'command', name: 'fmt', registry: 'upstream/tools' },
            { kind: 'subagent', name: 'helper' },
          ],
          required_by: [],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.get('h2').text()).toBe('Requires')
    const entries = section.findAll('li')
    expect(section.find('button').exists()).toBe(false)
    expect(entries).toHaveLength(3)
    expect(entries[0]!.text()).toContain('lint')
    expect(entries[0]!.text()).toContain('Skill')
    expect(entries[0]!.get('a').attributes('href')).toBe('/r/team-tools/skill/lint')
    expect(entries[1]!.text()).toContain('fmt')
    expect(entries[1]!.find('a').exists()).toBe(false)
    expect(entries[2]!.text()).toContain('helper')
    expect(entries[2]!.find('a').exists()).toBe(false)
    expect(entries.map(entry => {
      const badges = entry.findAll('[data-testid="requirement-badge"]')
      expect(badges).toHaveLength(1)
      return badges[0]!.text()
    })).toEqual(['resolved', 'external', 'unresolved'])
  })

  // spec: marketplace-web-ui/requires-entries-carry-one-badge-each
  it('keeps exact duplicate requirements and updates their order on rerender', async () => {
    const duplicate = { kind: 'skill' as const, name: 'shared', resolved: { registry: 'team-tools', kind: 'skill' as const, name: 'shared' } }
    const other = { kind: 'command' as const, name: 'formatter', resolved: { registry: 'team-tools', kind: 'command' as const, name: 'formatter' } }
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [duplicate, duplicate, other], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const links = () => wrapper.get('[data-testid="requires-section"]').findAll('li').map(entry => ({
      name: entry.get('a').text(),
      href: entry.get('a').attributes('href'),
    }))
    expect(links()).toEqual([
      { name: 'shared', href: '/r/team-tools/skill/shared' },
      { name: 'shared', href: '/r/team-tools/skill/shared' },
      { name: 'formatter', href: '/r/team-tools/command/formatter' },
    ])

    await wrapper.setProps({ resource: { ...resource, requires: [other, duplicate, duplicate], required_by: [] } })
    expect(links()).toEqual([
      { name: 'formatter', href: '/r/team-tools/command/formatter' },
      { name: 'shared', href: '/r/team-tools/skill/shared' },
      { name: 'shared', href: '/r/team-tools/skill/shared' },
    ])
  })

  // spec: marketplace-web-ui/long-relationship-lists-remain-complete-and-reachable
  it('pages long requires and dependent lists independently without changing the install command', async () => {
    const requires = Array.from({ length: 257 }, (_, index) => {
      const name = `required-${String(index).padStart(3, '0')}`
      return { kind: 'skill' as const, name, resolved: { registry: 'team-tools', kind: 'skill' as const, name } }
    })
    const requiredBy = Array.from({ length: 257 }, (_, index) => ({
      registry: 'team-tools',
      kind: 'skill' as const,
      name: `dependent-${String(index).padStart(3, '0')}`,
    }))
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires, required_by: requiredBy },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const requiresSection = wrapper.get('[data-testid="requires-section"]')
    const dependentSection = wrapper.get('[data-testid="required-by-section"]')
    expect(requiresSection.findAll('li')).toHaveLength(256)
    expect(dependentSection.findAll('li')).toHaveLength(256)
    expect(requiresSection.text()).toContain('Showing 1-256 of 257')
    expect(dependentSection.text()).toContain('Showing 1-256 of 257')
    expect(requiresSection.find('a[href="/r/team-tools/skill/required-000"]').exists()).toBe(true)
    expect(requiresSection.find('a[href="/r/team-tools/skill/required-256"]').exists()).toBe(false)
    expect(dependentSection.find('a[href="/r/team-tools/skill/dependent-000"]').exists()).toBe(true)
    expect(dependentSection.find('a[href="/r/team-tools/skill/dependent-256"]').exists()).toBe(false)
    expect(requiresSection.get('button[aria-label="Previous prerequisites"]').element.disabled).toBe(true)
    expect(requiresSection.get('button[aria-label="Next prerequisites"]').element.disabled).toBe(false)
    expect(dependentSection.get('button[aria-label="Previous dependents"]').element.disabled).toBe(true)
    expect(wrapper.get('[data-testid="requires-note"]').text()).toContain('Requires 257 resources.')
    expect(wrapper.get('code').text()).toBe(`agent-marketplace install "https://market.example/r/team-tools/skill/review/revisions/${encodeURIComponent(digest)}"`)

    await requiresSection.get('button[aria-label="Next prerequisites"]').trigger('click')
    expect(requiresSection.findAll('li')).toHaveLength(1)
    expect(requiresSection.text()).toContain('Showing 257-257 of 257')
    expect(requiresSection.find('a[href="/r/team-tools/skill/required-256"]').exists()).toBe(true)
    expect(requiresSection.get('button[aria-label="Previous prerequisites"]').element.disabled).toBe(false)
    expect(requiresSection.get('button[aria-label="Next prerequisites"]').element.disabled).toBe(true)
    expect(dependentSection.findAll('li')).toHaveLength(256)
    expect(dependentSection.text()).toContain('Showing 1-256 of 257')

    await dependentSection.get('button[aria-label="Next dependents"]').trigger('click')
    expect(dependentSection.findAll('li')).toHaveLength(1)
    expect(dependentSection.text()).toContain('Showing 257-257 of 257')
    expect(dependentSection.find('a[href="/r/team-tools/skill/dependent-256"]').exists()).toBe(true)
    expect(dependentSection.get('button[aria-label="Next dependents"]').element.disabled).toBe(true)
    expect(requiresSection.findAll('li')).toHaveLength(1)
  })

  it('states that an indexed resource declares no requirements', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.findAll('li')).toHaveLength(0)
    expect(section.text()).toContain('no requirements')
  })

  // spec: marketplace-web-ui/hint-text-renders-as-plain-text
  it('renders registry and path hints as literal text without markup or links', () => {
    const registryHint = 'evil<img src=x onerror=alert(1)>'
    const pathHint = 'skills/<a href="https://evil.invalid">x</a>'
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [{ kind: 'skill', name: 'lint', registry: registryHint, path: pathHint }],
          required_by: [],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.text()).toContain(registryHint)
    expect(section.text()).toContain(pathHint)
    expect(section.find('img').exists()).toBe(false)
    expect(section.find('a').exists()).toBe(false)
    expect(section.html()).not.toContain('<img')
    expect(section.html()).toContain('&lt;a href=')
  })

  // spec: marketplace-web-ui/required-by-shows-dependents-none-or-unknown
  it('links each dependent, shows none for an empty set, and explains unknown dependents', () => {
    const withDependents = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [],
          required_by: [
            { kind: 'skill', name: 'lint', registry: 'team-tools' },
            { kind: 'collection', name: 'bundle', registry: 'other-registry' },
          ],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const requiredBy = withDependents.get('[data-testid="required-by-section"]')
    expect(requiredBy.get('h2').text()).toBe('Required by')
    expect(requiredBy.find('button').exists()).toBe(false)
    expect(requiredBy.get('a[href="/r/team-tools/skill/lint"]').text()).toContain('lint')
    expect(requiredBy.get('a[href="/r/other-registry/collection/bundle"]').text()).toContain('bundle')

    const empty = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const emptySection = empty.get('[data-testid="required-by-section"]')
    expect(emptySection.findAll('li')).toHaveLength(0)
    expect(emptySection.text().toLowerCase()).toContain('none')

    const unknown = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const unknownSection = unknown.get('[data-testid="required-by-section"]')
    expect(unknownSection.findAll('li')).toHaveLength(0)
    expect(unknownSection.text().toLowerCase()).toContain('unknown')
    expect(unknownSection.text().toLowerCase()).toContain('not yet indexed')
  })

  // spec: marketplace-web-ui/absent-prerequisite-data-shows-no-sections
  it('shows neither prerequisite section when the response carries no requires field', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, required_by: [{ kind: 'skill', name: 'lint', registry: 'team-tools' }] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    expect(wrapper.find('[data-testid="requires-section"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="required-by-section"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Requires')
    expect(wrapper.text()).not.toContain('Required by')
  })

  // spec: marketplace-web-ui/installable-resource-with-prerequisites-shows-the-note
  it('adds a prerequisite note to the install panel and keeps the copied command unchanged', () => {
    const single = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(single.get('[data-testid="requires-note"]').text()).toContain('Requires 1 resource.')
    expect(single.get('[data-testid="requires-note"]').text()).toContain('requires.expand')

    const several = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }, { kind: 'command', name: 'fmt' }], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const note = several.get('[data-testid="requires-note"]')
    expect(note.text()).toContain('Requires 2 resources.')
    expect(note.text()).toContain('agent-marketplace selects them automatically when')
    expect(note.text()).toContain('is enabled.')
    expect(several.get('code').text()).toBe(`agent-marketplace install "https://market.example/r/team-tools/skill/review/revisions/${encodeURIComponent(digest)}"`)
  })

  // spec: marketplace-web-ui/no-note-without-prerequisites-or-installation
  it('shows no prerequisite note without declared requirements or when installation is unavailable', () => {
    const none = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(none.find('[data-testid="requires-note"]').exists()).toBe(false)

    const unindexed = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(unindexed.find('[data-testid="requires-note"]').exists()).toBe(false)

    const unavailable = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }], revocation },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(unavailable.find('[data-testid="requires-note"]').exists()).toBe(false)
    const notice = unavailable.get('[data-testid="unavailable-notice"]')
    expect(notice.text()).toContain('Not available')
    expect(notice.text()).toContain('This revision has been revoked and can no longer be installed.')
  })

  // spec: marketplace-web-ui/requires-entries-carry-one-badge-each
  it('lists prerequisites in response order with resolved, external, and unresolved badges', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [
            { kind: 'skill', name: 'lint', resolved: { kind: 'skill', name: 'lint', registry: 'team-tools' } },
            { kind: 'command', name: 'fmt', registry: 'upstream/tools' },
            { kind: 'subagent', name: 'helper' },
          ],
          required_by: [],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.get('h2').text()).toBe('Requires')
    const entries = section.findAll('li')
    expect(entries).toHaveLength(3)
    expect(entries[0]!.text()).toContain('lint')
    expect(entries[0]!.text()).toContain('Skill')
    expect(entries[0]!.get('a').attributes('href')).toBe('/r/team-tools/skill/lint')
    expect(entries[1]!.text()).toContain('fmt')
    expect(entries[1]!.find('a').exists()).toBe(false)
    expect(entries[2]!.text()).toContain('helper')
    expect(entries[2]!.find('a').exists()).toBe(false)
    expect(entries.map(entry => {
      const badges = entry.findAll('[data-testid="requirement-badge"]')
      expect(badges).toHaveLength(1)
      return badges[0]!.text()
    })).toEqual(['resolved', 'external', 'unresolved'])
  })

  it('states that an indexed resource declares no requirements', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.findAll('li')).toHaveLength(0)
    expect(section.text()).toContain('no requirements')
  })

  // spec: marketplace-web-ui/hint-text-renders-as-plain-text
  it('renders registry and path hints as literal text without markup or links', () => {
    const registryHint = 'evil<img src=x onerror=alert(1)>'
    const pathHint = 'skills/<a href="https://evil.invalid">x</a>'
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [{ kind: 'skill', name: 'lint', registry: registryHint, path: pathHint }],
          required_by: [],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    const section = wrapper.get('[data-testid="requires-section"]')
    expect(section.text()).toContain(registryHint)
    expect(section.text()).toContain(pathHint)
    expect(section.find('img').exists()).toBe(false)
    expect(section.find('a').exists()).toBe(false)
    expect(section.html()).not.toContain('<img')
    expect(section.html()).toContain('&lt;a href=')
  })

  // spec: marketplace-web-ui/required-by-shows-dependents-none-or-unknown
  it('links each dependent, shows none for an empty set, and explains unknown dependents', () => {
    const withDependents = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          requires: [],
          required_by: [
            { kind: 'skill', name: 'lint', registry: 'team-tools' },
            { kind: 'collection', name: 'bundle', registry: 'other-registry' },
            { kind: 'invented-app/mod', name: 'scoped-package', registry: 'tools' },
          ],
        },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const requiredBy = withDependents.get('[data-testid="required-by-section"]')
    expect(requiredBy.get('h2').text()).toBe('Required by')
    expect(requiredBy.get('a[href="/r/team-tools/skill/lint"]').text()).toContain('lint')
    expect(requiredBy.get('a[href="/r/other-registry/collection/bundle"]').text()).toContain('bundle')
    expect(requiredBy.findAll('li')).toHaveLength(3)
    expect(requiredBy.findAll('a')).toHaveLength(2)
    expect(requiredBy.findAll('li')[2].text()).toContain('invented-app/mod')
    expect(requiredBy.findAll('li')[2].text()).toContain('scoped-package')

    const empty = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const emptySection = empty.get('[data-testid="required-by-section"]')
    expect(emptySection.findAll('li')).toHaveLength(0)
    expect(emptySection.text().toLowerCase()).toContain('none')

    const unknown = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const unknownSection = unknown.get('[data-testid="required-by-section"]')
    expect(unknownSection.findAll('li')).toHaveLength(0)
    expect(unknownSection.text().toLowerCase()).toContain('unknown')
    expect(unknownSection.text().toLowerCase()).toContain('not yet indexed')
  })

  // spec: marketplace-web-ui/absent-prerequisite-data-shows-no-sections
  it('shows neither prerequisite section when the response carries no requires field', () => {
    const wrapper = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, required_by: [{ kind: 'skill', name: 'lint', registry: 'team-tools' }] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })

    expect(wrapper.find('[data-testid="requires-section"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="required-by-section"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Requires')
    expect(wrapper.text()).not.toContain('Required by')
  })

  // spec: marketplace-web-ui/installable-resource-with-prerequisites-shows-the-note
  it('adds a prerequisite note to the install panel and keeps the copied command unchanged', () => {
    const single = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(single.get('[data-testid="requires-note"]').text()).toContain('Requires 1 resource.')
    expect(single.get('[data-testid="requires-note"]').text()).toContain('requires.expand')

    const several = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }, { kind: 'command', name: 'fmt' }], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    const note = several.get('[data-testid="requires-note"]')
    expect(note.text()).toContain('Requires 2 resources.')
    expect(note.text()).toContain('agent-marketplace selects them automatically when')
    expect(note.text()).toContain('is enabled.')
    expect(several.get('code').text()).toBe(`agent-marketplace install "https://market.example/r/team-tools/skill/review/revisions/${encodeURIComponent(digest)}"`)
  })

  // spec: marketplace-web-ui/no-note-without-prerequisites-or-installation
  it('shows no prerequisite note without declared requirements or when installation is unavailable', () => {
    const none = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [], required_by: [] },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(none.find('[data-testid="requires-note"]').exists()).toBe(false)

    const unindexed = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(unindexed.find('[data-testid="requires-note"]').exists()).toBe(false)

    const unavailable = mount(ResourceDetailView, {
      props: {
        resource: { ...resource, requires: [{ kind: 'skill', name: 'lint' }], revocation },
        registry: 'team-tools', kind: 'skill', name: 'review', canonicalUrl: 'https://market.example', browserBase: 'https://market.example',
      },
      global: { stubs },
    })
    expect(unavailable.find('[data-testid="requires-note"]').exists()).toBe(false)
    const notice = unavailable.get('[data-testid="unavailable-notice"]')
    expect(notice.text()).toContain('Not available')
    expect(notice.text()).toContain('This revision has been revoked and can no longer be installed.')
  })
})
