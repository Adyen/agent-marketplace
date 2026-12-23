<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import CopyButton from '~/components/CopyButton.vue'
import ResourceRelationPage from '~/components/ResourceRelationPage.vue'
import { useCopyText } from '~/composables/useCopyText'
import { useResourceInspectionPreview } from '~/composables/useResourceInspectionPreview'
import { isResourceKind } from '~/lib/api'
import { marketplaceDocsUrl } from '~/lib/site'
import { installCommand, kindLabel, requirementBadge, resourceAvailability, resourceAvailabilityCopy, resourceLatestRoute, resourceRelationRoute, resourceRoute, shortDigest, sourceBrowseUrl, sourceRepositoryLabel } from '~/lib/presentation'
import { RESOURCE_KINDS } from '~/types/marketplace'
import type { InspectionFile, InspectionManifest, Marketplace, Registry, ResourceKind, ResourceListItem, ResourceRequirement, ResourceRevision } from '~/types/marketplace'

type Props = {
  resource: ResourceRevision
  registry: string
  acquisition?: string
  kind: ResourceKind
  name: string
  canonicalUrl: string
  browserBase: string
  apiBase?: string
  inspection?: InspectionManifest
  primaryContent?: string
  loadInspectionFile?: (file: InspectionFile) => Promise<string | Blob>
  revisions?: ResourceRevision[]
  revisionsError?: boolean
  currentRevisionDigest?: string
  relatedResources?: ResourceListItem[]
  registryDetails?: Registry
  operator?: Marketplace
  initialTab?: Tab
}

type Tab = 'content' | 'security' | 'revisions' | 'registry' | 'technical'
type ContentMode = 'preview' | 'raw'
type TechnicalEntry = { label: string, value: string, copyable?: boolean }
type CollectionMember = { kind: ResourceKind, name: string, description?: string, to: string }

const DESCRIPTION_PREVIEW_LENGTH = 320

const props = defineProps<Props>()
const docsURL = marketplaceDocsUrl(useRuntimeConfig().public.docsEnabled)
const isNavigableResourceKind = (kind: string): kind is typeof RESOURCE_KINDS[number] => (RESOURCE_KINDS as readonly string[]).includes(kind)
const activeTab = ref<Tab>(props.initialTab || 'content')
const contentMode = ref<ContentMode>('preview')
const descriptionExpanded = ref(false)
const { copied, copy } = useCopyText()

const listItem = computed<ResourceListItem>(() => ({
  registry_id: props.registry,
  kind: props.kind,
  name: props.name,
  revision: props.resource.content_digest,
  content_digest: props.resource.content_digest,
}))
const command = computed(() => installCommand(listItem.value, props.canonicalUrl))
// Install status is derived from what the Marketplace actually reports:
// revocation, the nested assessment decision, and whether an installable
// artifact exists. Every state stays browsable and inspectable.
const availability = computed(() => resourceAvailability(props.resource, props.acquisition, props.kind))
const availabilityCopy = computed(() => resourceAvailabilityCopy(props.resource, props.acquisition, props.kind))
const commandAvailable = computed(() => availabilityCopy.value.installable && Boolean(command.value))
const titleHasBrandSlash = computed(() => props.kind === 'skill' || props.kind === 'command')
const unavailableReason = computed(() => {
  switch (availability.value) {
    case 'revoked': return 'This revision has been revoked and can no longer be installed.'
    case 'policy-blocked': return 'This revision cannot be installed because it did not pass the Marketplace security policy.'
    case 'no-artifact': return 'This revision is available for inspection only and cannot be installed from this Marketplace.'
    default: return commandAvailable.value ? '' : 'An install command is not available for this revision.'
  }
})
const hasPrerequisiteData = computed(() => props.resource.requires !== undefined)
const requirementCount = computed(() => props.resource.requires?.length ?? 0)
const showRequirementNote = computed(() => commandAvailable.value && requirementCount.value > 0)
const descriptionCharacters = computed(() => Array.from(props.resource.description ?? ''))
const descriptionOverflows = computed(() => descriptionCharacters.value.length > DESCRIPTION_PREVIEW_LENGTH)
const visibleDescription = computed(() => {
  if (descriptionExpanded.value || !descriptionOverflows.value) return props.resource.description
  const preview = descriptionCharacters.value.slice(0, DESCRIPTION_PREVIEW_LENGTH).join('')
  const boundary = Math.max(preview.lastIndexOf(' '), preview.lastIndexOf('\n'), preview.lastIndexOf('\t'))
  const text = boundary >= DESCRIPTION_PREVIEW_LENGTH * 0.8 ? preview.slice(0, boundary) : preview
  return `${text.trimEnd()}…`
})
const selectedIsCurrent = computed(() => props.resource.content_digest === (props.currentRevisionDigest || props.resource.content_digest))
const currentRevision = computed(() => props.currentRevisionDigest || props.resource.content_digest)
const currentRevisionURL = computed(() => resourceRoute({ ...listItem.value, revision: currentRevision.value, content_digest: currentRevision.value }))
const showRevisionHistory = computed(() => props.revisions !== undefined)
const revisionHistory = computed(() => {
  if (!props.revisions) return []
  const seen = new Set<string>()
  return [...props.revisions, props.resource].filter(revision => {
    if (seen.has(revision.content_digest)) return false
    seen.add(revision.content_digest)
    return true
  })
})
const {
  binaryFiles,
  displayFindings,
  findings,
  highlightedContent,
  imageFiles,
  inspectionFileURL,
  loadingDigest,
  renderedContent,
  selectableFiles,
  selectedContent,
  selectedContentUnavailable,
  selectedDigest,
  selectedFile,
  selectedImageURL,
  selectedIsImage,
  selectedIsMarkdown,
  selectedIsPrimary,
} = useResourceInspectionPreview(props)
const collectionMembers = computed<CollectionMember[] | undefined>(() => parseCollectionMembers(selectedIsPrimary.value ? selectedContent.value : undefined))
const hasContentPreview = computed(() => selectedIsImage.value || selectedIsMarkdown.value || collectionMembers.value !== undefined)
const assessmentDecision = computed(() => {
  switch (props.resource.assessment.decision) {
    case 'allow': return 'Allowed by marketplace policy'
    case 'warn': return 'Allowed with marketplace warnings'
    default: return 'Rejected by marketplace policy'
  }
})
const assessedAt = computed(() => formatDate(props.resource.assessment.assessed_at))
const advisoryReports = computed(() => props.resource.assessment.advisory_reports ?? [])
const hasSkillSpectorReport = computed(() => advisoryReports.value.some(report => report.tool === 'skillspector'))
const sourceLink = computed(() => sourceBrowseUrl(props.resource.source))
const sourceLabel = computed(() => sourceRepositoryLabel(props.resource.source?.repository_url ?? ''))
const technicalEntries = computed<TechnicalEntry[]>(() => {
  const occurrence = props.resource.occurrence as Record<string, unknown>
  const coordinate = props.resource.coordinate
  const entries: TechnicalEntry[] = [
    { label: 'Content digest', value: props.resource.content_digest, copyable: true },
    { label: 'Archive digest', value: props.resource.archive_digest || 'Not stored', copyable: Boolean(props.resource.archive_digest) },
    { label: 'Registry commit', value: props.resource.occurrence.commit, copyable: true },
    { label: 'Manifest digest', value: props.resource.occurrence.manifest_digest, copyable: true },
    { label: 'Marketplace', value: coordinate.marketplace },
    { label: 'Registry', value: coordinate.registry },
    { label: 'Kind', value: coordinate.kind },
    { label: 'Name', value: coordinate.name },
    { label: 'License', value: props.resource.license || 'None declared' },
  ]
  const known = new Set(['coordinate', 'content_digest', 'commit', 'manifest_digest'])
  for (const [key, value] of Object.entries(occurrence)) {
    if (!known.has(key)) entries.push({ label: key, value: formatValue(value) })
  }
  return entries
})

function parseCollectionMembers(content: string | undefined): CollectionMember[] | undefined {
  if (props.kind !== 'collection' || content === undefined) return undefined
  try {
    const manifest = JSON.parse(content) as unknown
    if (!manifest || typeof manifest !== 'object' || Array.isArray(manifest)) return undefined
    const record = manifest as Record<string, unknown>
    const members = Array.isArray(record.members) ? record.members : Array.isArray(record.resources) ? record.resources : undefined
    if (!members) return undefined
    return members.slice(0, 100).flatMap(value => {
      if (!value || typeof value !== 'object' || Array.isArray(value)) return []
      const member = value as Record<string, unknown>
      if (typeof member.kind !== 'string' || !isResourceKind(member.kind) || typeof member.name !== 'string' || typeof member.registry_id !== 'string') return []
      const related = props.relatedResources?.find(resource => resource.kind === member.kind && resource.name === member.name && (resource.registry_id === member.registry_id || resource.registry_slug === member.registry_id))
      const item: ResourceListItem = {
        registry_id: member.registry_id,
        kind: member.kind,
        name: member.name,
        revision: typeof member.revision === 'string' ? member.revision : related?.revision || '',
        content_digest: typeof member.revision === 'string' ? member.revision : related?.content_digest || '',
      }
      const description = typeof member.description === 'string' ? member.description : related?.description
      return [{ kind: member.kind, name: member.name, ...(description ? { description } : {}), to: resourceRoute(item) || resourceLatestRoute(item) }]
    })
  } catch {
    return undefined
  }
}

function resolvedRequirementRoute(requirement: ResourceRequirement): string {
  return requirement.resolved ? resourceRelationRoute(requirement.resolved) : ''
}

function requirementBadgeClass(requirement: ResourceRequirement): string {
  switch (requirementBadge(requirement)) {
    case 'resolved':
      return 'border-primary/25 bg-(--am-color-action-soft) text-primary'
    case 'external':
      return 'border-default bg-(--am-color-bg-subtle) text-toned'
    default:
      return 'border-warning/30 bg-warning/10 text-warning'
  }
}

function formatDate(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeZone: 'UTC' }).format(date)
}

function shortIdentifier(value: string): string {
  return shortDigest(value).replace(/^sha256:/, '')
}

function revisionLabel(revision: ResourceRevision): string {
  return shortIdentifier(revision.content_digest)
}

function compactRevisionLabel(revision: ResourceRevision): string {
  return revisionLabel(revision).replace(/…$/, '')
}

function revisionURL(revision: ResourceRevision): string {
  const route = resourceRoute({
    registry_id: props.registry,
    kind: props.kind,
    name: props.name,
    revision: revision.content_digest,
    content_digest: revision.content_digest,
  })
  return route ? `${route}?tab=revisions` : ''
}

function isCurrentRevision(revision: ResourceRevision): boolean {
  return revision.content_digest === currentRevision.value
}

function isSelectedRevision(revision: ResourceRevision): boolean {
  return revision.content_digest === props.resource.content_digest
}

function revisionStatusClass(revision: ResourceRevision): string {
  const color = resourceAvailabilityCopy(revision, props.acquisition, props.kind).color
  if (color === 'error') return 'text-error'
  if (color === 'warning') return 'text-warning'
  return 'text-muted'
}

function selectTab(tab: Tab) {
  activeTab.value = tab
}

function advisoryStatusLabel(status: string): string {
  switch (status) {
    case 'complete': return 'Complete'
    case 'complete_with_caveats': return 'Complete with caveats'
    case 'partial': return 'Partial coverage'
    case 'failed': return 'Scan failed'
    default: return 'Not run'
  }
}

watch(() => props.resource.description, () => {
  descriptionExpanded.value = false
})

function formatValue(value: unknown): string {
  if (typeof value === 'string') return value
  if (value === undefined) return 'Not provided'
  try {
    return JSON.stringify(value)
  } catch {
    return 'Unavailable'
  }
}
</script>

<template>
  <article data-testid="resource-detail" class="marketplace-record">
    <p class="sr-only" aria-live="polite">Install status for {{ name }}: {{ availabilityCopy.label }}.</p>
    <div data-testid="resource-top-panes" class="marketplace-record__panes">
      <div class="marketplace-record__primary-row">
        <header class="marketplace-record__hero">
          <div class="min-w-0">
            <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 sm:gap-x-4">
              <!-- The same mark the index row carries, at reading size. -->
              <ResourceFingerprint :digest="resource.content_digest" :size="40" class="hidden shrink-0 sm:block" />
              <h1 class="marketplace-record__title min-w-0 max-w-full wrap-break-word text-highlighted"><span v-if="titleHasBrandSlash" class="am-brand-slash am-brand-slash--title" data-testid="resource-title-slash" aria-hidden="true">/</span>{{ name }}</h1>
              <span data-testid="resource-kind-badge" class="marketplace-record__kind inline-flex shrink-0 border border-default px-2 py-1 text-muted">{{ kindLabel(kind) }}</span>
            </div>
            <div v-if="resource.description" class="mt-2.5 max-w-[68ch]">
              <p id="resource-description" data-testid="resource-description" class="whitespace-pre-wrap wrap-break-word text-sm leading-6 text-toned sm:text-base">{{ visibleDescription }}</p>
              <button v-if="descriptionOverflows" type="button" class="mt-1 text-sm font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary" aria-controls="resource-description" :aria-expanded="descriptionExpanded" @click="descriptionExpanded = !descriptionExpanded">{{ descriptionExpanded ? 'Show less' : 'Read more' }}</button>
            </div>
          </div>
          <div data-testid="revision-row" class="marketplace-record__metadata flex flex-col items-start gap-3 text-sm sm:flex-row sm:flex-wrap sm:gap-x-8 sm:gap-y-3">
            <div v-if="sourceLink" data-testid="source-group" class="min-w-0 max-w-full">
              <div class="flex items-center gap-2">
                <span data-testid="source-label" class="text-xs font-medium text-highlighted">Source</span>
              </div>
              <div class="mt-1 flex min-h-8 min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
                <a data-testid="source-link" :href="sourceLink" target="_blank" rel="noopener noreferrer" :aria-label="`View source of ${name} in ${sourceLabel} (opens in a new tab)`" class="inline-flex min-w-0 items-center gap-1 text-sm font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">
                  <span class="break-all">{{ sourceLabel }}</span>
                  <UIcon name="i-lucide-external-link" class="size-3.5 shrink-0" data-testid="source-external-icon" aria-hidden="true" />
                </a>
                <span data-testid="source-path" class="min-w-0 break-all font-mono text-xs text-muted" :title="resource.source?.path">{{ resource.source?.path }}</span>
              </div>
            </div>
            <div data-testid="revision-group" class="min-w-0">
              <div class="flex items-center gap-2">
                <span data-testid="revision-label" class="text-xs font-medium text-highlighted">Revision<template v-if="selectedIsCurrent"> (latest)</template></span>
                <NuxtLink v-if="!selectedIsCurrent && currentRevisionURL" :to="currentRevisionURL" class="rounded-full bg-warning/10 px-2 py-0.5 text-xs font-semibold text-warning hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">Newer revision available</NuxtLink>
              </div>
              <div data-testid="revision-value" class="mt-1 flex min-h-8 items-center gap-1">
                <span data-testid="revision-id" class="font-mono text-xs font-medium text-toned">{{ compactRevisionLabel(resource) }}</span>
                <CopyButton :copied="copied === 'revision'" :copy-label="`Copy revision ${compactRevisionLabel(resource)}`" copied-label="Revision copied" icon-only variant="ghost" @click="copy(resource.content_digest, 'revision')" />
                <span v-if="copied === 'revision'" data-testid="revision-copy-status" role="status" class="text-xs font-medium text-muted">Copied</span>
              </div>
            </div>
          </div>
        </header>

        <section v-if="resource.published_evidence" data-testid="published-evidence" class="mt-6 rounded border border-default bg-(--am-color-bg-subtle) p-4" aria-labelledby="published-evidence-heading">
          <h2 id="published-evidence-heading" class="text-sm font-semibold text-highlighted">Published evidence</h2>
          <dl class="mt-3 grid gap-2 text-sm sm:grid-cols-2">
            <div><dt class="text-muted">Target</dt><dd class="font-mono text-toned">{{ resource.published_evidence.target_id }}</dd></div>
            <div><dt class="text-muted">Profile revision</dt><dd class="font-mono text-toned">{{ resource.published_evidence.profile_revision }}</dd></div>
            <div><dt class="text-muted">Package revision</dt><dd class="font-mono text-toned">{{ resource.published_evidence.package_revision }}</dd></div>
            <div><dt class="text-muted">Verification</dt><dd class="text-toned">{{ resource.published_evidence.check ? `${resource.published_evidence.check.name} (${resource.published_evidence.check.scope}), declared only` : 'not-configured, unverified' }}</dd></div>
          </dl>
          <p v-if="resource.published_evidence.host_observations?.length" class="mt-3 text-sm text-toned">Declared host observations: {{ resource.published_evidence.host_observations.map(item => `${item.range} (${item.date})`).join(', ') }}</p>
          <section v-if="resource.published_evidence.manual_setup?.length" class="mt-3" aria-label="Published manual setup">
            <h3 class="text-sm font-medium text-highlighted">Manual setup</h3>
            <ul class="list-disc pl-5 text-sm text-toned"><li v-for="item in resource.published_evidence.manual_setup" :key="item">{{ item }}</li></ul>
          </section>
          <section v-if="resource.published_evidence.requires?.length" class="mt-3" aria-label="Published prerequisites">
            <h3 class="text-sm font-medium text-highlighted">Requires</h3>
            <p v-for="item in resource.published_evidence.requires" :key="`${item.kind}/${item.name}`" class="font-mono text-sm text-toned">{{ item.kind }}/{{ item.name }}</p>
          </section>
          <ul v-if="(resource.published_evidence.findings ?? findings).length" class="mt-3 space-y-1 text-sm text-warning" aria-label="Published assessment findings">
            <li v-for="finding in resource.published_evidence.findings ?? findings" :key="finding.code">{{ finding.code }}<template v-if="finding.message">: {{ finding.message }}</template></li>
          </ul>
        </section>
        <section data-testid="installation-panel" class="marketplace-installation" aria-labelledby="installation-heading">
          <div class="mb-2.5 flex flex-wrap items-center justify-between gap-2">
            <h2 id="installation-heading" class="text-sm font-semibold text-highlighted">Install</h2>
            <a v-if="commandAvailable" :href="docsURL" target="_blank" rel="noopener noreferrer" aria-label="Set up CLI (opens in a new tab)" class="inline-flex items-center gap-1 text-sm font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">Set up CLI<UIcon name="i-lucide-external-link" class="size-3.5" data-testid="setup-external-icon" aria-hidden="true" /></a>
          </div>
          <template v-if="commandAvailable">
            <CommandBlock :command="command" :label="`pinned CLI install command for ${name}`" />
            <p v-if="showRequirementNote" data-testid="requires-note" class="mt-2.5 text-xs leading-5 text-muted">Requires {{ requirementCount }} resource{{ requirementCount === 1 ? '' : 's' }}. agent-marketplace selects them automatically when <code class="font-mono text-toned">requires.expand</code> is enabled.</p>
          </template>
          <div v-else data-testid="unavailable-notice" role="status" aria-labelledby="unavailable-title" class="flex gap-2.5 rounded border border-default bg-(--am-color-bg-subtle) p-3 text-sm text-toned">
            <UIcon name="i-lucide-circle-alert" class="mt-0.5 size-4 shrink-0" :class="availability === 'no-artifact' ? 'text-warning' : 'text-error'" data-testid="unavailable-status-icon" aria-hidden="true" />
            <div class="min-w-0">
              <p id="unavailable-title" class="font-semibold text-highlighted">Not available</p>
              <p class="mt-0.5 leading-6">{{ unavailableReason }}</p>
              <button v-if="availability === 'policy-blocked'" type="button" class="mt-1.5 text-sm font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary" aria-controls="security-panel" @click="selectTab('security')">View security details</button>
            </div>
          </div>
          <p class="sr-only" aria-live="polite">{{ copied === 'url' ? 'Detail URL copied.' : '' }}</p>
        </section>
      </div>

      <div v-if="hasPrerequisiteData" data-testid="relations-panes" class="marketplace-record__relations">
        <section data-testid="requires-section" class="marketplace-record__relation-pane" aria-labelledby="requires-heading">
          <div class="marketplace-record__pane-header">
            <div class="flex items-center gap-1.5">
              <UIcon name="i-lucide-arrow-up-right" class="size-3.5 shrink-0 text-muted" aria-hidden="true" />
              <h2 id="requires-heading" class="text-sm font-semibold text-highlighted">Requires</h2>
            </div>
            <span data-testid="requires-count" class="marketplace-record__pane-count">{{ resource.requires?.length ?? 0 }}</span>
          </div>
          <ResourceRelationPage v-if="resource.requires?.length" v-slot="{ entries, start }" :items="resource.requires" label="prerequisites">
            <div class="marketplace-record__relation-scroll" tabindex="0" role="group" aria-labelledby="requires-heading">
              <ul class="marketplace-record__relation-list">
                <li v-for="(requirement, index) in entries" :key="start + index" class="marketplace-record__relation-item">
                  <div class="flex min-w-0 items-center gap-2.5">
                    <span class="shrink-0 text-xs font-medium text-muted">{{ isResourceKind(requirement.kind) ? kindLabel(requirement.kind) : requirement.kind }}</span>
                    <NuxtLink v-if="resolvedRequirementRoute(requirement)" :to="resolvedRequirementRoute(requirement)" :prefetch="false" class="min-w-0 truncate font-mono text-sm font-semibold text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">{{ requirement.name }}</NuxtLink>
                    <span v-else class="min-w-0 truncate font-mono text-sm font-semibold text-highlighted">{{ requirement.name }}</span>
                    <span data-testid="requirement-badge" class="ml-auto inline-flex shrink-0 items-center rounded border px-1.5 py-0.5 text-xs font-medium" :class="requirementBadgeClass(requirement)">{{ requirementBadge(requirement) }}</span>
                  </div>
                  <p v-if="requirement.registry || requirement.path" class="mt-0.5 break-all font-mono text-xs text-muted"><template v-if="requirement.registry">{{ requirement.registry }}</template><template v-if="requirement.registry && requirement.path"> · </template>{{ requirement.path }}</p>
                </li>
              </ul>
            </div>
          </ResourceRelationPage>
          <p v-else class="mt-2.5 text-sm text-muted">This resource declares no requirements.</p>
        </section>

        <section data-testid="required-by-section" class="marketplace-record__relation-pane" aria-labelledby="required-by-heading">
          <div class="marketplace-record__pane-header">
            <div class="flex items-center gap-1.5">
              <UIcon name="i-lucide-arrow-down-left" class="size-3.5 shrink-0 text-muted" aria-hidden="true" />
              <h2 id="required-by-heading" class="text-sm font-semibold text-highlighted">Required by</h2>
            </div>
            <span v-if="resource.required_by" data-testid="required-by-count" class="marketplace-record__pane-count">{{ resource.required_by.length }}</span>
          </div>
          <ResourceRelationPage v-if="resource.required_by?.length" v-slot="{ entries }" :items="resource.required_by" label="dependents">
            <div class="marketplace-record__relation-scroll" tabindex="0" role="group" aria-labelledby="required-by-heading">
              <ul class="marketplace-record__relation-list">
                <li v-for="dependent in entries" :key="`${dependent.registry}:${dependent.kind}:${dependent.name}`" class="marketplace-record__relation-item">
                  <div class="flex min-w-0 items-center gap-2.5">
                    <span class="shrink-0 text-xs font-medium text-muted">{{ isNavigableResourceKind(dependent.kind) ? kindLabel(dependent.kind) : dependent.kind }}</span>
                    <NuxtLink v-if="isNavigableResourceKind(dependent.kind) && resourceRelationRoute(dependent)" :to="resourceRelationRoute(dependent)" :prefetch="false" class="min-w-0 truncate font-mono text-sm font-semibold text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">{{ dependent.name }}</NuxtLink>
                    <span v-else class="min-w-0 truncate font-mono text-sm font-semibold text-highlighted">{{ dependent.name }}</span>
                    <span v-if="dependent.registry && dependent.registry !== registry" class="ml-auto min-w-0 max-w-[40%] truncate font-mono text-xs text-muted">{{ dependent.registry }}</span>
                  </div>
                </li>
              </ul>
            </div>
          </ResourceRelationPage>
          <p v-else-if="resource.required_by" class="mt-2.5 text-sm text-muted">None.</p>
          <p v-else class="mt-2.5 text-sm text-muted">Dependents are unknown because some revisions are not yet indexed.</p>
        </section>
      </div>
    </div>

    <div class="mt-6 border-b border-default">
      <div role="tablist" aria-label="Resource details" class="flex gap-1 overflow-x-auto">
        <button v-for="tab in ([['content', 'Content'], ['security', 'Security'], ['revisions', 'Revisions'], ['registry', 'Registry'], ['technical', 'Technical details']] as const)" :id="`${tab[0]}-tab`" :key="tab[0]" type="button" role="tab" :aria-selected="activeTab === tab[0]" :aria-controls="`${tab[0]}-panel`" class="shrink-0 border-b-2 px-3 py-3 text-sm font-medium focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary" :class="activeTab === tab[0] ? 'border-primary text-highlighted' : 'border-transparent text-muted hover:text-highlighted'" @click="selectTab(tab[0])">{{ tab[1] }}</button>
      </div>
    </div>

    <section v-if="activeTab === 'content'" id="content-panel" role="tabpanel" aria-labelledby="content-tab" class="py-6">
      <section v-if="resource.plugin" aria-labelledby="plugin-members-title" class="pb-5">
        <h2 id="plugin-members-title" class="text-lg font-semibold text-highlighted">Bundled resources</h2>
        <p v-if="resource.plugin.version" class="text-sm text-muted">Version <span>{{ resource.plugin.version }}</span></p>
        <ul class="mt-3 border-y border-default [&>*:not(:last-child)]:border-b [&>*:not(:last-child)]:border-default">
          <li v-for="member in resource.plugin.members" :key="`${member.kind}:${member.name}`" class="flex items-baseline gap-3 py-3">
            <span class="text-xs font-medium text-muted">{{ kindLabel(member.kind) }}</span>
            <span class="font-mono text-sm font-semibold text-highlighted">{{ member.name }}</span>
          </li>
        </ul>
      </section>
      <div v-if="inspection">
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-default pb-3">
          <div class="min-w-0 flex-1">
            <select v-if="selectableFiles.length > 1" id="inspection-file" v-model="selectedDigest" aria-label="Inspection file" class="block max-w-full rounded border border-(--am-color-border-control) bg-(--am-color-bg-control) px-2.5 py-1.5 font-mono text-sm text-highlighted focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-(--am-color-action-focus-ring)">
              <option v-for="file in selectableFiles" :key="file.content_digest" :value="file.content_digest">{{ file.path }}</option>
            </select>
            <p v-else class="truncate font-mono text-sm font-medium text-highlighted" :title="selectedFile?.path">{{ selectedFile?.path || inspection.primary_path }}</p>
          </div>
          <div v-if="hasContentPreview" class="inline-flex shrink-0 rounded border border-default bg-(--am-color-bg-subtle) p-0.5" aria-label="Content view">
            <button type="button" class="rounded px-2.5 py-1 text-xs font-medium" :class="contentMode === 'preview' ? 'bg-(--am-color-bg-raised) text-highlighted shadow-sm' : 'text-muted'" :aria-pressed="contentMode === 'preview'" @click="contentMode = 'preview'">Preview</button>
            <button type="button" class="rounded px-2.5 py-1 text-xs font-medium" :class="contentMode === 'raw' ? 'bg-(--am-color-bg-raised) text-highlighted shadow-sm' : 'text-muted'" :aria-pressed="contentMode === 'raw'" @click="contentMode = 'raw'">Raw</button>
          </div>
        </div>

        <div v-if="collectionMembers !== undefined && contentMode === 'preview'" data-testid="collection-members" class="py-5">
          <div class="flex flex-wrap items-baseline justify-between gap-2">
            <h2 class="text-lg font-semibold text-highlighted">Collection resources</h2>
            <span class="text-sm text-muted">{{ collectionMembers.length }} resource{{ collectionMembers.length === 1 ? '' : 's' }}</span>
          </div>
          <ul v-if="collectionMembers.length" class="mt-3 border-y border-default [&>*:not(:last-child)]:border-b [&>*:not(:last-child)]:border-default">
            <li v-for="member in collectionMembers" :key="`${member.kind}:${member.name}:${member.to}`" class="py-3">
              <div class="flex min-w-0 items-baseline gap-3">
                <span class="shrink-0 text-xs font-medium text-muted">{{ kindLabel(member.kind) }}</span>
                <NuxtLink v-if="member.to" :to="member.to" class="min-w-0 truncate font-mono text-sm font-semibold text-primary underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary">{{ member.name }}</NuxtLink>
                <span v-else class="min-w-0 truncate font-mono text-sm font-semibold text-highlighted">{{ member.name }}</span>
              </div>
              <p v-if="member.description" class="mt-1 text-sm leading-6 text-toned">{{ member.description }}</p>
            </li>
          </ul>
          <p v-else class="mt-3 text-sm text-muted">This collection does not contain any resources.</p>
        </div>
        <div v-else-if="selectedIsImage && selectedImageURL && contentMode === 'preview'" class="py-5">
          <img :src="selectedImageURL" alt="Contained resource preview" class="max-h-96 max-w-full object-contain" loading="lazy" referrerpolicy="no-referrer">
        </div>
        <div v-else-if="selectedContent !== undefined && selectedIsMarkdown && contentMode === 'preview'" class="py-6">
          <div class="marketplace-markdown" data-testid="safe-markdown" v-html="renderedContent" />
        </div>
        <pre v-else-if="selectedContent !== undefined" :data-testid="selectedIsPrimary ? 'escaped-raw' : 'escaped-selected-raw'" aria-label="Escaped raw inspection text" class="my-5 max-h-[70vh] overflow-auto whitespace-pre-wrap wrap-break-word rounded border border-(--am-color-code-border) bg-(--am-color-code-bg) p-4 font-mono text-xs leading-6 text-(--am-color-code-text)" v-html="highlightedContent" />
        <p v-else-if="loadingDigest === selectedFile?.content_digest" class="py-6 text-sm text-toned" role="status" aria-live="polite">Loading {{ selectedFile.path }}…</p>
        <p v-else-if="selectedContentUnavailable || !selectedIsImage" class="my-5 border-l-2 border-warning pl-3 text-sm text-toned" role="status">{{ selectedIsPrimary ? 'Primary content is unavailable or intentionally withheld for safe inspection.' : 'This file is unavailable for safe inspection.' }}</p>
      </div>
      <p v-else class="text-sm text-muted">No resource content is available for preview.</p>
    </section>

    <section v-else-if="activeTab === 'security'" id="security-panel" role="tabpanel" aria-labelledby="security-tab" class="py-6">
      <div class="space-y-6">
        <section>
          <div class="flex flex-wrap items-start justify-between gap-4">
            <div>
              <h2 class="text-lg font-semibold text-highlighted">Marketplace policy</h2>
              <p class="mt-1 text-sm font-medium text-highlighted">{{ assessmentDecision }}</p>
            </div>
            <time class="text-sm text-muted" :datetime="resource.assessment.assessed_at">Scanned {{ assessedAt }}</time>
          </div>
        </section>

        <section>
          <h3 class="text-base font-semibold text-highlighted">Marketplace analyzer</h3>
          <p class="mt-1 text-sm text-toned">Version: {{ resource.assessment.analyzer_version }}</p>
          <ul v-if="findings.length" class="mt-4 space-y-3" aria-label="Security findings">
            <li v-for="finding in displayFindings" :id="`finding-${finding.index}`" :key="finding.index" class="border-l-2 border-warning pl-4 text-sm text-highlighted">
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span class="font-semibold">{{ finding.code }}</span>
                <span class="font-medium text-warning">Severity: {{ finding.severity }}</span>
                <span v-if="finding.policy" class="text-muted">Policy: {{ finding.policy }}</span>
              </div>
              <p v-if="finding.path" class="mt-1 font-mono text-xs text-muted">{{ finding.path }}<template v-if="finding.startByte !== undefined">:{{ finding.startByte }}-{{ finding.endByte ?? finding.startByte }}</template><template v-else-if="finding.line !== undefined">:{{ finding.line }}<template v-if="finding.column !== undefined">:{{ finding.column }}</template></template></p>
              <p v-if="finding.message" class="mt-1">{{ finding.message }}</p>
              <button v-if="selectedContent !== undefined && finding.path === selectedFile?.path && finding.startByte !== undefined && finding.endByte !== undefined" type="button" class="mt-2 text-xs font-medium text-primary underline-offset-4 hover:underline" @click="selectTab('content'); contentMode = 'raw'">View highlighted range</button>
            </li>
          </ul>
          <p v-else class="mt-4 text-sm text-toned"><span class="font-medium text-highlighted">Automated scan: no issues detected.</span> Automated analysis is limited and is not a safety endorsement.</p>
        </section>

        <section v-for="report in advisoryReports" :key="report.tool" class="border-t border-default pt-5">
          <h3 class="text-base font-semibold text-highlighted">{{ report.tool === 'skillspector' ? 'SkillSpector' : report.tool }}</h3>
          <p class="mt-1 text-sm font-medium text-highlighted">{{ advisoryStatusLabel(report.status) }}</p>
          <p v-if="report.version" class="mt-1 text-sm text-toned">Version: {{ report.version }}</p>
          <ul v-if="report.findings?.length" class="mt-4 space-y-3" :aria-label="`${report.tool === 'skillspector' ? 'SkillSpector' : report.tool} findings`">
            <li v-for="(finding, index) in report.findings" :key="`${finding.code}-${index}`" class="border-l-2 border-default pl-4 text-sm text-highlighted">
              <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                <span class="font-semibold">{{ finding.code }}</span>
                <span class="font-medium text-muted">Severity: {{ finding.severity }}</span>
              </div>
              <p v-if="finding.path" class="mt-1 font-mono text-xs text-muted">{{ finding.path }}</p>
              <p class="mt-1">{{ finding.summary }}</p>
            </li>
          </ul>
          <p v-else-if="report.status === 'complete' || report.status === 'complete_with_caveats'" class="mt-4 text-sm text-toned">
            No findings reported.
          </p>
          <p class="mt-4 text-sm text-muted">This report does not affect Marketplace policy.</p>
        </section>

        <p v-if="kind === 'skill' && !hasSkillSpectorReport" class="border-t border-default pt-5 text-sm text-muted" role="status">
          No SkillSpector report for this revision
        </p>

        <details class="border-t border-default pt-4">
          <summary class="cursor-pointer text-sm font-medium text-highlighted">Analyzer and assessment parameters</summary>
          <dl class="mt-4 border-y border-default [&>*:not(:last-child)]:border-b [&>*:not(:last-child)]:border-default">
            <div v-for="entry in [{ label: 'Assessment digest', value: resource.assessment.assessment_digest }, { label: 'Policy digest', value: resource.assessment.policy_digest }, { label: 'Inspection manifest digest', value: resource.assessment.inspection_manifest_digest }]" :key="entry.label" class="grid gap-2 py-3 sm:grid-cols-[12rem_minmax(0,1fr)_auto] sm:items-center">
              <dt class="text-sm text-muted">{{ entry.label }}</dt>
              <dd class="font-mono text-sm text-highlighted" :title="entry.value">{{ shortIdentifier(entry.value) }}</dd>
              <CopyButton :copied="copied === `security-${entry.label}`" :copy-label="`Copy ${entry.label}`" :copied-label="`${entry.label} copied`" icon-only @click="copy(entry.value, `security-${entry.label}`)" />
            </div>
          </dl>
        </details>
      </div>
    </section>

    <section v-else-if="activeTab === 'revisions'" id="revisions-panel" role="tabpanel" aria-labelledby="revisions-tab" class="py-6">
      <div class="flex flex-wrap items-baseline justify-between gap-3">
        <div>
          <h2 id="revision-history-heading" class="text-lg font-semibold text-highlighted">Revision history</h2>
          <p class="mt-1 text-sm text-toned">Each row identifies an exact, content-addressed revision.</p>
        </div>
        <span class="text-xs text-muted">{{ revisionHistory.length }} revision{{ revisionHistory.length === 1 ? '' : 's' }}</span>
      </div>
      <p v-if="revisionsError" class="mt-4 border-l-2 border-warning pl-3 text-sm text-toned" role="status" aria-live="polite">Revision history is unavailable. The selected revision remains available.</p>
      <ol v-else-if="showRevisionHistory" class="mt-4 border-y border-default [&>*:not(:last-child)]:border-b [&>*:not(:last-child)]:border-default" aria-label="Resource revision history">
        <li v-for="revision in revisionHistory" :key="revision.content_digest" class="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2 px-2 py-3" :class="isSelectedRevision(revision) ? 'bg-(--am-color-bg-subtle)' : ''">
          <NuxtLink v-if="revisionURL(revision)" :to="revisionURL(revision)" class="flex min-w-0 items-center gap-2 rounded focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary" :aria-current="isSelectedRevision(revision) ? 'page' : undefined">
            <UIcon v-if="isSelectedRevision(revision)" name="i-lucide-circle-check" class="size-4 shrink-0 text-primary" aria-hidden="true" />
            <span>
              <span class="block text-sm font-medium" :class="isSelectedRevision(revision) ? 'text-highlighted' : 'text-primary'">Scanned {{ formatDate(revision.assessment.assessed_at) }}</span>
              <span class="mt-0.5 flex items-center gap-2 text-xs text-muted">
                <span v-if="isCurrentRevision(revision)">Latest</span>
                <span :class="revisionStatusClass(revision)">{{ resourceAvailabilityCopy(revision, acquisition, kind).label }}</span>
              </span>
            </span>
          </NuxtLink>
          <div class="ml-auto flex items-center gap-2">
            <span class="font-mono text-xs text-muted" :title="revision.content_digest">{{ revisionLabel(revision) }}</span>
            <CopyButton :copied="copied === `revision-${revision.content_digest}`" :copy-label="`Copy revision ${revisionLabel(revision)}`" copied-label="Revision copied" icon-only @click="copy(revision.content_digest, `revision-${revision.content_digest}`)" />
          </div>
        </li>
      </ol>
    </section>

    <section v-else-if="activeTab === 'registry'" id="registry-panel" role="tabpanel" aria-labelledby="registry-tab" class="py-6">
      <RegistryOverview v-if="registryDetails" :registry="registryDetails" :operator="operator" />
      <p v-else class="text-sm text-muted">Registry details are unavailable.</p>
    </section>

    <section v-else id="technical-panel" role="tabpanel" aria-labelledby="technical-tab" class="py-6">
      <!-- Provenance reads as a record, so it is set as label/value pairs in mono
           rather than as prose. -->
      <h2 class="text-lg font-semibold text-highlighted">Technical details</h2>
      <dl class="mt-4 border-y border-default [&>*:not(:last-child)]:border-b [&>*:not(:last-child)]:border-default">
        <div v-for="entry in technicalEntries" :key="entry.label" class="grid gap-2 py-3 sm:grid-cols-[10rem_minmax(0,1fr)_auto] sm:items-start sm:gap-4">
          <dt class="text-sm font-medium text-muted">{{ entry.label }}</dt>
          <dd class="min-w-0 break-all font-mono text-sm text-highlighted" :title="entry.value">{{ entry.value }}</dd>
          <CopyButton v-if="entry.copyable" :copied="copied === `technical-${entry.label}`" :copy-label="`Copy ${entry.label}`" :copied-label="`${entry.label} copied`" icon-only @click="copy(entry.value, `technical-${entry.label}`)" />
        </div>
      </dl>
      <div v-if="imageFiles.length || binaryFiles.length" class="mt-6">
        <h3 class="text-base font-semibold text-highlighted">Additional files</h3>
        <div v-if="imageFiles.length" class="mt-4 grid gap-4 sm:grid-cols-2">
          <figure v-for="file in imageFiles" :key="file.path">
            <img :src="inspectionFileURL(file.content_digest)" :alt="`Contained preview ${file.path}`" class="max-h-64 max-w-full object-contain" loading="lazy" referrerpolicy="no-referrer">
            <figcaption class="mt-2 break-all font-mono text-xs text-muted">{{ file.path }} · {{ file.content_digest }}</figcaption>
          </figure>
        </div>
        <div v-if="binaryFiles.length" class="mt-4 text-sm text-muted">
          <p class="font-medium text-highlighted">Binary metadata (not rendered)</p>
          <ul class="mt-2 space-y-1 font-mono text-xs"><li v-for="file in binaryFiles" :key="file.path">{{ file.path }} · {{ file.media_type }} · {{ file.content_digest }} · {{ file.size }} bytes</li></ul>
        </div>
      </div>
    </section>
  </article>
</template>
