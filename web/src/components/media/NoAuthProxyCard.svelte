<!-- 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import { onMount } from 'svelte'
  import { api } from '../../api/client'
  import type { createProviderStrategy } from '../../lib/providerStrategyState.svelte'
  import Badge from '../../lib/ui/Badge.svelte'
  import Card from '../../lib/ui/Card.svelte'

  interface Props {
    strategy: ReturnType<typeof createProviderStrategy>
  }

  let { strategy }: Props = $props()

  const STRATEGIES = [
    { value: 'none', label: 'None (single pool)' },
    { value: 'round-robin', label: 'Round-robin' },
    { value: 'random', label: 'Random' },
  ]

  let proxyPools = $state<Array<{ id: string; name: string; isActive?: boolean; testStatus?: string }>>([])
  onMount(() => {
    api.getProxyPools().then((pools) => { proxyPools = pools })
  })

  // Rotation only draws from pools the backend will actually pick: active and
  // not marked failed by the last probe. Counting every row made the card
  // promise "rotating through all N active pools" while some were parked.
  let activePools = $derived(
    proxyPools.filter((p) => p.isActive !== false && (p.testStatus ?? '') !== 'failed')
  )
  let canRotate = $derived(activePools.length >= 2)
  let isRotation = $derived(strategy.state.rotation !== 'none')
</script>

<Card>
  <div class="flex items-center gap-3 mb-4">
    <div class="inline-flex items-center justify-center w-10 h-10 rounded-full bg-green-500/10 text-green-500">
      <span class="material-symbols-outlined text-[20px]">lock_open</span>
    </div>
    <div class="flex-1">
      <p class="text-sm font-medium text-text-main">{t('No authentication required')}</p>
      <p class="text-xs text-text-muted">{t('This provider is ready to use. Optionally route requests through a proxy pool to bypass IP-based limits.')}</p>
    </div>
    {#if strategy.state.saved}
      <Badge variant="success" size="sm">{t('Saved')}</Badge>
    {/if}
  </div>

  <div class="flex flex-col gap-1.5 mb-4">
    <label class="text-sm font-medium text-text-main">{t('Proxy Pool')}</label>
    <select
      bind:value={strategy.state.pool}
      onchange={(e) => strategy.changePool(e.currentTarget.value)}
      disabled={strategy.state.busy || isRotation}
      class="py-2 px-3 text-sm text-text-main bg-white dark:bg-white/5 border border-black/10 dark:border-white/10 rounded-md focus:ring-1 focus:ring-primary/30 focus:border-primary/50 focus:outline-none transition-all disabled:opacity-50"
    >
      <option value="none">{t('None (direct)')}</option>
      {#each proxyPools as pool (pool.id)}
        <option value={pool.id}>{pool.name}</option>
      {/each}
    </select>
    {#if isRotation}
      <p class="text-xs text-text-muted">{t('Pool selector is ignored when rotation is active — all active pools are used.')}</p>
    {/if}
  </div>

  <div class="flex flex-col gap-2">
    <label class="text-sm font-medium text-text-main">{t('Rotation Strategy')}</label>
    <select
      bind:value={strategy.state.rotation}
      onchange={(e) => strategy.changeRotation(e.currentTarget.value)}
      disabled={strategy.state.busy}
      class="py-2 px-3 text-sm text-text-main bg-white dark:bg-white/5 border border-black/10 dark:border-white/10 rounded-md focus:ring-1 focus:ring-primary/30 focus:border-primary/50 focus:outline-none transition-all disabled:opacity-50"
    >
      {#each STRATEGIES as s (s.value)}
        <option value={s.value} disabled={s.value !== 'none' && !canRotate}>
          {s.label}
        </option>
      {/each}
    </select>
    <p class="text-xs text-text-muted">
      {#if !canRotate}
        {t("Need at least 2 active proxy pools for rotation.")}
      {:else if isRotation}
        {#if strategy.state.rotation === 'round-robin'}
          {t("Rotating through all")} {activePools.length} {t("active pools in order. State is in-memory (resets on restart).")}
        {:else}
          {t("Picking a random pool from")} {activePools.length} {t("active pools each request.")}
        {/if}
      {:else}
        {t("Uses the selected pool above. Set to Round-robin or Random to rotate across all active pools.")}
      {/if}
    </p>
  </div>
</Card>
