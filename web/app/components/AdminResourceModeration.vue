<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { AdminError, createAdminApi } from '~/lib/admin'
import type { AdminResourceReview } from '~/lib/admin'

const props = defineProps<{ registryId: string }>()
const resources = ref<AdminResourceReview[]>([])
const pending = ref(true)
const loaded = ref(false)
const loadError = ref('')
const actionErrors = ref<Record<string, string>>({})
const failedActions = ref(new Set<string>())
const busy = ref('')
let disposed = false
let requestID = 0

function coordinateKey(resource: Pick<AdminResourceReview, 'registry_id' | 'kind' | 'name'>) {
  return `${resource.registry_id}\0${resource.kind}\0${resource.name}`
}

function hasSecurityWarning(resource: AdminResourceReview) {
  return resource.assessment_decision === 'warn' &&
    (resource.findings.length > 0 || resource.advisory_reports.some(report => (report.findings?.length || 0) > 0))
}

function moderationStatus(resource: AdminResourceReview) {
  if (resource.status === 'accepted') return 'Accepted for current content and findings'
  if (resource.status === 'rejected') return 'Rejected'
  return hasSecurityWarning(resource) ? 'Security warning' : 'Not reviewed'
}

function actionDisabled(resource: AdminResourceReview) {
  return pending.value || !!busy.value || failedActions.value.has(coordinateKey(resource))
}

function actionLoading(resource: AdminResourceReview) {
  return busy.value === coordinateKey(resource)
}

function advisoryStatus(status: string) {
  switch (status) {
    case 'complete': return 'Complete'
    case 'complete_with_caveats': return 'Complete with caveats'
    case 'partial': return 'Partial coverage'
    case 'failed': return 'Scan failed'
    default: return 'Not run'
  }
}

function errorMessage(value: unknown) {
  if (value instanceof AdminError) return `${value.code}: ${value.message}`
  return 'The moderation request could not be completed.'
}

async function load() {
  const id = props.registryId
  const currentRequest = ++requestID
  pending.value = true
  loadError.value = ''
  try {
    const result = await createAdminApi().resources(id)
    if (disposed || currentRequest !== requestID || props.registryId !== id) return
    resources.value = result.resources
    actionErrors.value = {}
    failedActions.value = new Set()
    loaded.value = true
  }
  catch (value) {
    if (!disposed && currentRequest === requestID && props.registryId === id) loadError.value = errorMessage(value)
  }
  finally {
    if (!disposed && currentRequest === requestID && props.registryId === id) pending.value = false
  }
}

async function moderate(resource: AdminResourceReview, action: 'accept' | 'reject' | 'lift') {
  if (busy.value || failedActions.value.has(coordinateKey(resource))) return
  const id = props.registryId
  const key = coordinateKey(resource)
  const request = ++requestID
  busy.value = key
  try {
    const updated = await createAdminApi().moderateResource(id, resource.kind, resource.name, {
      action,
      review_token: resource.review_token,
    })
    if (disposed || request !== requestID || props.registryId !== id) return
    if (updated.registry_id !== id || updated.kind !== resource.kind || updated.name !== resource.name) {
      throw new AdminError('invalid_response', 'The Marketplace returned a different resource review.')
    }
    resources.value = resources.value.map(current => coordinateKey(current) === key ? updated : current)
  }
  catch (value) {
    if (disposed || request !== requestID || props.registryId !== id) return
    actionErrors.value = { ...actionErrors.value, [key]: errorMessage(value) }
    failedActions.value = new Set(failedActions.value).add(key)
  }
  finally {
    if (!disposed && request === requestID && props.registryId === id) busy.value = ''
  }
}

watch(() => props.registryId, () => {
  requestID++
  resources.value = []
  actionErrors.value = {}
  failedActions.value = new Set()
  busy.value = ''
  loaded.value = false
  void load()
})

onMounted(load)
onBeforeUnmount(() => {
  disposed = true
  requestID++
})
</script>

<template>
  <section aria-labelledby="resource-moderation-heading" class="space-y-4 rounded-xl border border-default bg-[var(--am-color-bg-surface)] p-5">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 id="resource-moderation-heading" class="text-lg font-semibold text-highlighted">Resource findings and moderation</h2>
        <p class="mt-1 text-sm text-toned">Reviews apply to this Registry ID and resource coordinate. Findings and assessment decisions remain visible after an action.</p>
      </div>
      <UButton color="neutral" variant="outline" size="sm" icon="i-lucide-refresh-cw" :disabled="pending || !!busy" :loading="pending" @click="load">Reload resources</UButton>
    </div>

    <p v-if="pending && !loaded" role="status" aria-busy="true" class="flex items-center gap-2 text-sm text-muted"><UIcon name="i-lucide-loader-circle" class="size-4 animate-spin" aria-hidden="true" />Loading source resources…</p>
    <p v-if="loadError" role="alert" class="rounded-md border border-error/40 bg-error/5 px-3 py-2 text-sm text-error">Resource reviews could not be loaded: {{ loadError }}</p>

    <div v-if="loaded && !resources.length && !loadError" class="rounded-lg border border-dashed border-default p-6 text-center text-sm text-muted">No current resources are available for this source.</div>
    <div class="space-y-3">
      <article v-for="resource in resources" :key="coordinateKey(resource)" class="space-y-4 rounded-lg border border-default p-4">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <h3 class="font-semibold text-highlighted">{{ resource.name }} <span class="font-normal text-muted">· {{ resource.kind }}</span></h3>
            <p class="mt-1 break-all font-mono text-xs text-muted">Source Registry ID: {{ resource.registry_id }}</p>
          </div>
          <div class="flex flex-wrap gap-2 text-xs">
            <span class="rounded-full border border-default px-2 py-1 text-toned">Assessment decision: {{ resource.assessment_decision }}</span>
            <span class="rounded-full border border-default px-2 py-1 text-toned">Moderation status: {{ moderationStatus(resource) }}</span>
          </div>
        </div>

        <dl class="grid gap-2 text-xs sm:grid-cols-2">
          <div><dt class="font-semibold uppercase tracking-wide text-muted">Content digest</dt><dd class="mt-1 break-all font-mono text-toned">{{ resource.content_digest }}</dd></div>
          <div><dt class="font-semibold uppercase tracking-wide text-muted">Reviewed evidence</dt><dd class="mt-1 break-all font-mono text-toned">{{ resource.evidence_digest }}</dd></div>
        </dl>

        <section aria-label="Current findings" class="space-y-2">
          <h4 class="text-sm font-semibold text-highlighted">Current findings</h4>
          <ul v-if="resource.findings.length" class="space-y-2">
            <li v-for="(finding, index) in resource.findings" :key="`${finding.code}-${index}`" class="rounded-md border border-warning/30 bg-warning/5 p-3 text-sm">
              <p class="font-medium text-highlighted">{{ finding.severity }} · {{ finding.code }}</p>
              <p v-if="finding.message" class="mt-1 text-toned">{{ finding.message }}</p>
              <p v-if="finding.policy" class="mt-1 text-xs text-muted">Policy outcome: {{ finding.policy }}</p>
              <p v-if="finding.location" class="mt-1 font-mono text-xs text-muted">{{ finding.location.path }}<template v-if="finding.location.line">:{{ finding.location.line }}</template></p>
            </li>
          </ul>
          <p v-else class="text-sm text-muted">No assessment findings were recorded.</p>
        </section>

        <section aria-label="Advisory reports" class="space-y-2">
          <h4 class="text-sm font-semibold text-highlighted">Advisory reports</h4>
          <ul v-if="resource.advisory_reports.length" class="space-y-2">
            <li v-for="(report, index) in resource.advisory_reports" :key="`${report.tool}-${index}`" class="rounded-md border border-default bg-[var(--am-color-bg-subtle)] p-3 text-sm">
              <div class="flex flex-wrap items-baseline justify-between gap-2">
                <p class="font-medium text-highlighted">{{ report.tool }}<span v-if="report.version" class="ml-1 text-xs text-muted">{{ report.version }}</span></p>
                <span class="text-xs text-toned">{{ advisoryStatus(report.status) }}</span>
              </div>
              <p v-if="report.reason" class="mt-1 text-xs text-muted">{{ report.reason }}</p>
              <ul v-if="report.findings?.length" class="mt-2 space-y-1">
                <li v-for="(finding, findingIndex) in report.findings" :key="`${finding.code}-${findingIndex}`" class="text-xs text-toned">
                  <span class="font-medium text-highlighted">{{ finding.severity }} · {{ finding.code }}</span>
                  <span> {{ finding.summary }}</span>
                  <span v-if="finding.path" class="ml-1 font-mono text-muted">({{ finding.path }})</span>
                </li>
              </ul>
            </li>
          </ul>
          <p v-else class="text-sm text-muted">No advisory reports were recorded.</p>
        </section>

        <p v-if="actionErrors[coordinateKey(resource)]" role="alert" class="rounded-md border border-error/40 bg-error/5 px-3 py-2 text-sm text-error">
          {{ actionErrors[coordinateKey(resource)] }} The displayed review was not changed. Reload resources to fetch current evidence.
        </p>

        <div class="flex flex-wrap gap-2 border-t border-default pt-3">
          <UButton v-if="resource.status !== 'rejected' && resource.status !== 'accepted' && hasSecurityWarning(resource)" color="warning" variant="outline" size="sm" :disabled="actionDisabled(resource)" :loading="actionLoading(resource)" @click="moderate(resource, 'accept')">Accept security risks</UButton>
          <UButton v-if="resource.status !== 'rejected'" color="error" variant="outline" size="sm" :disabled="actionDisabled(resource)" :loading="actionLoading(resource)" @click="moderate(resource, 'reject')">Reject resource</UButton>
          <UButton v-if="resource.status === 'rejected'" color="neutral" variant="outline" size="sm" :disabled="actionDisabled(resource)" :loading="actionLoading(resource)" @click="moderate(resource, 'lift')">Lift rejection</UButton>
        </div>
      </article>
    </div>
  </section>
</template>
