// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { describe, expect, it } from 'bun:test'
import { api } from '../api/client'
import {
  connectionRotationPatch,
  isConnectionRoundRobin,
  loadProviderSettings,
  patchProviderStrategy,
  rawStrategyEntry,
  stickyLimitOf,
  withConnectionRotation,
} from './providerStrategy'

describe('providerStrategy', () => {
  it('defaults built-in and custom providers to round robin without a saved strategy', () => {
    for (const entry of [undefined, null, {}, { proxyPoolId: 'pool' }, { fallbackStrategy: '' }, { connRotateStrategy: '' }]) {
      expect(isConnectionRoundRobin(entry)).toBe(true)
      expect(stickyLimitOf(entry)).toBe(5)
    }
  })

  it('inherits the profile unless the provider has its own choice', () => {
    expect(isConnectionRoundRobin(undefined, '')).toBe(true)
    expect(isConnectionRoundRobin(undefined, 'fill-first')).toBe(false)
    expect(isConnectionRoundRobin({ fallbackStrategy: '' }, 'failover')).toBe(false)
    expect(isConnectionRoundRobin({}, 'sticky-round-robin')).toBe(true)
    expect(isConnectionRoundRobin({ connRotateStrategy: 'none' }, 'round-robin')).toBe(false)
    expect(isConnectionRoundRobin({ fallbackStrategy: 'round-robin' }, 'fill-first')).toBe(true)
    expect(isConnectionRoundRobin(withConnectionRotation({}, false, 5), 'round-robin')).toBe(false)
  })

  it('resolves the provider limit before the profile limit and ignores invalid limits', () => {
    expect(stickyLimitOf({ stickyLimit: 3 }, 7)).toBe(3)
    expect(stickyLimitOf({ stickyRoundRobinLimit: 0 }, 7)).toBe(7)
    expect(stickyLimitOf(undefined, 0)).toBe(5)
    expect(withConnectionRotation({}, true, '').stickyLimit).toBe(5)
  })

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

  it('preserves raw proxy settings from GET when editing connection rotation', () => {
    const raw = { proxyPoolId: 'pool-1', rotateStrategy: 'random', fallbackStrategy: 'fill-first' }
    const enabled = withConnectionRotation(raw, true, 7)
    expect(enabled.rotateStrategy).toBe('random')
    expect(withConnectionRotation(enabled, false, 7)).toEqual(raw)
  })

  it('prefers the stored fallback over a stale parsed field', () => {
    expect(isConnectionRoundRobin({ fallbackStrategy: 'fill-first', connRotateStrategy: 'round-robin' })).toBe(false)
  })

  it('uses the stored proxy rotation when a raw entry contains stale parsed fields', () => {
    const mixed = { fallbackStrategy: 'fill-first', rotateStrategy: 'random', proxyRotateStrategy: 'round-robin' }
    expect(rawStrategyEntry(mixed).rotateStrategy).toBe('random')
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

  it('patches only the edited provider and clears both sticky keys when disabled', async () => {
    const original = api.patchSettings
    const writes: unknown[] = []
    api.patchSettings = async (patch) => {
      writes.push(patch)
      return {}
    }
    try {
      await patchProviderStrategy('a', connectionRotationPatch(true, 7))
      await patchProviderStrategy('b', { rotateStrategy: 'random' })
      await patchProviderStrategy('a', connectionRotationPatch(false, 7))
      await patchProviderStrategy('b', { proxyPoolId: null })
      expect(writes).toEqual([
        { providerStrategies: { a: { fallbackStrategy: 'round-robin', stickyLimit: 7, stickyRoundRobinLimit: 7 } } },
        { providerStrategies: { b: { rotateStrategy: 'random' } } },
        { providerStrategies: { a: { fallbackStrategy: 'fill-first', stickyLimit: null, stickyRoundRobinLimit: null } } },
        { providerStrategies: { b: { proxyPoolId: null } } },
      ])
    } finally {
      api.patchSettings = original
    }
  })

  it('waits for a pending save on re-entry without blocking another provider', async () => {
    const { patchSettings, getSettings } = api
    let stored = {}
    const save = Promise.withResolvers<void>()
    api.getSettings = async () => stored
    api.patchSettings = async (patch) => {
      await save.promise
      stored = patch
      return stored
    }
    try {
      const writing = patchProviderStrategy('a', { rotateStrategy: 'random' })
      const reentry = loadProviderSettings('a')
      expect(await loadProviderSettings('b')).toEqual({})
      save.resolve()
      await writing
      expect(await reentry).toEqual({ providerStrategies: { a: { rotateStrategy: 'random' } } })
    } finally {
      api.patchSettings = patchSettings
      api.getSettings = getSettings
    }
  })
})
