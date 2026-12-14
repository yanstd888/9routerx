// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
import type { ProviderStrategyConfig, Settings } from '../api/client'
import { notifications } from './notifications'
import {
  connectionRotationPatch,
  isConnectionRoundRobin,
  loadProviderSettings,
  patchProviderStrategy,
  rawStrategyEntry,
  stickyLimitOf,
  type ProviderStrategyEntry,
} from './providerStrategy'

function controls(entry?: ProviderStrategyConfig) {
  const { rotateStrategy } = rawStrategyEntry(entry)
  return {
    roundRobin: isConnectionRoundRobin(entry),
    sticky: stickyLimitOf(entry),
    pool: entry?.proxyPoolId && entry.proxyPoolId !== '__none__' ? entry.proxyPoolId : 'none',
    rotation: rotateStrategy === 'random' || rotateStrategy === 'round-robin' ? rotateStrategy : 'none',
  }
}

// Each detail page owns its controls. Only the current visit can apply a
// response, and a failed edit restores the last confirmed settings.
export function createProviderStrategy(getId: () => string, onLoad?: (settings: Settings) => void) {
  let confirmed = controls()
  const state = $state({ ...confirmed, busy: true, saved: false })
  let visit = 0
  let flash: ReturnType<typeof setTimeout>

  $effect(() => {
    const id = getId()
    const current = ++visit
    Object.assign(state, controls(), { busy: true, saved: false })
    loadProviderSettings(id).then((settings) => {
      if (current !== visit) return
      confirmed = controls(settings.providerStrategies?.[id])
      Object.assign(state, confirmed, { busy: false })
      onLoad?.(settings)
    }).catch(() => {
      if (current === visit) notifications.error('Failed to load provider settings. Reopen the provider to retry.')
    })
    return () => {
      visit++
      clearTimeout(flash)
    }
  })

  async function save(fields: ProviderStrategyEntry) {
    if (state.busy) return
    const id = getId()
    const current = visit
    state.busy = true
    state.saved = false
    clearTimeout(flash)
    try {
      const settings = await patchProviderStrategy(id, fields)
      if (current !== visit) return
      confirmed = controls(settings.providerStrategies?.[id])
      state.saved = true
      flash = setTimeout(() => { state.saved = false }, 1500)
    } catch {
      notifications.error(`Failed to save rotation or proxy settings for ${id}.`)
    } finally {
      if (current === visit) Object.assign(state, confirmed, { busy: false })
    }
  }

  return {
    state,
    toggle: () => save(connectionRotationPatch(!state.roundRobin, state.sticky)),
    changeSticky: (limit: number) => save(connectionRotationPatch(true, limit)),
    changePool: (pool: string) => save({ proxyPoolId: pool === 'none' ? null : pool }),
    changeRotation: (rotation: string) => save({ rotateStrategy: rotation === 'none' ? null : rotation }),
  }
}
