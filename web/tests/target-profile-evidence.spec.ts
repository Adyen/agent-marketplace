import { defineComponent, h } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ResourceDetailView from '../app/components/ResourceDetailView.vue'
import ResourceRow from '../app/components/ResourceRow.vue'
import ResourceFingerprint from '../app/components/ResourceFingerprint.vue'
import CommandBlock from '../app/components/CommandBlock.vue'
import { ApiValidationError, normalizeResourceListItem } from '~/lib/validation'

const digest = `sha256:${'c'.repeat(64)}`
const coordinate = { marketplace: 'marketplace', registry: 'team/tools', kind: 'herdr-app/theme', name: 'midnight-theme' }
const evidence = {
  target_id: 'herdr-app',
  profile_revision: `sha256:${'1'.repeat(64)}`,
  package_revision: digest,
  verification: { outcome: 'not-configured', verified: false },
  manual_setup: ['Select the theme in Herdr app settings'],
  requires: [{ kind: 'herdr-app/mod', name: 'pane-switcher' }],
}
const resource = {
  coordinate,
  content_digest: digest,
  archive_digest: `sha256:${'a'.repeat(64)}`,
  assessment: {
    coordinate,
    content_digest: digest,
    assessment_digest: `sha256:${'b'.repeat(64)}`,
    analyzer_version: 'analyzer-v2',
    policy_digest: `sha256:${'2'.repeat(64)}`,
    decision: 'warn',
    inspection_manifest_digest: `sha256:${'3'.repeat(64)}`,
    assessed_at: '2026-11-28T00:00:00Z',
    findings: [{ code: 'executable-script', severity: 'warn', policy: 'security', message: 'An executable script is present.' }],
  },
  published_evidence: evidence,
}

const stubs = {
  ResourceFingerprint,
  RegistryOverview: defineComponent({ setup: () => () => h('section', 'Registry details') }),
  CommandBlock,
  NuxtLink: defineComponent({ props: { to: { type: [String, Object], default: '' } }, setup(props, { attrs, slots }) { return () => h('a', { ...attrs, href: String(props.to) }, slots.default?.()) } }),
  UIcon: defineComponent({ setup: () => () => h('span') }),
  UBadge: defineComponent({ setup(_, { attrs, slots }) { return () => h('span', attrs, slots.default?.()) } }),
  UButton: defineComponent({ setup(_, { attrs, slots }) { return () => h('button', attrs, slots.default?.()) } }),
}

describe('published target profile evidence', () => {
  // spec: marketplace-web-ui/published-host-package-detail-omits-local-readiness-claims
  // spec: marketplace-web-ui/unverified-kind-or-assessment-warning-stays-visible-in-marketplace-web-ui
  it('TestPublishedEvidenceDoesNotClaimLocalReadiness', () => {
    vi.stubGlobal('useRuntimeConfig', () => ({ public: { docsEnabled: false } }))
    const row = mount(ResourceRow, {
      props: {
        canonicalUrl: 'https://market.example',
        item: {
          registry_id: 'tools-id',
          registry_slug: 'team/tools',
          kind: coordinate.kind,
          name: coordinate.name,
          revision: digest,
          content_digest: digest,
          published_evidence: evidence,
        },
      },
      global: { stubs },
    })
    const detail = mount(ResourceDetailView, {
      props: {
        resource,
        registry: 'tools-id',
        kind: coordinate.kind,
        name: coordinate.name,
        canonicalUrl: 'https://market.example',
        browserBase: '',
      },
      global: { stubs },
    })
    const visible = `${row.text()}\n${detail.text()}`
    expect(visible).toContain('Published evidence')
    expect(visible).toContain(evidence.profile_revision)
    expect(visible).toContain('not-configured')
    expect(visible).toContain('Select the theme in Herdr app settings')
    expect(visible).toContain('herdr-app/mod')
    expect(visible).toContain('executable-script')
    expect(visible).not.toMatch(/Local (?:target|verification|executable)|ready[- ]to[- ]run|functional readiness|\/Users\/|\/home\//i)
    vi.unstubAllGlobals()
  })

  // spec: marketplace-web-ui/published-host-package-detail-omits-local-readiness-claims
  it('does not claim manual setup was not declared when archive notes are absent', () => {
    vi.stubGlobal('useRuntimeConfig', () => ({ public: { docsEnabled: false } }))
    const detail = mount(ResourceDetailView, {
      props: {
        resource: {
          ...resource,
          published_evidence: { ...evidence, manual_setup: undefined },
        },
        registry: 'tools',
        kind: coordinate.kind,
        name: coordinate.name,
        canonicalUrl: 'https://market.example',
        browserBase: '',
      },
      global: { stubs },
    })
    const published = detail.get('[data-testid="published-evidence"]')
    expect(published.text()).not.toContain('Manual setup')
    expect(published.text()).not.toContain('None declared')
    vi.unstubAllGlobals()
  })

  // spec: marketplace-web-ui/unverified-kind-or-assessment-warning-stays-visible-in-marketplace-web-ui
  it('rejects verified or unsupported published verification outcomes', () => {
    for (const verification of [
      { outcome: 'declared', verified: true },
      { outcome: 'passed', verified: false },
    ]) {
      let thrown: unknown
      try {
        normalizeResourceListItem({
          registry_id: 'tools-id',
          kind: 'skill',
          name: coordinate.name,
          revision: digest,
          content_digest: digest,
          published_evidence: { ...evidence, verification },
        })
      } catch (error) {
        thrown = error
      }
      expect(thrown).toBeInstanceOf(ApiValidationError)
      expect((thrown as Error).message).toMatch(/must remain unverified/)
    }
  })

  // spec: marketplace-web-ui/published-host-package-detail-omits-local-readiness-claims
  // spec: marketplace-web-ui/unverified-kind-or-assessment-warning-stays-visible-in-marketplace-web-ui
  it.each([
    {
      name: 'malformed profile revision digest',
      publishedEvidence: { ...evidence, profile_revision: 'not-a-digest' },
    },
    {
      name: 'malformed package revision digest',
      publishedEvidence: { ...evidence, package_revision: 'not-a-digest' },
    },
    {
      name: 'oversized manual setup array',
      publishedEvidence: { ...evidence, manual_setup: Array.from({ length: 101 }, () => 'setup') },
    },
    {
      name: 'oversized requires array',
      publishedEvidence: {
        ...evidence,
        requires: Array.from({ length: 257 }, () => ({ kind: 'herdr-app/mod', name: 'pane-switcher' })),
      },
    },
    {
      name: 'non-object requirement item',
      publishedEvidence: { ...evidence, requires: ['herdr-app/mod'] },
    },
    {
      name: 'requirement item without name',
      publishedEvidence: { ...evidence, requires: [{ kind: 'herdr-app/mod' }] },
    },
  ])('rejects $name', ({ publishedEvidence }) => {
    expect(() => normalizeResourceListItem({
      registry_id: 'tools-id',
      kind: 'skill',
      name: coordinate.name,
      revision: digest,
      content_digest: digest,
      published_evidence: publishedEvidence,
    })).toThrow(ApiValidationError)
  })
})
