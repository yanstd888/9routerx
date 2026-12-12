// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, it } from 'bun:test'
import {
  isConnectionRoundRobin,
  rawStrategyEntry,
  stickyLimitOf,
  withConnectionRotation,
} from './providerStrategy'

describe('providerStrategy', () => {
  it('reads round robin from the parsed and the raw shape', () => {
    expect(isConnectionRoundRobin({ connRotateStrategy: 'round-robin' })).toBe(true)
    expect(isConnectionRoundRobin({ fallbackStrategy: 'round-robin' })).toBe(true)
    expect(isConnectionRoundRobin({ rotateStrategy: 'round-robin' })).toBe(false)
  })

  it('reads the sticky limit from either shape with a default of 5', () => {
    expect(stickyLimitOf({ stickyLimit: 5 })).toBe(5)
    expect(stickyLimitOf({ stickyRoundRobinLimit: 7 })).toBe(7)
    expect(stickyLimitOf(undefined)).toBe(5)
  })

  it('folds a parsed entry back to the raw shape without the derived rotateStrategy', () => {
    const raw = rawStrategyEntry({
      proxyPoolId: 'pool-1',
      rotateStrategy: 'round-robin', // derived from fallbackStrategy by the parser
      connRotateStrategy: 'round-robin',
      proxyRotateStrategy: '',
      stickyLimit: 3,
    })
    expect(raw.rotateStrategy).toBeUndefined()
    expect(raw.connRotateStrategy).toBeUndefined()
    expect(raw.proxyRotateStrategy).toBeUndefined()
    expect(raw.proxyPoolId).toBe('pool-1')
  })

  it('keeps a real proxy rotation', () => {
    const raw = rawStrategyEntry({ rotateStrategy: 'random', proxyRotateStrategy: 'random' })
    expect(raw.rotateStrategy).toBe('random')
  })

  it('turning off writes an explicit priority strategy', () => {
    const off = withConnectionRotation({ connRotateStrategy: 'round-robin', rotateStrategy: 'round-robin' }, false, 5)
    expect(off.fallbackStrategy).toBe('fill-first')
    expect(off.rotateStrategy).toBeUndefined()
    expect(off.stickyLimit).toBeUndefined()
  })

  it('turning on writes both sticky keys', () => {
    const on = withConnectionRotation({}, true, '5')
    expect(on.fallbackStrategy).toBe('round-robin')
    expect(on.stickyLimit).toBe(5)
    expect(on.stickyRoundRobinLimit).toBe(5)
  })
})
