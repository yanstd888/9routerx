// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
export type ModelTestStatus = 'ok' | 'error' | 'blocked' | 'testing'

// Only a hard failure proves a model is dead. "blocked" is an account cooldown
// that resolves on its own; disabling on it removes the model from /v1/models
// and every combo permanently for a temporary condition.
export function isDeadProbeStatus(status: ModelTestStatus | undefined): boolean {
  return status === 'error'
}

export interface ModelTestVerdict {
  status: 'ok' | 'error' | 'blocked'
  error: string | null
  connectionId?: string
}

export function parseModelTestVerdict(res: {
  ok: boolean
  status?: number
  error?: string
  note?: string
  blocked?: boolean
  resetAt?: string
  connectionId?: string
  locked?: boolean
  lockedUntil?: string
}): ModelTestVerdict {
  if (res.ok) {
    // An inconclusive probe (upstream hung, proxy cut it off) reaches here as a
    // non-failure. Show why instead of a plain green badge that reads as "the
    // model works".
    if (res.note) {
      return {
        status: 'ok',
        error: `${res.note} — treat as unverified`,
        connectionId: res.connectionId,
      }
    }
    // A green probe reached one account and may have cleared it, but a second
    // account for this model can still be parked under a cooldown (L-1b). Say
    // so instead of reporting a plain green badge that hides it.
    if (res.locked) {
      const reset = formatResetAt(res.lockedUntil)
      return {
        status: 'ok',
        error: reset ? `OK (another account cooling until ${reset})` : 'OK (another account cooling)',
        connectionId: res.connectionId,
      }
    }
    return { status: 'ok', error: null, connectionId: res.connectionId }
  }
  const err = res.error || 'Model test failed'
  // The probe resolver may choose any healthy connection. Naming it lets an
  // operator tell a dead model from one account in cooldown.
  const via = res.connectionId ? ` (via ${res.connectionId})` : ''

  // The backend owns this verdict. It knows whether the account was parked
  // (temporary, resolves on its own) or whether the model was actually asked
  // and refused — a distinction no amount of string matching in the SPA can
  // make reliably, since the gateway's own wording differs from a provider's
  // and a model-scoped quota refusal never clears by waiting.
  if (res.blocked) {
    const reset = formatResetAt(res.resetAt)
    return {
      status: 'blocked',
      error: (reset ? `Blocked (cooldown until ${reset})` : err) + via,
      connectionId: res.connectionId,
    }
  }

  return { status: 'error', error: err + via, connectionId: res.connectionId }
}

// The gateway speaks RFC3339; operators read local time. Every other reset in
// this view (quota rows at :860) is rendered the same way, and a raw
// "2026-10-09T03:00:00Z" on a dashboard row is not something a human can act on.
function formatResetAt(resetAt?: string): string {
  if (!resetAt) return ''
  const parsed = new Date(resetAt)
  return Number.isNaN(parsed.getTime()) ? resetAt : parsed.toLocaleString()
}

export interface CheckAllSummary {
  passed: number
  failed: number
  blocked: number
  total: number
  severity: 'ok' | 'error' | 'blocked' | null
  message: string | null
}

export function formatCheckAllSummary(statuses: Record<string, ModelTestStatus>): CheckAllSummary {
  const vals = Object.values(statuses).filter((s) => s !== 'testing')
  const passed = vals.filter((s) => s === 'ok').length
  const failed = vals.filter((s) => s === 'error').length
  const blocked = vals.filter((s) => s === 'blocked').length
  const total = vals.length

  if (total === 0 || (failed === 0 && blocked === 0)) {
    return { passed, failed, blocked, total, severity: total > 0 ? 'ok' : null, message: null }
  }

  let severity: 'error' | 'blocked' = 'error'
  let msg = ''

  if (failed === 0 && blocked > 0) {
    severity = 'blocked'
    msg = `${passed} passed · ${blocked} blocked — see per-row status.`
  } else if (failed > 0 && blocked === 0) {
    severity = 'error'
    msg = `${passed} passed · ${failed} failed — see per-row status.`
  } else {
    severity = 'error'
    msg = `${passed} passed · ${failed} failed · ${blocked} blocked — see per-row status.`
  }

  return { passed, failed, blocked, total, severity, message: msg }
}

export function getBlockedModelIds(statuses: Record<string, ModelTestStatus>): string[] {
  return Object.entries(statuses)
    .filter(([, s]) => s === 'blocked')
    .map(([id]) => id)
}

// A sweep must end with a terminal status for every id it started. A probe
// whose fetch neither resolves nor rejects, or a worker that exits early,
// otherwise leaves 'testing' rows that formatCheckAllSummary filters out —
// the summary total no longer matches the visible table.
export function finalizeSweepStatuses(
  statuses: Record<string, ModelTestStatus>,
  ids: string[],
): Record<string, ModelTestStatus> {
  const finalized = { ...statuses }
  for (const id of ids) {
    if (finalized[id] === 'testing') finalized[id] = 'error'
  }
  return finalized
}
