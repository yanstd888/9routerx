// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id

// /api/settings returns raw entries. Also accept the parsed ProviderStrategy
// shape, which separates connection rotation from proxy rotation.

export type ProviderStrategyEntry = Record<string, unknown>
export const DEFAULT_CONNECTION_STRATEGY = 'round-robin'
export const DEFAULT_STICKY_LIMIT = 5

export function isConnectionRoundRobin(entry: ProviderStrategyEntry | undefined | null, fallback?: string): boolean {
  const strategy = entry?.connRotateStrategy || entry?.fallbackStrategy || fallback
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
  if (proxyRotate) {
    out.rotateStrategy = proxyRotate
  } else {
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
  if (enabled) {
    const limit = stickyLimitOf({ stickyLimit: sticky })
    out.fallbackStrategy = DEFAULT_CONNECTION_STRATEGY
    out.stickyRoundRobinLimit = limit
    out.stickyLimit = limit
  } else {
    out.fallbackStrategy = 'fill-first'
    delete out.stickyRoundRobinLimit
    delete out.stickyLimit
  }
  return out
}
