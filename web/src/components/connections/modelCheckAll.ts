// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { formatApiError } from '../../api/client'

export type ModelTestStatus = 'ok' | 'error' | 'blocked' | 'skipped' | 'testing'

// Only a hard failure proves a model is dead. "blocked" is an account cooldown
// that resolves on its own; disabling on it removes the model from /v1/models
// and every combo permanently for a temporary condition.
export function isDeadProbeStatus(status: ModelTestStatus | undefined): boolean {
  return status === 'error'
}

export interface ModelTestVerdict {
  status: Exclude<ModelTestStatus, 'testing'>
  error: string | null
  connectionId?: string
}

export function parseModelTestVerdict(res: {
  ok: boolean
  skipped?: boolean
  status?: number
  error?: unknown
  note?: string
  blocked?: boolean
  resetAt?: string
  connectionId?: string
  locked?: boolean
  lockedUntil?: string
}): ModelTestVerdict {
  const note = res.note?.trim()
  const lowerNote = note?.toLowerCase()
  const notAttempted = !res.blocked && (
    res.skipped === true ||
    lowerNote?.startsWith('not tested') ||
    lowerNote?.startsWith('inconclusive') ||
    (!res.ok && !!note && !res.error)
  )
  if (notAttempted) {
    const detail = note || formatApiError(res.error, 'Model was not tested')
    return {
      status: 'skipped',
      error: detail + ' — treat as unverified',
      connectionId: res.connectionId,
    }
  }

  if (res.ok) {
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
    return { status: 'ok', error: note || null, connectionId: res.connectionId }
  }
  const err = formatApiError(res.error, 'Model test failed')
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
  skipped: number
  total: number
  severity: 'ok' | 'error' | 'blocked' | 'warning' | null
  message: string | null
}

export function formatCheckAllSummary(statuses: Record<string, ModelTestStatus>): CheckAllSummary {
  const vals = Object.values(statuses).filter((s) => s !== 'testing')
  const passed = vals.filter((s) => s === 'ok').length
  const failed = vals.filter((s) => s === 'error').length
  const blocked = vals.filter((s) => s === 'blocked').length
  const skipped = vals.filter((s) => s === 'skipped').length
  const total = vals.length

  if (total === 0 || (failed === 0 && blocked === 0 && skipped === 0)) {
    return { passed, failed, blocked, skipped, total, severity: total > 0 ? 'ok' : null, message: null }
  }

  const severity = failed ? 'error' : blocked ? 'blocked' : 'warning'
  const counts = [
    passed && passed + ' passed',
    failed && failed + ' failed',
    blocked && blocked + ' blocked',
    skipped && skipped + ' skipped',
  ].filter(Boolean)
  const message = counts.join(' · ') + ' — see per-row status.'
  return { passed, failed, blocked, skipped, total, severity, message }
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
    if (!Object.hasOwn(finalized, id) || finalized[id] === 'testing') finalized[id] = 'skipped'
  }
  return finalized
}
