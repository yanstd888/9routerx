<!-- 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import Badge from '../../lib/ui/Badge.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import { BREAKDOWN_RENDER_CAP, nextVisibleCount, visibleRows } from '../../lib/pollPacing'
  import ProviderArtwork from '../providers/ProviderArtwork.svelte'
  import {
    fmt,
    timeAgo,
    providerDisplayName,
    TABLE_OPTIONS,
    type StatsData,
    type TableView,
    type ViewMode,
    type UsageItem
  } from './types'
  import { costIn } from '../../lib/currency.svelte'

  interface Props {
    stats?: StatsData
    /** Custom provider nodes, so a synthetic id renders as its configured name. */
    providerNodes?: { id: string; name?: string }[]
  }

  let { stats = {}, providerNodes = [] }: Props = $props()

  let tableView = $state<TableView>('model')
  let viewMode = $state<ViewMode>('costs')

  // R5: an all-time ledger can carry thousands of breakdown buckets. Render
  // one bounded page and grow it on demand, so a poll never blocks the main
  // thread building every row at once. The rows are the same sorted list the
  // table always drew — nothing is filtered out, just deferred until asked.
  let visibleCount = $state(BREAKDOWN_RENDER_CAP)
  $effect(() => {
    void tableView // a different breakdown starts at the first page
    visibleCount = BREAKDOWN_RENDER_CAP
  })

  // Every column of the breakdown table is sortable: click a header for that
  // column, click it again to reverse. The default (requests, descending) is
  // what the table showed before the headers became clickable, so nothing about
  // the initial view changed.
  type SortKey =
    | 'name'
    | 'provider'
    | 'requests'
    | 'cost'
    | 'promptTokens'
    | 'completionTokens'
    | 'cachedTokens'
    | 'lastUsed'

  let sortKey = $state<SortKey>('requests')
  let sortDir = $state<'asc' | 'desc'>('desc')

  function toggleSort(key: SortKey) {
    if (sortKey === key) {
      sortDir = sortDir === 'asc' ? 'desc' : 'asc'
      return
    }
    sortKey = key
    // Text columns read best A→Z first; every numeric/timestamp column is more
    // useful biggest/newest first, which is also the unsorted default.
    sortDir = key === 'name' || key === 'provider' ? 'asc' : 'desc'
  }

  interface ProcessedUsageRow extends UsageItem {
    key: string
    /** The name this row is rendered under, and what the Name column sorts on. */
    label: string
    totalTokens: number
  }

  function rowLabel(tableView: TableView, key: string, item: UsageItem): string {
    switch (tableView) {
      case 'account':
        return item.accountName || key
      case 'apiKey':
        return item.keyName || key
      case 'endpoint':
        return item.endpoint || key
      case 'provider':
        // byProvider is keyed by the provider id; the dashboard shows its
        // display name, so the column and the sort agree with what is drawn.
        return providerDisplayName(key, providerNodes)
      default:
        return item.rawModel || key
    }
  }

  let tableData = $derived((): ProcessedUsageRow[] => {
    if (!stats) return []
    let sourceMap: Record<string, UsageItem> = {}
    if (tableView === 'model') sourceMap = stats.byModel || {}
    else if (tableView === 'provider') sourceMap = stats.byProvider || {}
    else if (tableView === 'account') sourceMap = stats.byAccount || {}
    else if (tableView === 'apiKey') sourceMap = stats.byApiKey || {}
    else if (tableView === 'endpoint') sourceMap = stats.byEndpoint || {}

    const rows = Object.entries(sourceMap).map(([key, item]) => {
      const totalTokens = (item.promptTokens || 0) + (item.completionTokens || 0)
      return {
        key,
        ...item,
        // The provider breakdown carries no provider field of its own (the key
        // is the provider), so fill it in: the artwork and badge read it.
        provider: tableView === 'provider' ? item.provider || key : item.provider,
        label: rowLabel(tableView, key, item),
        totalTokens,
      }
    })

    const dir = sortDir === 'asc' ? 1 : -1
    return rows.sort((a, b) => {
      switch (sortKey) {
        case 'name':
          return dir * a.label.localeCompare(b.label)
        case 'provider':
          return dir * (a.provider || '').localeCompare(b.provider || '')
        case 'cost':
          return dir * ((a.cost || 0) - (b.cost || 0))
        case 'promptTokens':
          return dir * ((a.promptTokens || 0) - (b.promptTokens || 0))
        case 'completionTokens':
          return dir * ((a.completionTokens || 0) - (b.completionTokens || 0))
        case 'cachedTokens':
          return dir * ((a.cachedTokens || 0) - (b.cachedTokens || 0))
        case 'lastUsed':
          // Timestamps are stored as ISO strings, so a lexical compare is a
          // chronological one. Rows without one (daily windows) sort last
          // ascending and first descending, never in the middle.
          return dir * (a.lastUsed || '').localeCompare(b.lastUsed || '')
        default:
          return dir * ((a.requests || 0) - (b.requests || 0))
      }
    })
  })

  // R5: tableData is a derived factory (the template calls it), so invoke it
  // once here to get the full sorted list. The table renders one bounded page
  // and the Show more control grows it; nothing is dropped from the response.
  const allRows = $derived(tableData())
  const shownRows = $derived(visibleRows(allRows, visibleCount))

  const nameHeader = $derived(
    tableView === 'model'
      ? 'Model'
      : tableView === 'provider'
        ? 'Provider'
        : tableView === 'account'
          ? 'Account'
          : tableView === 'apiKey'
            ? 'Key Name'
            : 'Endpoint'
  )

  // A header is a button: the arrow marks the active column and its direction,
  // and an inactive column shows a dimmed pair so the affordance is visible.
  function arrow(key: SortKey): string {
    if (sortKey !== key) return '↕'
    return sortDir === 'asc' ? '↑' : '↓'
  }

  function headerClass(key: SortKey, align: 'left' | 'right' = 'left'): string {
    const base =
      'inline-flex w-full items-center gap-1 text-[10px] font-semibold uppercase tracking-wider cursor-pointer select-none hover:text-text-main transition-colors'
    return `${base} ${align === 'right' ? 'justify-end' : 'justify-start'} ${
      sortKey === key ? 'text-text-main' : 'text-text-muted'
    }`
  }

  // TASK-9routerX-shadcn-dashboard §1: the tremor-style inline mini-bar under
  // each numeric cell — the row's share of the column maximum, so the eye
  // reads the distribution before the numbers. Purely visual: it reads the
  // same rows the sort produces. 0 shares render nothing (a 0-value row has
  // no bar to draw); NaN/overflow stay clipped by the max-1 cap.
  function metricOf(row: ProcessedUsageRow, metric: 'requests' | 'cost' | 'cached' | 'tokens'): number {
    if (metric === 'requests') return row.requests || 0
    if (metric === 'cost') return row.cost || 0
    if (metric === 'cached') return row.cachedTokens || 0
    return (row.promptTokens || 0) + (row.completionTokens || 0)
  }

  const maxMetric = $derived.by((): number => {
    const rows = tableData()
    if (viewMode === 'costs') return Math.max(0, ...rows.map((r) => metricOf(r, 'cost')))
    return Math.max(0, ...rows.map((r) => metricOf(r, 'tokens')))
  })

  function miniBarShare(row: ProcessedUsageRow, metric: 'requests' | 'cost' | 'cached' | 'tokens'): number {
    const max =
      metric === 'requests'
        ? Math.max(0, ...tableData().map((r) => metricOf(r, 'requests')))
        : maxMetric
    if (max <= 0) return 0
    return Math.min(1, metricOf(row, metric) / max)
  }
</script>

<div class="flex flex-col gap-3 pt-2">
  <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
    <!-- View selector dropdown -->
    <select
      bind:value={tableView}
      class="w-full sm:w-auto rounded-lg border border-border bg-surface px-3 py-1.5 text-sm font-semibold text-text-main focus:outline-none focus:ring-2 focus:ring-brand-500/50 cursor-pointer"
    >
      {#each TABLE_OPTIONS as opt}
        <option value={opt.value}>{t(opt.label)}</option>
      {/each}
    </select>

    <!-- Toggle: Costs | Tokens -->
    <div class="inline-flex rounded-xl bg-surface border border-border p-1 shadow-sm self-start sm:self-auto">
      <button
        type="button"
        onclick={() => (viewMode = 'costs')}
        class="rounded-lg px-3 py-1 text-xs font-semibold transition-colors cursor-pointer {viewMode === 'costs'
          ? 'bg-brand-500 text-white shadow-sm'
          : 'text-text-muted hover:text-text-main'}"
      >{t('Costs')}</button>
      <button
        type="button"
        onclick={() => (viewMode = 'tokens')}
        class="rounded-lg px-3 py-1 text-xs font-semibold transition-colors cursor-pointer {viewMode === 'tokens'
          ? 'bg-brand-500 text-white shadow-sm'
          : 'text-text-muted hover:text-text-main'}"
      >{t('Tokens')}</button>
    </div>
  </div>

  <!-- Breakdown Table Card -->
  <Card padding="none" class="overflow-hidden border border-border">
    {#if tableData().length === 0}
      <div class="p-8 text-center text-text-muted text-sm font-body">{t('No usage recorded for this period.')}</div>
    {:else}
      <div class="overflow-x-auto">
        <table class="glyph-table w-full text-left border-collapse text-xs font-body">
          <thead class="bg-surface-2 border-b border-border uppercase font-semibold">
            <tr>
              <th class="py-3 px-4" aria-sort={sortKey === 'name' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                <button type="button" class={headerClass('name')} onclick={() => toggleSort('name')}>
                  {nameHeader}
                  <span class="text-[9px]">{arrow('name')}</span>
                </button>
              </th>
              {#if tableView !== 'provider'}
                <th class="py-3 px-4 hidden md:table-cell" aria-sort={sortKey === 'provider' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                  <button type="button" class={headerClass('provider')} onclick={() => toggleSort('provider')}>{t('Provider')}<span class="text-[9px]">{arrow('provider')}</span>
                  </button>
                </th>
              {/if}
              <th class="py-3 px-4" aria-sort={sortKey === 'requests' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                <button type="button" class={headerClass('requests', 'right')} onclick={() => toggleSort('requests')}>{t('Requests')}<span class="text-[9px]">{arrow('requests')}</span>
                </button>
              </th>
              {#if viewMode === 'costs'}
                <th class="py-3 px-4" aria-sort={sortKey === 'cost' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                  <button type="button" class={headerClass('cost', 'right')} onclick={() => toggleSort('cost')}>{t('Total Cost')}<span class="text-[9px]">{arrow('cost')}</span>
                  </button>
                </th>
              {:else}
                <th class="py-3 px-4" aria-sort={sortKey === 'promptTokens' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                  <button type="button" class={headerClass('promptTokens', 'right')} onclick={() => toggleSort('promptTokens')}>{t('In Tokens')}<span class="text-[9px]">{arrow('promptTokens')}</span>
                  </button>
                </th>
                <th class="py-3 px-4" aria-sort={sortKey === 'completionTokens' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                  <button type="button" class={headerClass('completionTokens', 'right')} onclick={() => toggleSort('completionTokens')}>{t('Out Tokens')}<span class="text-[9px]">{arrow('completionTokens')}</span>
                  </button>
                </th>
                <th class="py-3 px-4" aria-sort={sortKey === 'cachedTokens' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                  <button type="button" class={headerClass('cachedTokens', 'right')} onclick={() => toggleSort('cachedTokens')}>{t('Cached Tokens')}<span class="text-[9px]">{arrow('cachedTokens')}</span>
                  </button>
                </th>
              {/if}
              <th class="py-3 px-4 hidden md:table-cell" aria-sort={sortKey === 'lastUsed' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                <button type="button" class={headerClass('lastUsed', 'right')} onclick={() => toggleSort('lastUsed')}>{t('Last Used')}<span class="text-[9px]">{arrow('lastUsed')}</span>
                </button>
              </th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            {#each shownRows as row}
              <tr class="hover:bg-surface-2/60 transition-colors">
                <td data-label={nameHeader} class="py-3 px-4 font-mono font-medium text-text-main text-xs">
                  <div class="flex items-center gap-2">
                    {#if row.provider}
                      <ProviderArtwork
                        id={row.provider}
                        alt={row.provider}
                        class="w-4 h-4 object-contain rounded shrink-0 bg-surface-2 p-0.5 border border-border/40 text-[9px] leading-none font-semibold"
                      />
                    {/if}
                    <span class="truncate">{row.label}</span>
                  </div>
                </td>
                {#if tableView !== 'provider'}
                  <td data-label={t('Provider')} class="py-3 px-4 hidden md:table-cell">
                    <div class="flex items-center gap-1.5">
                      {#if row.provider}
                        <ProviderArtwork
                          id={row.provider}
                          alt={row.provider}
                          class="w-3.5 h-3.5 object-contain rounded shrink-0 text-[9px] leading-none font-semibold"
                        />
                      {/if}
                      <Badge variant="neutral" size="sm">{row.provider || 'unknown'}</Badge>
                    </div>
                  </td>
                {/if}
                <td data-label={t('Requests')} class="py-3 px-4 text-right font-mono font-semibold text-text-main">
                  <div class="flex flex-col items-end gap-1">
                    <span>{fmt(row.requests)}</span>
                    {#if miniBarShare(row, 'requests') > 0}
                      <span
                        class="h-1 rounded-full bg-brand-500/40"
                        style:width="{Math.round(miniBarShare(row, 'requests') * 72)}px"
                        aria-hidden="true"
                      ></span>
                    {/if}
                  </div>
                </td>
                {#if viewMode === 'costs'}
                  <td data-label={t('Total Cost')} class="py-3 px-4 text-right font-mono font-bold text-warning">
                    <div class="flex flex-col items-end gap-1">
                      <span>{costIn(row.cost ?? 0)}</span>
                      {#if miniBarShare(row, 'cost') > 0}
                        <span
                          class="h-1 rounded-full bg-warning/40"
                          style:width="{Math.round(miniBarShare(row, 'cost') * 72)}px"
                          aria-hidden="true"
                        ></span>
                      {/if}
                    </div>
                  </td>
                {:else}
                  <td data-label={t('In Tokens')} class="py-3 px-4 text-right font-mono text-brand-500">
                    {fmt(row.promptTokens)}
                  </td>
                  <td data-label={t('Out Tokens')} class="py-3 px-4 text-right font-mono text-success">
                    {fmt(row.completionTokens)}
                  </td>
                  <td data-label={t('Cached Tokens')} class="py-3 px-4 text-right font-mono text-info">
                    <div class="flex flex-col items-end gap-1">
                      <span>{fmt(row.cachedTokens)}</span>
                      {#if miniBarShare(row, 'cached') > 0}
                        <span
                          class="h-1 rounded-full bg-info/40"
                          style:width="{Math.round(miniBarShare(row, 'cached') * 72)}px"
                          aria-hidden="true"
                        ></span>
                      {/if}
                    </div>
                  </td>
                {/if}
                <td data-label={t('Last Used')} class="py-3 px-4 text-right text-text-muted whitespace-nowrap text-[11px] hidden md:table-cell">
                  {timeAgo(row.lastUsed)}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
        {#if allRows.length > visibleCount}
          <div class="flex justify-center py-3">
            <button
              type="button"
              class="text-xs text-accent hover:underline px-4 py-2"
              onclick={() => (visibleCount = nextVisibleCount(visibleCount, allRows.length))}
            >
              {t('Show more')} — {allRows.length - visibleCount} {t('more rows')}
            </button>
          </div>
        {/if}
      </div>
    {/if}
  </Card>
</div>