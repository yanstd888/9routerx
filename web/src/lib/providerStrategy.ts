// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id

import { api, type Settings } from '../api/client'

// GET /api/settings returns raw entries. The parsed ProviderStrategy shape
// also has connRotateStrategy and can derive rotateStrategy from it.
export type ProviderStrategyEntry = Record<string, unknown>
export const DEFAULT_CONNECTION_STRATEGY = 'round-robin'
export const DEFAULT_STICKY_LIMIT = 5

export function isConnectionRoundRobin(entry: ProviderStrategyEntry | undefined | null, fallback?: string): boolean {
  // The stored choice wins over any stale parsed value. An empty choice inherits.
  const strategy = (entry?.fallbackStrategy ?? entry?.connRotateStrategy) || fallback
  // A bare rotateStrategy can belong to a proxy pool. Only keyed connection
  // cards pass that legacy field as a fallback ahead of the profile.
  if (!strategy) return !entry?.rotateStrategy
  return strategy === DEFAULT_CONNECTION_STRATEGY || strategy === 'roundrobin' ||
    strategy === 'sticky' || strategy === 'sticky-round-robin'
}

// stickyLimitOf reads the sticky limit from either shape, defaulting to the
// backend's default (5) rather than pinning a single account.
export function stickyLimitOf(entry: ProviderStrategyEntry | undefined | null, fallback?: number): number {
  for (const raw of [entry?.stickyLimit, entry?.stickyRoundRobinLimit, fallback]) {
    const n = Number(raw)
    if (Number.isFinite(n) && n > 0) return n
  }
  return DEFAULT_STICKY_LIMIT
}

// rawStrategyEntry folds a parsed entry back into the raw settings shape.
// Derived read-only fields are dropped and the proxy's own rotation is
// restored to rotateStrategy, so a later toggle cannot resurrect it.
export function rawStrategyEntry(entry: ProviderStrategyEntry | undefined | null): ProviderStrategyEntry {
  const out: ProviderStrategyEntry = { ...(entry || {}) }
  delete out.connRotateStrategy
  const proxyRotate = typeof out.proxyRotateStrategy === 'string' ? out.proxyRotateStrategy : ''
  delete out.proxyRotateStrategy
  if (entry?.fallbackStrategy !== undefined) return out
  if (proxyRotate) {
    out.rotateStrategy = proxyRotate
  } else if (entry?.connRotateStrategy !== undefined) {
    delete out.rotateStrategy
  }
  return out
}

// withConnectionRotation writes the connection-rotation half of an entry.
// enabled=false writes an explicit priority strategy instead of deleting the
// key: round robin is the backend default now, so an absent key would toggle
// itself back on.
export function withConnectionRotation(
  entry: ProviderStrategyEntry | undefined | null,
  enabled: boolean,
  sticky: number | string,
): ProviderStrategyEntry {
  const out = rawStrategyEntry(entry)
  Object.assign(out, connectionRotationPatch(enabled, Number(sticky)))
  if (!enabled) {
    delete out.stickyRoundRobinLimit
    delete out.stickyLimit
  }
  return out
}

// PATCH only the fields owned by this control. Omission keeps the old value,
// so disabling rotation must explicitly clear both sticky keys.
export function connectionRotationPatch(enabled: boolean, sticky: number) {
  const limit = stickyLimitOf({ stickyLimit: sticky })
  return {
    fallbackStrategy: enabled ? DEFAULT_CONNECTION_STRATEGY : 'fill-first',
    stickyLimit: enabled ? limit : null,
    stickyRoundRobinLimit: enabled ? limit : null,
  }
}

// A user can leave a detail page while its PATCH is in flight. Wait for that
// provider's write before reading it again, even across component remounts.
const pending = new Map<string, Promise<Settings>>()

export async function loadProviderSettings(id: string): Promise<Settings> {
  await pending.get(id)?.catch(() => {}) // the saving view reports failures
  return api.getSettings()
}

export async function patchProviderStrategy(id: string, fields: ProviderStrategyEntry): Promise<Settings> {
  const write = api.patchSettings({ providerStrategies: { [id]: fields } })
  pending.set(id, write)
  try {
    return await write
  } finally {
    if (pending.get(id) === write) pending.delete(id)
  }
}
