<!-- 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import { notifications } from '../../lib/notifications'
  import { Boxes, Database, Download, Gift, KeyRound, Play, Plus, RefreshCw, Search, Server, Timer } from 'lucide-svelte'
  import { api, type ProviderConnection, type ProviderNode } from '../../api/client'
  import Button from '../../lib/ui/Button.svelte'
  import { PROVIDER_CATALOG, isChatProvider } from '../../lib/providers'
  import { stickyLimitOf } from '../../lib/providerStrategy'
  import ProviderCard from './ProviderCard.svelte'
  import { getProviderGlyph, getProviderStats, groupProviderConnections, matchesFilter, matchesSearch, providerAuthTypes } from './types'

  interface Props {
    connections: ProviderConnection[]
    providerNodes: ProviderNode[]
    onSelectProvider: (id: string) => void
    onToggleAll: (id: string, active: boolean) => void
    /** Opens the unified add-custom-provider dialog; the modal owns the type. */
    onAddCustom: () => void
    /** Opens the import surface. Optional so existing callers keep working. */
    onImport?: () => void
    /** Opens the awesome-free-ai catalog browser. Optional for old callers. */
    onBrowseFreeProviders?: () => void
  }

  let {
    connections = [],
    providerNodes = [],
    onSelectProvider,
    onToggleAll,
    onAddCustom,
    onImport,
    onBrowseFreeProviders,
  }: Props = $props()

  let searchQuery = $state('')
  let statusFilter = $state<'all' | 'connected' | 'error' | 'disabled' | 'not_connected'>('all')

  // Live summary of what the gateway can route right now: available models
  // come from the dashboard-scoped connection catalog (GET /api/models/available),
  // connections from the props.
  let availableModels = $state<number | null>(null)
  let loadingModels = $state(true)

  $effect(() => {
    // Re-read when the connection count changes so adding or removing a
    // connection refreshes the summary without polling. A 10s data refresh
    // that returns the same count does not retrigger this.
    void connections.length
    let cancelled = false
    loadingModels = true
    api
      .getAvailableModels()
      .then((res) => {
        if (cancelled) return
        availableModels = typeof res?.count === 'number' ? res.count : null
      })
      .catch(() => {
        if (!cancelled) availableModels = null
      })
      .finally(() => {
        if (!cancelled) loadingModels = false
      })
    return () => {
      cancelled = true
    }
  })

  const activeConnections = $derived(connections.filter((c) => c.isActive === 1))
  const activeProviderCount = $derived(new Set(activeConnections.map((c) => c.provider)).size)
  const authBreakdown = $derived.by(() => {
    const counts = { apiKey: 0, oauth: 0, other: 0 }
    for (const c of activeConnections) {
      const kind = (c.authType || '').toLowerCase()
      if (kind === 'apikey' || kind === 'api_key') counts.apiKey++
      else if (kind === 'oauth' || kind === 'oauth2') counts.oauth++
      else counts.other++
    }
    return counts
  })

  // Active connection-rotation policy (global). Read once per data load: no
  // polling and no per-frame work — the value only changes when settings do.
  let rotation = $state<{ strategy: string; limit: number } | null>(null)
  $effect(() => {
    let cancelled = false
    api
      .getSettings()
      .then((s) => {
        if (cancelled) return
        rotation = {
          strategy: s?.fallbackStrategy || 'round-robin',
          limit: stickyLimitOf(undefined, s?.stickyRoundRobinLimit),
        }
      })
      .catch(() => {
        if (!cancelled) rotation = null
      })
    return () => {
      cancelled = true
    }
  })

  const ROTATION_LABELS: Record<string, string> = {
    'round-robin': 'Round robin',
    'fill-first': 'Fill first (priority)',
    sticky: 'Sticky',
    'sticky-round-robin': 'Sticky round robin',
    random: 'Random',
  }

  // A connection is held back while any of its lock stamps is in the future.
  // The same stamps the detail page reads (rateLimitedUntil, oauthLockedUntil,
  // modelLock_*) are checked across the wire row, its `data` JSON and its
  // provider-specific data, so a lock stored in any of the three is visible.
  interface ActiveLock {
    until: number
    reasons: Set<string>
  }
  function activeLock(conn: ProviderConnection, at: number): ActiveLock | null {
    let parsed: Record<string, unknown> = {}
    if (typeof conn.data === 'string' && conn.data) {
      try {
        const value: unknown = JSON.parse(conn.data)
        if (value && typeof value === 'object') parsed = value as Record<string, unknown>
      } catch {
        // `data` is best-effort JSON; a bad blob simply carries no lock field.
      }
    }
    const specific = (conn.providerSpecificData && typeof conn.providerSpecificData === 'object'
      ? conn.providerSpecificData
      : {}) as Record<string, unknown>
    const props = { ...parsed, ...specific, ...(conn as unknown as Record<string, unknown>) }
    let until = 0
    const reasons = new Set<string>()
    const consider = (value: unknown, reason: string) => {
      if (typeof value !== 'string') return
      const ms = new Date(value).getTime()
      if (!Number.isFinite(ms) || ms <= at) return
      reasons.add(reason)
      if (ms > until) until = ms
    }
    consider(props.rateLimitedUntil, t('rate limit'))
    consider(props.oauthLockedUntil, t('oauth lock'))
    for (const [key, value] of Object.entries(props)) {
      if (key.startsWith('modelLock_')) consider(value, t('model lock'))
    }
    return until > 0 ? { until, reasons } : null
  }

  function timeLeft(ms: number): string {
    const seconds = Math.max(0, Math.floor(ms / 1000))
    if (seconds < 60) return `${seconds}s`
    if (seconds < 3600) return `${Math.floor(seconds / 60)}m`
    return `${Math.floor(seconds / 3600)}h`
  }

  const cooldown = $derived.by(() => {
    const at = Date.now()
    const byProvider = new Map<string, { provider: string; count: number; until: number; reasons: Set<string> }>()
    let connectionCount = 0
    for (const conn of connections) {
      const lock = activeLock(conn, at)
      if (!lock) continue
      connectionCount++
      const row = byProvider.get(conn.provider) ?? {
        provider: conn.provider,
        count: 0,
        until: 0,
        reasons: new Set<string>(),
      }
      row.count++
      if (lock.until > row.until) row.until = lock.until
      for (const reason of lock.reasons) row.reasons.add(reason)
      byProvider.set(conn.provider, row)
    }
    const providers = [...byProvider.values()]
      .sort((a, b) => a.until - b.until)
      .map((row) => ({
        provider: row.provider,
        name: getProviderGlyph(row.provider).name,
        count: row.count,
        label: timeLeft(row.until - at),
        title: `${[...row.reasons].join(', ')} · ${new Date(row.until).toLocaleString()}`,
      }))
    return { connectionCount, providers }
  })

  let showAllApikey = $state(false)
  let showAllFree = $state(false)
  let showAllOauth = $state(false)
  // models.dev catalog sync: manual refresh of the model catalog metadata
  // (POST /api/models/catalog-sync). The endpoint existed with no UI before.
  let catalogBusy = $state(false)
  let catalogNote = $state('')

  async function syncCatalog() {
    if (catalogBusy) return
    catalogBusy = true
    catalogNote = ''
    try {
      const res = await api.triggerCatalogSync()
      catalogNote = `${t('Catalog synced')} · ${res.result?.modelCount ?? 0} ${t('models')}`
      notifications.success(catalogNote)
    } catch (err) {
      catalogNote = err instanceof Error ? err.message : String(err)
      notifications.error(catalogNote)
    } finally {
      catalogBusy = false
    }
  }

  const APIKEY_INITIAL_VISIBLE = 20
  const CATEGORY_INITIAL_VISIBLE = 20

  // Test-all per category. Previously the three "Test All" buttons only fired a
  // toast and probed nothing. This actually walks every connection in the
  // category's providers, one at a time (so a metered upstream is not burst),
  // and reports a pass/fail tally.
  let testingCategory = $state<string | null>(null)

  async function testAllInCategory(category: 'oauth' | 'freeTier' | 'apikey') {
    if (testingCategory) return
    const providerIds = new Set(
      PROVIDER_CATALOG.filter((p) => isChatProvider(p) && !p.hidden && p.category === category).map((p) => p.id),
    )
    const targets = connections.filter((c) => providerIds.has(c.provider))
    if (targets.length === 0) {
      notifications.info(t('No connections to test in this category.'))
      return
    }
    testingCategory = category
    let pass = 0
    let fail = 0
    try {
      for (const c of targets) {
        try {
          const res = await api.testConnection(c.id)
          if (res.valid) pass++
          else fail++
        } catch {
          fail++
        }
      }
    } finally {
      testingCategory = null
    }
    const msg = `${pass} passed · ${fail} failed`
    if (fail > 0) notifications.error(msg)
    else notifications.success(msg)
  }

  // Only a data refresh changes the scores. Search and status changes filter
  // the same card objects, including the full set of custom nodes.
  const groups = $derived(groupProviderConnections(connections))
  const customCards = $derived(providerNodes.map((n) => ({
    id: n.id, name: n.name, apiType: n.apiType, stats: getProviderStats(groups, n.id),
  })))
  const customNodes = $derived(customCards.filter((n) =>
    matchesSearch(n.name, searchQuery, n.id) && matchesFilter(n.stats, statusFilter)
  ))

  // Sponsorship placeholders lack service kinds and ignore the status filter.
  const catalogCards = $derived(PROVIDER_CATALOG
    .filter((p) => !p.hidden && (p.category === 'sponsorship' || isChatProvider(p)))
    .map((p) => {
      let authTypes: string[] | undefined
      if (p.category === 'oauth') authTypes = providerAuthTypes(p, ['oauth'])
      if (p.category === 'apikey') authTypes = providerAuthTypes(p, ['apikey', 'api_key'])
      return { ...p, stats: getProviderStats(groups, p.id, authTypes) }
    }))
  const matchingCards = $derived(catalogCards.filter((p) => {
    if (!matchesSearch(p.name, searchQuery, p.id, p.alias)) return false
    if (p.category === 'sponsorship') return true
    const free = p.category === 'free' || p.category === 'freeTier'
    return matchesFilter(p.stats, statusFilter, free && p.noAuth)
  }))

  const sponsorshipProviders = $derived(
    matchingCards.filter((p) => p.category === 'sponsorship')
      .sort((a, b) => (b.stats.connected > 0 ? 1 : 0) - (a.stats.connected > 0 ? 1 : 0) || a.name.localeCompare(b.name))
  )
  const oauthProviders = $derived(
    matchingCards.filter((p) => p.category === 'oauth')
      .sort((a, b) => (b.stats.connected > 0 ? 1 : 0) - (a.stats.connected > 0 ? 1 : 0) || a.name.localeCompare(b.name))
  )
  const freeTierProviders = $derived(
    matchingCards.filter((p) => p.category === 'free' || p.category === 'freeTier')
      .sort((a, b) => (b.stats.connected > 0 || b.noAuth ? 1 : 0) - (a.stats.connected > 0 || a.noAuth ? 1 : 0) || a.name.localeCompare(b.name))
  )
  const apikeyProviders = $derived(
    matchingCards.filter((p) => p.category === 'apikey')
      .sort((a, b) => (b.stats.connected > 0 ? 1 : 0) - (a.stats.connected > 0 ? 1 : 0) || a.name.localeCompare(b.name))
  )
  const webCookieProviders = $derived(
    matchingCards.filter((p) => p.category === 'webCookie')
      .sort((a, b) => a.name.localeCompare(b.name))
  )

  let visibleApikeyProviders = $derived(
    showAllApikey || searchQuery.trim() !== '' || statusFilter !== 'all'
      ? apikeyProviders
      : apikeyProviders.slice(0, APIKEY_INITIAL_VISIBLE)
  )
  let visibleFreeTierProviders = $derived(
    showAllFree || searchQuery.trim() !== '' || statusFilter !== 'all'
      ? freeTierProviders
      : freeTierProviders.slice(0, CATEGORY_INITIAL_VISIBLE)
  )
  let visibleOauthProviders = $derived(
    showAllOauth || searchQuery.trim() !== '' || statusFilter !== 'all'
      ? oauthProviders
      : oauthProviders.slice(0, CATEGORY_INITIAL_VISIBLE)
  )
</script>

<div class="flex flex-col gap-8 animate-fade-in">
  <!-- Search / Filter Bar -->
  <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
    <div class="relative flex-1 max-w-md">
      <Search class="w-4 h-4 text-text-muted absolute left-3 top-1/2 -translate-y-1/2" />
      <input
        type="text"
        bind:value={searchQuery}
        placeholder={t('Search providers...')}
        class="w-full pl-9 pr-4 py-1.5 text-xs rounded-xl bg-surface border border-border text-text-main placeholder:text-text-muted focus:outline-none focus:border-brand-500 transition-colors"
      />
    </div>

    <select
      bind:value={statusFilter}
      class="h-8 rounded-lg border border-border bg-surface px-2 text-xs text-text-main outline-none transition-colors hover:border-brand-500/40 cursor-pointer"
    >
      <option value="all">{t('All')}</option>
      <option value="connected">{t('Connected')}</option>
      <option value="error">{t('Error')}</option>
      <option value="disabled">{t('Disabled')}</option>
      <option value="not_connected">{t('Not Connected')}</option>
    </select>
  </div>

  <!-- Live routing summary: available models, active connections, providers -->
  <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
    <div class="flex items-center gap-3 rounded-[14px] border border-border bg-surface p-4">
      <Boxes class="h-5 w-5 shrink-0 text-brand-500" />
      <div class="min-w-0">
        <div class="text-xl font-semibold text-text-main">{loadingModels ? '…' : (availableModels ?? '—')}</div>
        <div class="text-xs text-text-muted">{t('Available models')}</div>
      </div>
    </div>
    <div class="flex items-center gap-3 rounded-[14px] border border-border bg-surface p-4">
      <KeyRound class="h-5 w-5 shrink-0 text-brand-500" />
      <div class="min-w-0">
        <div class="text-xl font-semibold text-text-main">{activeConnections.length} <span class="text-sm font-normal text-text-muted">/ {connections.length}</span></div>
        <div class="text-xs text-text-muted">{t('Active connections')} · {authBreakdown.apiKey} {t('API key')} · {authBreakdown.oauth} OAuth{authBreakdown.other > 0 ? ` · ${authBreakdown.other} ${t('other')}` : ''}</div>
      </div>
    </div>
    <div class="flex items-center gap-3 rounded-[14px] border border-border bg-surface p-4">
      <Server class="h-5 w-5 shrink-0 text-brand-500" />
      <div class="min-w-0">
        <div class="text-xl font-semibold text-text-main">{activeProviderCount}</div>
        <div class="text-xs text-text-muted">{t('Connected providers')}</div>
      </div>
    </div>
  </div>

  <!-- Connection rotation + cooldown: which lanes the gateway is holding back. -->
  <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
    <div class="flex items-start gap-3 rounded-[14px] border border-border bg-surface p-4">
      <RefreshCw class="h-5 w-5 shrink-0 text-brand-500" />
      <div class="min-w-0">
        <div class="text-sm font-semibold text-text-main">{t('Connection rotation')}</div>
        <div class="text-xs text-text-muted">
          {rotation ? t(ROTATION_LABELS[rotation.strategy] ?? rotation.strategy) : '…'} · {t('Sticky limit')} {rotation ? rotation.limit : '—'}
        </div>
      </div>
    </div>
    <div class="flex items-start gap-3 rounded-[14px] border border-border bg-surface p-4">
      <Timer class="h-5 w-5 shrink-0 text-brand-500" />
      <div class="min-w-0">
        <div class="text-sm font-semibold text-text-main">{t('Cooldown')}</div>
        {#if cooldown.providers.length === 0}
          <div class="text-xs text-text-muted">{t('No active locks')}</div>
        {:else}
          <div class="text-xs text-text-muted">{cooldown.connectionCount} {t('connections cooling down')} · {cooldown.providers.length} {t('providers')}</div>
          <div class="mt-1.5 flex flex-wrap gap-1">
            {#each cooldown.providers as p (p.provider)}
              <span
                class="rounded-full border border-border bg-surface-2 px-2 py-0.5 text-[10px] text-text-muted"
                title={p.title}
              >{p.name} · {p.label}</span>
            {/each}
          </div>
        {/if}
      </div>
    </div>
  </div>

  <!-- 1. Custom Providers -->
  <div class="flex flex-col gap-4">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('Custom Providers (OpenAI, Anthropic, Embedding)')}</h2>
      <div class="flex flex-col gap-2 sm:flex-row sm:w-auto">
        <Button size="sm" onclick={onAddCustom} class="w-full sm:w-auto">
          <Plus class="w-4 h-4 mr-1" />{t('Add Custom Provider')}</Button>
        {#if onImport}
          <Button size="sm" variant="secondary" onclick={onImport} class="w-full sm:w-auto">
            <Download class="w-4 h-4 mr-1" />{t('Import')}</Button>
        {/if}
        {#if onBrowseFreeProviders}
          <Button size="sm" variant="secondary" onclick={onBrowseFreeProviders} class="w-full sm:w-auto">
            <Gift class="w-4 h-4 mr-1" />{t('Free providers')}</Button>
        {/if}
        <Button
          size="sm"
          variant="secondary"
          onclick={syncCatalog}
          loading={catalogBusy}
          class="w-full sm:w-auto"
          title={t('Refresh the model catalog from models.dev')}
        >
          <Database class="w-4 h-4 mr-1" />{t('Sync catalog')}</Button>
      </div>
    </div>
    {#if catalogNote}
      <p class="text-[11px] text-text-muted" role="status">{catalogNote}</p>
    {/if}

    {#if customNodes.length === 0}
      <div class="flex items-center justify-center gap-2 py-4 border border-dashed border-border rounded-xl text-text-muted text-xs">
        <Server class="w-4 h-4" />
        <span>{t('No custom providers — use “Add Custom Provider” to register an OpenAI, Anthropic, or embedding endpoint')}</span>
      </div>
    {:else}
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each customNodes as node (node.id)}
          <ProviderCard
            id={node.id}
            name={node.name}
            apiType={node.apiType}
            stats={node.stats}
            onClick={() => onSelectProvider(node.id)}
            onToggleAll={(active) => onToggleAll(node.id, active)}
          />
        {/each}
      </div>
    {/if}
  </div>

  <!-- 2. Sponsorship Providers -->
  {#if sponsorshipProviders.length > 0}
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('Sponsorship')}</h2>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each sponsorshipProviders as p (p.id)}
          <ProviderCard
            id={p.id}
            name={p.name}
            stats={p.stats}
            onClick={() => onSelectProvider(p.id)}
            onToggleAll={(active) => onToggleAll(p.id, active)}
          />
        {/each}
      </div>
    </div>
  {/if}

  <!-- 3. OAuth Providers -->
  {#if oauthProviders.length > 0}
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('OAuth Providers')}</h2>
        <Button size="sm" variant="outline" class="text-xs w-full sm:w-auto text-text-muted hover:text-text-main" onclick={() => testAllInCategory('oauth')} disabled={testingCategory !== null}>
          <Play class="w-3.5 h-3.5 mr-1 text-text-muted" />{t('Test All')}</Button>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each visibleOauthProviders as p (p.id)}
          <ProviderCard
            id={p.id}
            name={p.name}
            stats={p.stats}
            onClick={() => onSelectProvider(p.id)}
            onToggleAll={(active) => onToggleAll(p.id, active)}
          />
        {/each}
      </div>
      {#if !showAllOauth && !searchQuery.trim() && statusFilter === 'all' && oauthProviders.length > visibleOauthProviders.length}
        <button
          type="button"
          onclick={() => (showAllOauth = true)}
          class="flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-border py-2.5 text-xs font-medium text-text-muted hover:text-brand-500 hover:border-brand-500/40 transition-colors cursor-pointer"
        >
          {t("Show all")} {oauthProviders.length} {t("providers")}
        </button>
      {/if}
    </div>
  {/if}

  <!-- 3. Free Tier Providers -->
  {#if freeTierProviders.length > 0}
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('Free Tier Providers')}</h2>
        <Button size="sm" variant="outline" class="text-xs w-full sm:w-auto text-text-muted hover:text-text-main" onclick={() => testAllInCategory('freeTier')} disabled={testingCategory !== null}>
          <Play class="w-3.5 h-3.5 mr-1 text-text-muted" />{t('Test All')}</Button>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each visibleFreeTierProviders as p (p.id)}
          <ProviderCard
            id={p.id}
            name={p.name}
            stats={p.stats}
            noAuth={p.noAuth}
            onClick={() => onSelectProvider(p.id)}
            onToggleAll={(active) => onToggleAll(p.id, active)}
          />
        {/each}
      </div>
      {#if !showAllFree && !searchQuery.trim() && statusFilter === 'all' && freeTierProviders.length > visibleFreeTierProviders.length}
        <button
          type="button"
          onclick={() => (showAllFree = true)}
          class="flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-border py-2.5 text-xs font-medium text-text-muted hover:text-brand-500 hover:border-brand-500/40 transition-colors cursor-pointer"
        >
          {t("Show all")} {freeTierProviders.length} {t("providers")}
        </button>
      {/if}
    </div>
  {/if}

  <!-- 4. API Key Providers -->
  {#if apikeyProviders.length > 0}
    <div class="flex flex-col gap-4">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('API Key Providers')}</h2>
        <Button size="sm" variant="outline" class="text-xs w-full sm:w-auto text-text-muted hover:text-text-main" onclick={() => testAllInCategory('apikey')} disabled={testingCategory !== null}>
          <Play class="w-3.5 h-3.5 mr-1 text-text-muted" />{t('Test All')}</Button>
      </div>
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each visibleApikeyProviders as p (p.id)}
          <ProviderCard
            id={p.id}
            name={p.name}
            stats={p.stats}
            onClick={() => onSelectProvider(p.id)}
            onToggleAll={(active) => onToggleAll(p.id, active)}
          />
        {/each}
      </div>
      {#if !showAllApikey && !searchQuery.trim() && statusFilter === 'all' && apikeyProviders.length > visibleApikeyProviders.length}
        <button
          type="button"
          onclick={() => (showAllApikey = true)}
          class="flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-border py-2.5 text-xs font-medium text-text-muted hover:text-brand-500 hover:border-brand-500/40 transition-colors cursor-pointer"
        >
          {t("Show all")} {apikeyProviders.length} {t("providers")}
        </button>
      {/if}
    </div>
  {/if}
  <!-- 5. Web Cookie Providers -->
  <div class="flex flex-col gap-4">
    <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
      <h2 class="text-lg sm:text-xl font-semibold leading-tight text-text-main">{t('Web Cookie Providers')}</h2>
      <span class="text-xs text-text-muted">{t('browser-session lanes; some are opt-in')}</span>
    </div>
    {#if webCookieProviders.length === 0}
      <p class="text-xs text-text-subtle">{t('No web-cookie providers in the catalog.')}</p>
    {:else}
      <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 sm:gap-4 lg:grid-cols-3 xl:grid-cols-4">
        {#each webCookieProviders as p (p.id)}
          <div class="relative">
            {#if p.optInDisabled}
              <span
                class="absolute right-2 top-2 z-10 rounded-full bg-surface-2 text-text-muted font-semibold px-2 py-0.5 text-[10px]"
                title={t('disabled — enable via the Web Cookie Providers dashboard toggle / CLAUDE_WEB_ENABLED')}
              >{t('disabled — enable via dashboard toggle / CLAUDE_WEB_ENABLED')}</span>
            {/if}
            <ProviderCard
              id={p.id}
              name={p.name}
              stats={p.stats}
              onClick={() => onSelectProvider(p.id)}
              onToggleAll={(active) => onToggleAll(p.id, active)}
            />
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>
