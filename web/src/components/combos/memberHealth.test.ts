// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, it } from 'bun:test'
import type { Combo } from '../../api/client'
import {
  formatHealthUntil,
  memberHealthByMember,
  memberHealthPresentation,
  memberHealthSummary,
  memberHealthTitle,
  truncateHealthError,
  unhealthyMembers
} from './memberHealth'

function comboWith(memberHealth: Combo['memberHealth']): Combo {
  return {
    id: 'c1',
    name: 'test-combo',
    kind: null,
    models: '[]',
    strategy: 'fallback',
    createdAt: '',
    updatedAt: '',
    memberHealth
  }
}

describe('memberHealthPresentation', () => {
  it('labels every status the API can send', () => {
    expect(memberHealthPresentation('ok')).toEqual({ label: 'Healthy', tone: 'ok', attention: false })
    expect(memberHealthPresentation('cooldown')).toEqual({ label: 'Cooldown', tone: 'warn', attention: true })
    expect(memberHealthPresentation('error')).toEqual({ label: 'Error', tone: 'bad', attention: true })
    expect(memberHealthPresentation('no-connection')).toEqual({
      label: 'No connection',
      tone: 'bad',
      attention: true
    })
    expect(memberHealthPresentation('disabled')).toEqual({ label: 'Disabled', tone: 'muted', attention: true })
    expect(memberHealthPresentation('nested-combo')).toEqual({
      label: 'Nested combo',
      tone: 'muted',
      attention: false
    })
    expect(memberHealthPresentation('unknown')).toEqual({ label: 'Unknown', tone: 'muted', attention: true })
  })

  it('degrades an unrecognised status to Unknown instead of crashing the card', () => {
    expect(memberHealthPresentation('from-a-newer-server').label).toBe('Unknown')
    expect(memberHealthPresentation(undefined).label).toBe('Unknown')
  })
})

describe('memberHealthByMember / unhealthyMembers', () => {
  const combo = comboWith([
    { member: 'ag/model-a', status: 'ok' },
    { member: 'sy/model-b', status: 'cooldown', until: '2027-01-01T03:00:00Z', lastError: '429 quota' },
    { member: 'xx/model-c', status: 'no-connection' },
    { member: 'nested', status: 'nested-combo' }
  ])

  it('keys health by the member spelling the pill renders', () => {
    const byMember = memberHealthByMember(combo)
    expect(byMember.get('ag/model-a')?.status).toBe('ok')
    expect(byMember.get('sy/model-b')?.lastError).toBe('429 quota')
    expect(byMember.get('missing/model')).toBeUndefined()
  })

  it('lists only members that need attention, in ladder order', () => {
    expect(unhealthyMembers(combo).map((h) => h.member)).toEqual(['sy/model-b', 'xx/model-c'])
  })

  it('tolerates a combo from an older server without memberHealth', () => {
    const bare = comboWith(undefined)
    expect(memberHealthByMember(bare).size).toBe(0)
    expect(unhealthyMembers(bare)).toEqual([])
    expect(memberHealthSummary(bare)).toBe('')
  })
})

describe('memberHealthSummary', () => {
  it('counts healthy members and names each attention status once', () => {
    const combo = comboWith([
      { member: 'a/m1', status: 'ok' },
      { member: 'a/m2', status: 'ok' },
      { member: 'b/m3', status: 'cooldown' },
      { member: 'b/m4', status: 'cooldown' },
      { member: 'c/m5', status: 'no-connection' }
    ])
    expect(memberHealthSummary(combo)).toBe('2/5 healthy · 2 cooldown · 1 no connection')
  })

  it('stays empty when every member is healthy or nested', () => {
    const combo = comboWith([
      { member: 'a/m1', status: 'ok' },
      { member: 'nested', status: 'nested-combo' }
    ])
    expect(memberHealthSummary(combo)).toBe('')
  })
})

describe('truncateHealthError', () => {
  it('collapses whitespace and ellipsizes a long upstream error', () => {
    const long = `429  quota\n exceeded ${'x'.repeat(200)}`
    const out = truncateHealthError(long)
    expect(out.length).toBeLessThanOrEqual(121)
    expect(out.startsWith('429 quota exceeded')).toBe(true)
    expect(out.endsWith('…')).toBe(true)
  })

  it('passes short errors through and empties absent ones', () => {
    expect(truncateHealthError('  401 unauthorized ')).toBe('401 unauthorized')
    expect(truncateHealthError(undefined)).toBe('')
    expect(truncateHealthError('')).toBe('')
  })
})

describe('formatHealthUntil', () => {
  const now = new Date('2027-01-01T02:00:00Z')

  it('shows the recovery clock with a relative wait under an hour', () => {
    const out = formatHealthUntil('2027-01-01T02:30:00Z', now)
    expect(out.startsWith('until ')).toBe(true)
    expect(out.endsWith('(~30m)')).toBe(true)
  })

  it('shows hours and minutes for a longer wait', () => {
    expect(formatHealthUntil('2027-01-01T05:15:00Z', now).endsWith('(~3h 15m)')).toBe(true)
  })

  it('drops the relative wait once the time has passed (stale page)', () => {
    const out = formatHealthUntil('2027-01-01T01:00:00Z', now)
    expect(out.startsWith('until ')).toBe(true)
    expect(out.includes('(~')).toBe(false)
  })

  it('empties absent or unparseable values', () => {
    expect(formatHealthUntil(undefined, now)).toBe('')
    expect(formatHealthUntil('not-a-date', now)).toBe('')
  })
})

describe('memberHealthTitle', () => {
  const now = new Date('2027-01-01T02:00:00Z')

  it('carries status, recovery time and the full last error for the tooltip', () => {
    const title = memberHealthTitle(
      {
        member: 'sy/model-b',
        status: 'cooldown',
        until: '2027-01-01T02:30:00Z',
        lastError: '429 quota exceeded',
        lastAt: '2027-01-01T01:58:00Z'
      },
      now
    )
    expect(title).toContain('Cooldown')
    expect(title).toContain('(~30m)')
    expect(title).toContain('429 quota exceeded')
  })

  it('is just the label for a healthy member', () => {
    expect(memberHealthTitle({ member: 'a/m1', status: 'ok' }, now)).toBe('Healthy')
  })
})
