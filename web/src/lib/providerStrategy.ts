// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id

// Helpers for the per-provider strategy entry.
//
// The dashboard saves strategies through the raw settings blob, but it loads
// them through the parsed ProviderStrategy shape, which renames keys and folds
// fallback rotation into rotateStrategy. Writing a parsed entry back therefore
// leaves a derived rotateStrategy behind: turning round robin off deleted only
// fallbackStrategy and the backend kept rotating. These helpers convert one
// shape to the other and read the connection-rotation half unambiguously.

export type ProviderStrategyEntry = Record<string, unknown>

// isConnectionRoundRobin reports whether the entry rotates connections.
// ConnRotateStrategy is the parsed field; fallbackStrategy is the raw one.
export function isConnectionRoundRobin(entry: ProviderStrategyEntry | undefined | null): boolean {
  if (!entry) return false
  return entry.connRotateStrategy === 'round-robin' || entry.fallbackStrategy === 'round-robin'
}

// stickyLimitOf reads the sticky limit from either shape, defaulting to the
// backend's default (5) rather than pinning a single account.
export function stickyLimitOf(entry: ProviderStrategyEntry | undefined | null, fallback = 5): number {
  if (!entry) return fallback
  for (const raw of [entry.stickyLimit, entry.stickyRoundRobinLimit]) {
    const n = Number(raw)
    if (Number.isFinite(n) && n > 0) return n
  }
  return fallback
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
    const n = Number(sticky)
    const limit = Number.isFinite(n) && n > 0 ? n : 5
    out.fallbackStrategy = 'round-robin'
    out.stickyRoundRobinLimit = limit
    out.stickyLimit = limit
  } else {
    out.fallbackStrategy = 'fill-first'
    delete out.stickyRoundRobinLimit
    delete out.stickyLimit
  }
  return out
}
