import type { ResourceKind } from '~/types/marketplace'
import { isResourceKind, isScopedResourceKind } from '~/lib/resource-kind'

// Route values are decoded by vue-router/Nuxt before they reach page setup. Keep
// this grammar deliberately narrower than a general URL segment: a slash (or an
// encoded slash) must never become part of a human-facing CLI locator.
const ROUTE_TOKEN_PATTERN = /^(?=.{1,256}$)[A-Za-z0-9](?:[A-Za-z0-9._:@+~ -]*[A-Za-z0-9._:@+~-])?$/

export function isSafeRouteToken(value: unknown): value is string {
  return typeof value === 'string' && ROUTE_TOKEN_PATTERN.test(value) && !value.includes('%')
}

export function routeParam(value: string | string[] | undefined, label: string): string {
  const candidate = Array.isArray(value) ? (value.length === 1 ? value[0] : undefined) : value
  if (!isSafeRouteToken(candidate)) {
    throw createError({ statusCode: 404, statusMessage: `Invalid ${label}` })
  }
  return candidate
}

export function resourceKindRouteParam(value: string | string[] | undefined, path: string, baseURL: string): ResourceKind {
  const candidate = Array.isArray(value) ? (value.length === 1 ? value[0] : undefined) : value
  if (typeof candidate === 'string' && isScopedResourceKind(candidate)) {
    const prefix = `${baseURL.replace(/\/$/, '')}/r/`
    const rawKind = path.startsWith(prefix) ? path.slice(prefix.length).split('/')[1] : undefined
    if (rawKind === encodeURIComponent(candidate)) return candidate
    throw createError({ statusCode: 404, statusMessage: 'Invalid resource kind' })
  }
  const kind = routeParam(value, 'resource kind')
  if (!isResourceKind(kind)) throw createError({ statusCode: 404, statusMessage: 'Resource kind not found' })
  return kind
}

export function registryAsyncDataKey(registry: string): string {
  return JSON.stringify(['marketplace-registry', registry])
}

export function registryHistoryAsyncDataKey(registry: string): string {
  return JSON.stringify(['marketplace-registry-history', registry])
}

export function resourceAsyncDataKey(registry: string, kind: ResourceKind, name: string): string {
  return JSON.stringify(['marketplace-resource', registry, kind, name])
}

export function revisionAsyncDataKey(registry: string, kind: ResourceKind, name: string, revision: string): string {
  return JSON.stringify(['marketplace-resource-revision', registry, kind, name, revision])
}

export function resourceInspectionAsyncDataKey(registry: string, kind: ResourceKind, name: string, revision: string): string {
  return JSON.stringify(['marketplace-resource-inspection', registry, kind, name, revision])
}

export function resourceInspectionContentAsyncDataKey(registry: string, kind: ResourceKind, name: string, revision: string): string {
  return JSON.stringify(['marketplace-resource-inspection-content', registry, kind, name, revision])
}

export function isSafeResourceRoute(registry: string, kind: string, name: string, revision?: string): boolean {
  return isSafeRouteToken(registry) && isResourceKind(kind) && isSafeRouteToken(name) && (revision === undefined || isSafeRouteToken(revision))
}
