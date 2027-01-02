// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
import type { Combo, ComboMemberHealth } from '../../api/client'

/**
 * Presentation for the per-member health GET /api/combos derives server-side
 * (`memberHealth[]`). A member the gateway would skip — cooling down, errored,
 * disabled, or with no connection at all — must be visible on the combo card
 * before traffic silently falls through to the next rung.
 *
 * `attention` marks the statuses the card spells out in a detail row;
 * `ok` and `nested-combo` only get the status dot on the model pill.
 */
export interface MemberHealthPresentation {
  label: string
  tone: 'ok' | 'warn' | 'bad' | 'muted'
  attention: boolean
}

const PRESENTATIONS: Record<string, MemberHealthPresentation> = {
  ok: { label: 'Healthy', tone: 'ok', attention: false },
  cooldown: { label: 'Cooldown', tone: 'warn', attention: true },
  error: { label: 'Error', tone: 'bad', attention: true },
  'no-connection': { label: 'No connection', tone: 'bad', attention: true },
  disabled: { label: 'Disabled', tone: 'muted', attention: true },
  'nested-combo': { label: 'Nested combo', tone: 'muted', attention: false },
  unknown: { label: 'Unknown', tone: 'muted', attention: true }
}

/** Label/tone for a status; an unrecognised value degrades to Unknown. */
export function memberHealthPresentation(status: string | undefined): MemberHealthPresentation {
  return (status && PRESENTATIONS[status]) || PRESENTATIONS.unknown
}

/** Health keyed by the member spelling the card's model pills render. */
export function memberHealthByMember(combo: Combo): Map<string, ComboMemberHealth> {
  const byMember = new Map<string, ComboMemberHealth>()
  for (const health of combo.memberHealth ?? []) {
    if (!byMember.has(health.member)) byMember.set(health.member, health)
  }
  return byMember
}

/** Members that need attention, in ladder order. */
export function unhealthyMembers(combo: Combo): ComboMemberHealth[] {
  return (combo.memberHealth ?? []).filter((h) => memberHealthPresentation(h.status).attention)
}

/**
 * One-line card summary — "2/5 healthy · 2 cooldown · 1 no connection".
 * Empty when there is nothing to warn about (or no health data at all), so a
 * fully healthy combo gains no extra line.
 */
export function memberHealthSummary(combo: Combo): string {
  const health = combo.memberHealth ?? []
  const attention = unhealthyMembers(combo)
  if (health.length === 0 || attention.length === 0) return ''
  const healthy = health.filter((h) => h.status === 'ok').length
  const counts = new Map<string, number>()
  for (const h of attention) counts.set(h.status, (counts.get(h.status) ?? 0) + 1)
  const parts = [...counts.entries()].map(
    ([status, n]) => `${n} ${memberHealthPresentation(status).label.toLowerCase()}`
  )
  return `${healthy}/${health.length} healthy · ${parts.join(' · ')}`
}

/** Last error as one short line; the full text lives in the tooltip. */
export function truncateHealthError(lastError: string | undefined, max = 120): string {
  const flat = (lastError ?? '').replace(/\s+/g, ' ').trim()
  if (flat.length <= max) return flat
  return `${flat.slice(0, max).trimEnd()}…`
}

/**
 * Recovery time for a cooling member — "until 02:30 (~30m)", following the
 * Free Provider Health panel's reading. The relative wait drops once the
 * time has passed: the page is stale then, and a negative wait would read
 * as a promise the data cannot make.
 */
export function formatHealthUntil(until: string | undefined, now: Date = new Date()): string {
  if (!until) return ''
  const at = new Date(until)
  if (Number.isNaN(at.getTime())) return ''
  const clock = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  const sameDay = at.toDateString() === now.toDateString()
  const when = sameDay ? clock : `${at.toLocaleDateString([], { month: 'short', day: 'numeric' })} ${clock}`
  const mins = Math.round((at.getTime() - now.getTime()) / 60_000)
  if (mins <= 0) return `until ${when}`
  if (mins < 60) return `until ${when} (~${mins}m)`
  const hours = Math.floor(mins / 60)
  const rest = mins % 60
  return `until ${when} (~${hours}h${rest ? ` ${rest}m` : ''})`
}

/** Full tooltip for a member's status dot / detail row. */
export function memberHealthTitle(health: ComboMemberHealth, now: Date = new Date()): string {
  const parts = [memberHealthPresentation(health.status).label]
  const until = formatHealthUntil(health.until, now)
  if (until) parts.push(until)
  if (health.lastError) {
    const lastAt = health.lastAt ? new Date(health.lastAt) : null
    const stamp =
      lastAt && !Number.isNaN(lastAt.getTime())
        ? ` (${lastAt.toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })})`
        : ''
    parts.push(`last error${stamp}: ${health.lastError}`)
  }
  return parts.join(' · ')
}
