// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
import { t } from './i18n.svelte'
import type { Settings } from '../api/client'
import type { ProviderCatalogItem } from './providers'
import { notifications } from './notifications'
import {
  connectionRotationPatch,
  DEFAULT_CONNECTION_STRATEGY,
  isConnectionRoundRobin,
  loadProviderSettings,
  patchProviderStrategy,
  rawStrategyEntry,
  stickyLimitOf,
  type ProviderStrategyEntry,
} from './providerStrategy'

type Provider = Pick<ProviderCatalogItem, 'id' | 'alias' | 'noAuth'>

function controls(settings: Settings = {}, provider?: Provider) {
  const strategies = settings.providerStrategies
  const entry = provider && (strategies?.[provider.id] ?? (provider.alias ? strategies?.[provider.alias] : undefined))
  const { rotateStrategy } = rawStrategyEntry(entry)
  // Only keyed providers use rotateStrategy for legacy account rotation.
  const legacy = !provider?.noAuth && typeof rotateStrategy === 'string' && rotateStrategy
  return {
    roundRobin: isConnectionRoundRobin(entry, legacy || settings.fallbackStrategy || DEFAULT_CONNECTION_STRATEGY),
    sticky: stickyLimitOf(entry, settings.stickyRoundRobinLimit),
    pool: entry?.proxyPoolId && entry.proxyPoolId !== '__none__' ? entry.proxyPoolId : 'none',
    rotation: provider?.noAuth && (rotateStrategy === 'random' || rotateStrategy === 'round-robin') ? rotateStrategy : 'none',
  }
}

// Each detail page owns its controls. Only the current visit can apply a
// response, and a failed edit restores the last confirmed settings.
export function createProviderStrategy(getProvider: () => Provider, onLoad?: (settings: Settings) => void) {
  let confirmed = controls()
  const state = $state({ ...confirmed, busy: true, saved: false })
  let visit = 0
  let flash: ReturnType<typeof setTimeout>

  $effect(() => {
    const provider = getProvider()
    const current = ++visit
    Object.assign(state, controls(), { busy: true, saved: false })
    loadProviderSettings(provider.id).then((settings) => {
      if (current !== visit) return
      confirmed = controls(settings, provider)
      Object.assign(state, confirmed, { busy: false })
      onLoad?.(settings)
    }).catch(() => {
      if (current === visit) notifications.error(t('Failed to load provider settings. Reopen the provider to retry.'))
    })
    return () => {
      visit++
      clearTimeout(flash)
    }
  })

  async function save(fields: ProviderStrategyEntry) {
    if (state.busy) return
    const provider = getProvider()
    const current = visit
    state.busy = true
    state.saved = false
    clearTimeout(flash)
    try {
      const settings = await patchProviderStrategy(provider.id, fields)
      if (current !== visit) return
      confirmed = controls(settings, provider)
      state.saved = true
      flash = setTimeout(() => { state.saved = false }, 1500)
    } catch {
      notifications.error(`Failed to save rotation or proxy settings for ${provider.id}.`)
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
