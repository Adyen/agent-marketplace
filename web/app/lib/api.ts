import type {
  ApiFetcher,
  InspectionFile,
  ResourceKind,
  SearchParams,
} from '~/types/marketplace'
import { isScopedResourceKind } from '~/lib/resource-kind'
import { normalizeInspectionManifest, normalizeMarketplace, normalizeResourceRevision, normalizeResourceRevisions, normalizeSearchResult, normalizeRegistry, normalizeRegistryHistory, normalizeRegistrySummaries, normalizeWellKnown } from '~/lib/validation'
import { apiPath, devApiProxyTargets, isAbsoluteApiBase, wellKnownPath } from '~/lib/api-base'

export { apiPath, devApiProxyTargets, isAbsoluteApiBase, normalizeApiBase, wellKnownPath } from '~/lib/api-base'
export { isResourceKind } from '~/lib/resource-kind'

const placeRead = { headers: { 'X-Agent-Marketplace-Features': 'adapter-place-v1' } }

function placeReadOptions(kind: ResourceKind) {
  return kind === 'adapter' || isScopedResourceKind(kind) ? placeRead : undefined
}

function scopedInspectionOptions(kind: ResourceKind) {
  return isScopedResourceKind(kind) ? placeRead : undefined
}

export function selectMarketplacePublicApiBase(isDev: boolean, publicBase: string | undefined): string | undefined {
  return isDev && devApiProxyTargets(publicBase) ? '/' : publicBase
}

// The private base is evaluated only by the SSR process. It must never be
// passed to client-side code, where Nuxt only exposes runtimeConfig.public.
export function selectMarketplaceApiBase(isServer: boolean, publicBase: string | undefined, internalBase: string | undefined): string | undefined {
  return isServer && internalBase?.trim() ? internalBase : publicBase
}

export function selectMarketplaceFetcher(isServer: boolean, apiBase: string | undefined, requestFetcher: ApiFetcher, clientFetcher: ApiFetcher): ApiFetcher {
  return isServer && !isAbsoluteApiBase(apiBase) ? requestFetcher : clientFetcher
}

export function serializeSearchQuery(params: SearchParams): Record<string, string | number | string[]> {
  const query: Record<string, string | number | string[]> = { sort: 'installations' }
  if (params.q.trim()) query.q = params.q.trim()
  if (params.kind) query.kind = params.kind
  const registries = params.registry.map(registry => registry.trim()).filter(Boolean)
  if (registries.length) query.registry = registries
  if (params.offset > 0) query.offset = params.offset
  if (params.limit > 0) query.limit = params.limit
  return query
}

export function createMarketplaceApi(fetcher: ApiFetcher, apiBase?: string) {
  const headers = { 'X-Agent-Marketplace-Plugins': '1' }
  return {
    getWellKnown: () => fetcher<unknown>(wellKnownPath(apiBase), { headers }).then(normalizeWellKnown),
    getInstance: () => fetcher<unknown>(apiPath(apiBase, '/instance')).then(normalizeMarketplace),
    listRegistries: () => fetcher<unknown>(apiPath(apiBase, '/registries')).then(normalizeRegistrySummaries),
    getRegistry: (registry: string) => fetcher<unknown>(registryPath(apiBase, registry)).then(normalizeRegistry),
    getRegistryHistory: (registry: string) => fetcher<unknown>(registryHistoryPath(apiBase, registry)).then(normalizeRegistryHistory),
    search: (params: SearchParams) =>
      fetcher<unknown>(apiPath(apiBase, '/search'), {
        headers: { ...placeRead.headers, ...headers },
        query: serializeSearchQuery(params),
      }).then(normalizeSearchResult),
    getResource: (registry: string, kind: ResourceKind, name: string) =>
      fetcher<unknown>(resourcePath(apiBase, registry, kind, name), placeReadOptions(kind)).then(payload => normalizeResourceRevision(payload, { registry, kind, name })),
    listResourceRevisions: (registry: string, kind: ResourceKind, name: string) =>
      fetcher<unknown>(resourceRevisionsPath(apiBase, registry, kind, name), placeReadOptions(kind)).then(payload => normalizeResourceRevisions(payload, { kind, name })),
    getResourceRevision: (registry: string, kind: ResourceKind, name: string, revision: string) =>
      fetcher<unknown>(resourceRevisionPath(apiBase, registry, kind, name, revision), placeReadOptions(kind)).then(payload => normalizeResourceRevision(payload, { registry, kind, name, contentDigest: revision })),
    getResourceInspection: (registry: string, kind: ResourceKind, name: string, revision: string) =>
      fetcher<unknown>(resourceInspectionPath(apiBase, registry, kind, name, revision), scopedInspectionOptions(kind)).then(payload => normalizeInspectionManifest(payload, { registry, kind, name, contentDigest: revision })),
    getResourceInspectionContent: (registry: string, kind: ResourceKind, name: string, revision: string, mediaType: InspectionFile['media_type'] = 'text/plain') =>
      fetcher<string | Blob>(resourceInspectionContentPath(apiBase, registry, kind, name, revision), { ...scopedInspectionOptions(kind), responseType: isRasterMediaType(mediaType) ? 'blob' : 'text' }),
    getResourceInspectionFile: (registry: string, kind: ResourceKind, name: string, revision: string, digest: string, mediaType?: InspectionFile['media_type']) =>
      fetcher<string | Blob>(resourceInspectionFilePath(apiBase, registry, kind, name, revision, digest), { ...scopedInspectionOptions(kind), responseType: isRasterMediaType(mediaType) ? 'blob' : 'text' }),
  }
}

export function isRasterMediaType(value: string | undefined): boolean {
  return value === 'image/png' || value === 'image/jpeg' || value === 'image/gif' || value === 'image/webp'
}

export function registryPath(apiBase: string | undefined, registry: string): string {
  return apiPath(apiBase, `/registries/${encodeURIComponent(registry)}`)
}

export function registryHistoryPath(apiBase: string | undefined, registry: string): string {
  return apiPath(apiBase, `/registries/${encodeURIComponent(registry)}/history`)
}

export function resourcePath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string): string {
  return apiPath(apiBase, `/resources/${encodeURIComponent(registry)}/${encodeURIComponent(kind)}/${encodeURIComponent(name)}`)
}

export function resourceRevisionPath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string, revision: string): string {
  return apiPath(apiBase, `/resources/${encodeURIComponent(registry)}/${encodeURIComponent(kind)}/${encodeURIComponent(name)}/revisions/${encodeURIComponent(revision)}`)
}

export function resourceRevisionsPath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string): string {
  return apiPath(apiBase, `/resources/${encodeURIComponent(registry)}/${encodeURIComponent(kind)}/${encodeURIComponent(name)}/revisions`)
}

export function resourceInspectionPath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string, revision: string): string {
  return `${resourceRevisionPath(apiBase, registry, kind, name, revision)}/inspection`
}

export function resourceInspectionContentPath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string, revision: string): string {
  return `${resourceInspectionPath(apiBase, registry, kind, name, revision)}/content`
}

export function resourceInspectionFilePath(apiBase: string | undefined, registry: string, kind: ResourceKind, name: string, revision: string, digest: string): string {
  return `${resourceInspectionContentPath(apiBase, registry, kind, name, revision)}/${encodeURIComponent(digest)}`
}
