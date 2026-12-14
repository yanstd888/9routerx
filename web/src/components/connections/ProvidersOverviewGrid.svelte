<!-- 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import { notifications } from '../../lib/notifications'
  import { Download, Play, Plus, Search, Server } from 'lucide-svelte'
  import { api, type ProviderConnection, type ProviderNode } from '../../api/client'
  import Button from '../../lib/ui/Button.svelte'
  import { PROVIDER_CATALOG, isChatProvider } from '../../lib/providers'
  import ProviderCard from './ProviderCard.svelte'
  import { getProviderStats, groupProviderConnections, matchesFilter, matchesSearch, providerAuthTypes } from './types'

  interface Props {
    connections: ProviderConnection[]
    providerNodes: ProviderNode[]
    onSelectProvider: (id: string) => void
    onToggleAll: (id: string, active: boolean) => void
    /** Opens the unified add-custom-provider dialog; the modal owns the type. */
    onAddCustom: () => void
    /** Opens the import surface. Optional so existing callers keep working. */
    onImport?: () => void
  }

  let {
    connections = [],
    providerNodes = [],
    onSelectProvider,
    onToggleAll,
    onAddCustom,
    onImport,
  }: Props = $props()

  let searchQuery = $state('')
  let statusFilter = $state<'all' | 'connected' | 'error' | 'disabled' | 'not_connected'>('all')
  let showAllApikey = $state(false)
  let showAllFree = $state(false)
  let showAllOauth = $state(false)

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
      </div>
    </div>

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
          Show all {oauthProviders.length} providers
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
          Show all {freeTierProviders.length} providers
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
          Show all {apikeyProviders.length} providers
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
