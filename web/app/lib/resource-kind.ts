import { RESOURCE_KINDS } from '~/types/marketplace'
import type { ResourceKind, ScopedResourceKind } from '~/types/marketplace'

export function isScopedResourceKind(value: string): value is ScopedResourceKind {
  return /^[a-z][a-z0-9-]{0,63}\/[a-z][a-z0-9-]{0,63}$/.test(value)
}

export function isBaseResourceKind(value: string): value is typeof RESOURCE_KINDS[number] {
  return (RESOURCE_KINDS as readonly string[]).includes(value)
}

export function isResourceKind(value: string): value is ResourceKind {
  return isBaseResourceKind(value) || value === 'target-profile' || isScopedResourceKind(value)
}
