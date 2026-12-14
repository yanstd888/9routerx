// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, test } from 'bun:test'
import assert from 'node:assert/strict'
import {
  formatCheckAllSummary,
  finalizeSweepStatuses,
  getBlockedModelIds,
  isDeadProbeStatus,
  parseModelTestVerdict,
} from './modelCheckAll'

describe('isDeadProbeStatus', () => {
  test('only a hard error disables a model', () => {
    expect(isDeadProbeStatus('error')).toBe(true)
    expect(isDeadProbeStatus('blocked')).toBe(false)
    expect(isDeadProbeStatus('skipped')).toBe(false)
    expect(isDeadProbeStatus('testing')).toBe(false)
    expect(isDeadProbeStatus('ok')).toBe(false)
    expect(isDeadProbeStatus(undefined)).toBe(false)
  })
})

describe('parseModelTestVerdict', () => {
  test('formats structured failures before adding account and verdict text', () => {
    const error = { message: 'Model unavailable', code: 'unavailable' }
    expect(parseModelTestVerdict({ ok: false, error, connectionId: 'a' }).error).toBe('Model unavailable (via a)')
    expect(parseModelTestVerdict({ ok: false, error: { error }, skipped: true }).error)
      .toBe('Model unavailable — treat as unverified')
    expect(parseModelTestVerdict({ ok: false, blocked: true, error: new Error('Retry later') }).error)
      .toBe('Retry later')
  })

  test('returns ok when res.ok is true', () => {
    const res = parseModelTestVerdict({ ok: true })
    expect(res.status).toBe('ok')
    expect(res.error).toBeNull()
  })

  test('renders the reset time as local time, not a raw RFC3339 stamp', () => {
    const res = parseModelTestVerdict({
      ok: false,
      blocked: true,
      resetAt: '2026-10-09T02:00:00Z',
    })
    expect(res.status).toBe('blocked')
    expect(res.error).toBe(`Blocked (cooldown until ${new Date('2026-10-09T02:00:00Z').toLocaleString()})`)
  })

  test('keeps the gateway error verbatim when the backend sent no stamp', () => {
    const res = parseModelTestVerdict({
      ok: false,
      blocked: true,
      error: 'HTTP 502: upstream error: no available connections for provider: deepseek (all in cooldown)',
    })
    expect(res.status).toBe('blocked')
    expect(res.error).toBe('HTTP 502: upstream error: no available connections for provider: deepseek (all in cooldown)')
  })

  test('falls back to the raw stamp when it is not parseable', () => {
    const res = parseModelTestVerdict({ ok: false, blocked: true, resetAt: 'soon' })
    expect(res.status).toBe('blocked')
    expect(res.error).toBe('Blocked (cooldown until soon)')
  })

  // The backend decides what "blocked" means. Re-deriving it from the error
  // text here is how a model-scoped quota refusal — which never clears by
  // waiting — used to get painted as a cooldown, and how a cooldown worded
  // "rate-limited" or answered with a 404 was missed entirely.
  test('a cooldown sentence without the backend flag stays a failure', () => {
    const res = parseModelTestVerdict({
      ok: false,
      status: 502,
      error: 'HTTP 502: upstream error: no available connections for provider: deepseek (all in cooldown, earliest reset 2026-10-09T03:00:00Z)',
    })
    expect(res.status).toBe('error')
  })

  test('a model-scoped quota 429 stays a failure, not a blocked cooldown', () => {
    const res = parseModelTestVerdict({
      ok: false,
      status: 429,
      error: 'HTTP 429: Rate limit reached for gpt-4 on this account',
    })
    expect(res.status).toBe('error')
    expect(res.error).toBe('HTTP 429: Rate limit reached for gpt-4 on this account')
  })

  test('returns error for standard failure', () => {
    const res = parseModelTestVerdict({
      ok: false,
      status: 404,
      error: 'HTTP 404 Model not found',
    })
    expect(res.status).toBe('error')
    expect(res.error).toBe('HTTP 404 Model not found')
  })

  test('names the connection that was actually probed', () => {
    const failure = parseModelTestVerdict({
      ok: false,
      status: 429,
      error: 'HTTP 429 rate limited',
      connectionId: 'acct-7',
    })
    expect(failure.status).toBe('error')
    expect(failure.error).toBe('HTTP 429 rate limited (via acct-7)')
    expect(failure.connectionId).toBe('acct-7')

    const cooldown = parseModelTestVerdict({
      ok: false,
      blocked: true,
      resetAt: '2026-10-09T02:00:00Z',
      connectionId: 'acct-7',
    })
    expect(cooldown.status).toBe('blocked')
    expect(cooldown.error?.includes('via acct-7')).toBe(true)
  })
})

describe('formatCheckAllSummary', () => {
  test('returns null message when all models passed', () => {
    const summary = formatCheckAllSummary({
      m1: 'ok',
      m2: 'ok',
    })
    expect(summary.passed).toBe(2)
    expect(summary.failed).toBe(0)
    expect(summary.blocked).toBe(0)
    expect(summary.severity).toBe('ok')
    expect(summary.message).toBeNull()
  })

  test('formats failed models correctly with error severity', () => {
    const summary = formatCheckAllSummary({
      m1: 'ok',
      m2: 'error',
    })
    expect(summary.passed).toBe(1)
    expect(summary.failed).toBe(1)
    expect(summary.blocked).toBe(0)
    expect(summary.severity).toBe('error')
    expect(summary.message).toBe('1 passed · 1 failed — see per-row status.')
  })

  test('formats blocked models correctly with blocked severity and no failed mention', () => {
    const summary = formatCheckAllSummary({
      m1: 'ok',
      m2: 'blocked',
      m3: 'blocked',
    })
    expect(summary.passed).toBe(1)
    expect(summary.failed).toBe(0)
    expect(summary.blocked).toBe(2)
    expect(summary.severity).toBe('blocked')
    expect(summary.message).toBe('1 passed · 2 blocked — see per-row status.')
    expect(summary.message?.includes('failed')).toBe(false)
  })

  test('formats tri-state with both failed and blocked models', () => {
    const summary = formatCheckAllSummary({
      m1: 'ok',
      m2: 'error',
      m3: 'blocked',
    })
    expect(summary.passed).toBe(1)
    expect(summary.failed).toBe(1)
    expect(summary.blocked).toBe(1)
    expect(summary.severity).toBe('error')
    expect(summary.message).toBe('1 passed · 1 failed · 1 blocked — see per-row status.')
  })
})

describe('finalizeSweepStatuses', () => {
  test('a stuck probe becomes skipped so the summary counts every visible row', () => {
    const statuses = finalizeSweepStatuses(
      { m1: 'ok', m2: 'testing', m3: 'blocked' },
      ['m1', 'm2', 'm3'],
    )
    expect(statuses.m2).toBe('skipped')
    const summary = formatCheckAllSummary(statuses)
    expect(summary.total).toBe(3)
    expect(summary.failed).toBe(0)
    expect(summary.skipped).toBe(1)
    expect(summary.blocked).toBe(1)
  })

  test('includes a row whose worker never started', () => {
    const statuses = finalizeSweepStatuses({ m1: 'ok' }, ['m1', 'm2'])
    expect(statuses).toEqual({ m1: 'ok', m2: 'skipped' })
  })

  test('leaves statuses outside the sweep untouched', () => {
    const statuses = finalizeSweepStatuses({ other: 'testing', m1: 'testing' }, ['m1'])
    expect(statuses.m1).toBe('skipped')
    expect(statuses.other).toBe('testing')
  })
})

describe('getBlockedModelIds', () => {
  test('extracts blocked model ids', () => {
    const ids = getBlockedModelIds({
      m1: 'ok',
      m2: 'blocked',
      m3: 'error',
      m4: 'blocked',
    })
    expect(ids).toEqual(['m2', 'm4'])
  })
})

// A probe refused before any upstream call ("not tested: no active
// connections…") comes back ok:false with a note and no error. Nothing was
// asked of the model, so the row must not paint it red as a dead model.
describe('parseModelTestVerdict not-attempted note', () => {
  test('a not-attempted verdict is unverified, not a hard failure', () => {
    const v = parseModelTestVerdict({
      ok: false,
      skipped: true,
      note: 'not tested: no active connections for provider deepseek',
      connectionId: 'c9',
    })
    assert.strictEqual(v.status, 'skipped')
    assert.match(v.error ?? '', /not tested/)
    assert.strictEqual(v.connectionId, 'c9')
  })
  test('legacy not-tested notes are also skipped', () => {
    const v = parseModelTestVerdict({ ok: false, note: 'Not tested: no active connection' })
    assert.strictEqual(v.status, 'skipped')
  })
  test('a real failure with an error keeps the error', () => {
    const v = parseModelTestVerdict({ ok: false, error: 'HTTP 500: boom', note: 'ignored' })
    assert.strictEqual(v.status, 'error')
    assert.strictEqual(v.error, 'HTTP 500: boom')
  })
})

// L-1b: a passing probe that reports another account for the model still parked
// must not render as a plain green badge. The backend sets locked+lockedUntil;
// the SPA has to surface it on the verdict so the operator sees the cooldown.
describe('parseModelTestVerdict locked sibling', () => {
  test('flags locked on an ok verdict that reports a parked sibling', () => {
    const v = parseModelTestVerdict({
      ok: true,
      locked: true,
      note: 'ok (another account cooling)',
      lockedUntil: '2099-01-01T00:00:00Z',
      connectionId: 'conn-ok',
    })
    assert.strictEqual(v.status, 'ok')
    assert.match(v.error ?? '', /cooling until/)
    assert.doesNotMatch(v.error ?? '', /unverified/)
  })
  test('stays a plain green badge with no locked sibling', () => {
    const v = parseModelTestVerdict({ ok: true, connectionId: 'conn-ok' })
    assert.strictEqual(v.status, 'ok')
    assert.strictEqual(v.error, null)
  })
})

// A 499/504 with an empty body is inconclusive (the upstream hung, the proxy cut
// it off), not a hard model failure. The backend reports it as ok+note; the SPA
// must surface the note so the operator sees "unverified" instead of a plain
// green badge.
describe('parseModelTestVerdict inconclusive note', () => {
  test('surfaces an inconclusive note on an ok verdict', () => {
    const v = parseModelTestVerdict({ ok: true, skipped: true, note: 'inconclusive (no response body)' })
    assert.strictEqual(v.status, 'skipped')
    assert.match(v.error ?? '', /inconclusive/)
    assert.match(v.error ?? '', /unverified/)
  })
  test('a plain ok with no note stays a clean green badge', () => {
    const v = parseModelTestVerdict({ ok: true })
    assert.strictEqual(v.status, 'ok')
    assert.strictEqual(v.error, null)
  })
  test('a legacy inconclusive note is skipped even without the explicit flag', () => {
    const v = parseModelTestVerdict({ ok: true, note: 'Inconclusive (no response body)' })
    assert.strictEqual(v.status, 'skipped')
  })
})

describe('formatCheckAllSummary skipped verdicts', () => {
  test('reports untested rows separately instead of counting them as passed', () => {
    const summary = formatCheckAllSummary({ m1: 'ok', m2: 'skipped' })
    expect(summary.passed).toBe(1)
    expect(summary.skipped).toBe(1)
    expect(summary.total).toBe(2)
    expect(summary.severity).toBe('warning')
    expect(summary.message).toBe('1 passed · 1 skipped — see per-row status.')
  })
})
