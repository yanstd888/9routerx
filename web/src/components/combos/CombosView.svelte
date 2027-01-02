<!-- 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import { Layers, Search, X } from 'lucide-svelte'
  import { notifications } from '../../lib/notifications'
  import { api, formatApiError, type ComboModelTestResult, type Combo, type ProviderConnection, type ProviderNode, type SmartRule } from '../../api/client'
  import {
    clearJudgeModel,
    comboStrategyOptions,
    comboWriteStrategy,
    DEFAULT_COMBO_STRATEGY,
    INHERIT_STRATEGY,
    getComboModels,
    parseCapacityAdapterSettings,
    updateComboStrategy,
    updateFirstTokenGrace,
    updateFirstTokenTimeout,
    updateJudgeModel,
    updateRouterModel,
    updateSmartPolicy,
    type CapacityAdapterState,
    type ComboStrategyInfo
  } from './types'
  import SmartPolicyModal from './SmartPolicyModal.svelte'
  import Button from '../../lib/ui/Button.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import ComboCard from './ComboCard.svelte'
  import CombosHeader from './CombosHeader.svelte'
  import CreateComboModal from './CreateComboModal.svelte'
  import ModelPickerModal from './ModelPickerModal.svelte'
  import CapacityAdapterSection from './CapacityAdapterSection.svelte'
  import ComboPresetsModal from './ComboPresetsModal.svelte'
  import ConfirmModal from '../../lib/ui/ConfirmModal.svelte'
  import { copyToClipboard } from '../../lib/clipboard'
  interface Props {
    combos?: Combo[]
    connections?: ProviderConnection[]
    providerNodes?: ProviderNode[]
    onRefresh: () => void
    isCreatingOpen?: boolean
  }

  let {
    combos = [],
    connections = [],
    providerNodes = [],
    onRefresh,
    isCreatingOpen = $bindable(false),
  }: Props = $props()

  // Upstream parity (combos page.js fetchData): webSearch/webFetch combos
  // (notably search-combo) live under media-providers/web, not here. The
  // auto-generated kinds are llm combos too and stay visible here.
  function isLlmCombo(c: Combo): boolean {
    if (c.kind && c.kind !== 'llm' && !c.kind.startsWith('auto-')) return false
    if (c.name === 'search-combo' || c.name.startsWith('search-combo-')) return false
    return true
  }
  let llmCombos = $derived(combos.filter(isLlmCombo))

  let comboStrategies = $state<Record<string, ComboStrategyInfo>>({})
  let capacityAdapter = $state<CapacityAdapterState>({
    vision: { enabled: true, roundRobin: false, models: ['ag/gemini-3.8-flash-high'] },
    audioInput: { enabled: true, roundRobin: false, models: [] },
    pdf: { enabled: false, roundRobin: false, models: [] },
    videoInput: { enabled: false, roundRobin: false, models: [] },
  })
  // Upstream #4576: the inherit option has to name what it inherits, and an
  // inheriting combo still routes with the global mode, so the value has to be
  // here even though nothing else on this page reads it.
  let globalComboStrategy = $state('first-model')
  let copiedId = $state<string | null>(null)

  // Edit / Create Modal state
  let editingCombo = $state<Combo | null>(null)
  let modalModels = $state<string[]>([])
  let isSavingCombo = $state(false)
  let comboSaveError = $state('')
  let modalNameResetKey = $state(0)

  // Model Picker Modal state
  let showModelPicker = $state(false)
  let modelPickerTarget = $state<'combo' | 'vision' | 'audio' | 'audioInput' | 'pdf' | 'videoInput' | 'judge' | 'router'>('combo')

  // The picker speaks "vision"/"audio" for the two pools that existed first;
  // map every capacity target onto its CapacityAdapterState key so the four
  // pools share one branch instead of four copies.
  function capacityPoolKey(target: typeof modelPickerTarget): 'vision' | 'audioInput' | 'pdf' | 'videoInput' | null {
    switch (target) {
      case 'vision':
        return 'vision'
      case 'audio':
      case 'audioInput':
        return 'audioInput'
      case 'pdf':
        return 'pdf'
      case 'videoInput':
        return 'videoInput'
      default:
        return null
    }
  }
  let policyCombo = $state<Combo | null>(null)

  // Confirm Delete Modal state (upstream confirmState parity). Carries the ids
  // to remove.
  let confirmState = $state<{ name: string; ids: string[] } | null>(null)

  // Selection drives the bulk bar below the list, matching upstream: a checkbox
  // per card plus a "Select all" that names the count, and bulk strategy /
  // delete / clear actions that only exist while something is selected. The
  // Set is re-created on every change so Svelte 5 sees it (mutating in place is
  // not tracked).
  let selectedIds = $state<Set<string>>(new Set())

  // Upstream 9b4ea9eb: the list takes a search box filtering on the combo name
  // and its member model ids, case-insensitively, so both "deepseek" and
  // "deepseek-v4.1-flash" find the right rows.
  let searchQuery = $state('')
  let normalizedQuery = $derived(searchQuery.trim().toLowerCase())
  let testingCombos = $state<Record<string, boolean>>({})
  let comboTestResults = $state<
    Record<
      string,
      {
        results?: Record<string, ComboModelTestResult>
        summary?: { total: number; alive: number; dead: number; skipped: number }
        activeModel?: string | null
      }
    >
  >({})

  async function handleTestCombo(combo: Combo) {
    if (!combo?.id || testingCombos[combo.id]) return
    const models = getComboModels(combo)
    if (models.length === 0) return

    testingCombos[combo.id] = true
    comboTestResults[combo.id] = {}
    const currentResults: Record<string, ComboModelTestResult> = {}

    try {
      for (const model of models) {
        comboTestResults[combo.id] = {
          ...comboTestResults[combo.id],
          activeModel: model,
        }

        try {
          const res = await api.testComboModels(combo.id, { models: [model], kind: combo.kind || 'llm' })
          if (res?.results?.[0]) {
            currentResults[model] = res.results[0]
          } else {
            currentResults[model] = {
              ok: false,
              skipped: true,
              latencyMs: 0,
              error: 'Failed',
            }
          }
        } catch (err) {
          currentResults[model] = {
            ok: false,
            skipped: true,
            latencyMs: 0,
            error: formatApiError(err),
          }
        }

        const results = Object.values(currentResults)
        const alive = results.filter((r) => !r.skipped && r.ok).length
        const skipped = results.filter((r) => r.skipped).length
        comboTestResults[combo.id] = {
          results: { ...currentResults },
          summary: {
            total: models.length,
            alive,
            skipped,
            dead: results.length - alive - skipped,
          },
        }
      }
    } finally {
      testingCombos[combo.id] = false
      if (comboTestResults[combo.id]) {
        comboTestResults[combo.id].activeModel = null
      }
    }
  }
  let filteredCombos = $derived(
    normalizedQuery
      ? llmCombos.filter(
          (c) =>
            (c.name || '').toLowerCase().includes(normalizedQuery) ||
            getComboModels(c).some((m) => m.toLowerCase().includes(normalizedQuery))
        )
      : llmCombos
  )

  function toggleSelect(combo: Combo) {
    const next = new Set(selectedIds)
    if (next.has(combo.id)) next.delete(combo.id)
    else next.add(combo.id)
    selectedIds = next
  }

  let selectedCombos = $derived(llmCombos.filter((c) => selectedIds.has(c.id)))
  // Select-all follows the search: with a query active it must only reach the
  // rows on screen, otherwise a bulk Delete would take out hidden combos.
  let allSelected = $derived(
    filteredCombos.length > 0 && filteredCombos.every((c) => selectedIds.has(c.id))
  )

  function toggleSelectAll() {
    selectedIds = allSelected ? new Set() : new Set(filteredCombos.map((c) => c.id))
  }

  function clearSelection() {
    selectedIds = new Set()
  }

  async function loadSettings() {
    try {
      const s = await api.getSettings()
      if (s?.comboStrategies && typeof s.comboStrategies === 'object') {
        comboStrategies = s.comboStrategies as Record<string, ComboStrategyInfo>
      }
      if (typeof s?.comboStrategy === 'string') {
        globalComboStrategy = s.comboStrategy
      }
      if (s?.capacityAdapter && typeof s.capacityAdapter === 'object') {
        capacityAdapter = parseCapacityAdapterSettings(s.capacityAdapter as Record<string, unknown>)
      }
    } catch (e) {
      console.error('Failed to load settings:', e)
    }
  }

  $effect(() => { loadSettings() })
  // Reset the create form once per open. Unguarded, this looped forever: the
  // effect bumps `modalNameResetKey`, which the `{#key}` block below reads, that
  // block re-creates CreateComboModal, and that re-queues the effect. Svelte
  // aborted the flush with effect_update_depth_exceeded after 1000 rounds, so
  // "Add Model" never opened the picker at all.
  let createSessionOpen = $state(false)
  $effect(() => {
    if (!isCreatingOpen) {
      createSessionOpen = false
      return
    }
    if (editingCombo || createSessionOpen) return
    createSessionOpen = true
    modalModels = []
    modalNameResetKey += 1
  })

  function copyName(name: string, id: string) {
    copyToClipboard(name)
    copiedId = id
    setTimeout(() => {
      if (copiedId === id) copiedId = null
    }, 2000)
  }

  // saveComboStrategies writes only the entries that changed since the last
  // render: the settings endpoint merges per combo, so another tab's unrelated
  // edit survives. A removed entry travels as null, the tombstone the server
  // deletes on.
  async function saveComboStrategies(next: Record<string, ComboStrategyInfo>) {
    const patch: Record<string, ComboStrategyInfo | null> = {}
    for (const [name, info] of Object.entries(next)) {
      if (JSON.stringify(comboStrategies[name]) !== JSON.stringify(info)) patch[name] = info
    }
    for (const name of Object.keys(comboStrategies)) {
      if (!(name in next)) patch[name] = null
    }
    comboStrategies = next
    if (Object.keys(patch).length === 0) return
    await api.patchSettings({ comboStrategies: patch })
  }

  async function handleSetStrategy(combo: Combo, newStrategy: string) {
    const updated = updateComboStrategy(comboStrategies, combo.name, newStrategy)
    try {
      // The strategy lives in settings.comboStrategies, never on the combo row.
      await saveComboStrategies(updated)
      onRefresh()
    } catch (e) {
      console.error('Failed to update combo strategy:', e)
    }
  }
  // Respect stored order lives beside the strategy dropdown because it
  // modifies how that strategy behaves: the rotation is skipped and the
  // stored list is walked as-is. The capability reorder still runs, so a
  // request that needs vision floats a capable model to the front.
  async function handleToggleStoredOrder(combo: Combo, respect: boolean) {
    const updated = { ...comboStrategies }
    updated[combo.name] = { ...(updated[combo.name] || {}), respectStoredOrder: respect }
    try {
      await saveComboStrategies(updated)
      onRefresh()
    } catch (e) {
      console.error('Failed to update stored-order flag:', e)
    }
  }

  async function handleSetResponseTimeout(combo: Combo, timeoutMs: number) {
    const previous = comboStrategies
    const updated = updateFirstTokenTimeout(comboStrategies, combo.name, timeoutMs)
    if (updated === previous) return
    try {
      await saveComboStrategies(updated)
    } catch (e) {
      if (comboStrategies === updated) comboStrategies = previous
      console.error('Failed to update model response timeout:', e)
    }
  }

  async function handleSetJudge(comboName: string, judgeModel: string) {
    const updated = updateJudgeModel(comboStrategies, comboName, judgeModel)
    try {
      await saveComboStrategies(updated)
    } catch (e) {
      console.error('Failed to update judge model:', e)
    }
  }

  async function clearJudge(comboName: string) {
    const updated = clearJudgeModel(comboStrategies, comboName)
    try {
      await saveComboStrategies(updated)
    } catch (e) {
      console.error('Failed to clear judge:', e)
    }
  }

  async function handleSetRouterModel(comboName: string, routerModel: string) {
    const updated = updateRouterModel(comboStrategies, comboName, routerModel)
    try {
      await saveComboStrategies(updated)
    } catch (e) {
      console.error('Failed to set smart router model:', e)
    }
  }

  async function handleSaveSmartPolicy(
    comboName: string,
    cfg: { smartPolicy: string; sessionSticky: boolean; confidenceThreshold: number }
  ) {
    const updated = updateSmartPolicy(comboStrategies, comboName, cfg)
    try {
      await saveComboStrategies(updated)
    } catch (e) {
      console.error('Failed to save smart policy:', e)
    }
  }

  async function saveCapacityAdapter(next: CapacityAdapterState) {
    capacityAdapter = next
    try {
      await api.patchSettings({ capacityAdapter: next })
    } catch (e) {
      console.error('Failed to update capacity adapter:', e)
    }
  }

  function openCreateModal() {
    editingCombo = null
    modalModels = []
    comboSaveError = ''
    isCreatingOpen = true
  }
  function openEditModal(combo: Combo) {
    editingCombo = combo
    modalModels = [...getComboModels(combo)]
    comboSaveError = ''
    isCreatingOpen = true
  }
  function closeModal() {
    isCreatingOpen = false
    editingCombo = null
    comboSaveError = ''
  }

  async function handleSaveCombo(
    name: string,
    models: string[],
    matchRules: SmartRule[],
    timeoutMs: number,
    graceMs: number | undefined,
    budgetUsd: number | null,
    budgetPeriod: string
  ) {
    isSavingCombo = true
    comboSaveError = ''
    try {
      // The ceiling is always written (empty = clear): the modal seeds the
      // stored value, so an untouched save is a no-op and a cleared input
      // genuinely removes the ceiling.
      const budgetLimitUsd = budgetUsd == null ? 0 : budgetUsd
      if (editingCombo) {
        // updatedAt is the optimistic-lock version the card loaded: sending it
        // makes a second tab's save a 409 instead of a silent overwrite. The
        // response carries the version the row now has.
        const saved = await api.updateCombo(editingCombo.id, {
          name,
          models,
          // The strategy lives on the combo row. Sending it on update too is
          // what keeps a chosen strategy from being dropped on save.
          strategy: comboWriteStrategy(editingCombo.strategy),
          matchRules,
          budgetLimitUsd,
          budgetPeriod,
          updatedAt: editingCombo.updatedAt
        })
        if (saved?.updatedAt) editingCombo = { ...editingCombo, updatedAt: saved.updatedAt }
      } else {
        await api.createCombo({ name, models, strategy: DEFAULT_COMBO_STRATEGY, matchRules, budgetLimitUsd, budgetPeriod })
      }
      // Strategies are keyed by combo name, so the timeout and grace are
      // written under the saved name, in one patch, and only when they differ
      // from what is stored: a plain save must not create an empty strategy row.
      const stored = comboStrategies[name]
      if ((stored?.firstTokenTimeoutMs ?? 0) !== timeoutMs || stored?.firstTokenGraceMs !== graceMs) {
        const updated = updateFirstTokenGrace(
          updateFirstTokenTimeout(comboStrategies, name, timeoutMs),
          name,
          graceMs
        )
        await saveComboStrategies(updated)
      }
      closeModal()
      onRefresh()
    } catch (e) {
      // A refused write (the name already addresses a combo, a model alias or
      // a custom model id) must be visible, or the guard looks inert.
      comboSaveError = e instanceof Error ? e.message : String(e)
      console.error('Failed to save combo:', e)
    } finally {
      isSavingCombo = false
    }
  }

  // Applying the rules on demand covers what no model write announces: a
  // catalogue sync that published new models, or a restore.
  let isReconciling = $state(false)
  let isAutoFreeBusy = $state(false)
  let isAutoFamilyBusy = $state(false)
  let showPresetsModal = $state(false)

  // N18b arena: one prompt against up to six combo members, answered in a
  // grid so a model choice can be compared on real output.
  let arenaPrompt = $state('')
  let arenaMembers = $state<string[]>([])
  let arenaRunning = $state(false)
  let arenaResults = $state<
    { member: string; model?: string; content?: string; latencyMs?: number; tokens?: number; error?: string; skipped?: string }[]
  >([])
  let arenaError = $state('')

  const arenaCandidates = $derived.by(() => {
    const seen = new Set<string>()
    const out: string[] = []
    for (const combo of combos) {
      for (const m of getComboModels(combo)) {
        if (!seen.has(m)) {
          seen.add(m)
          out.push(m)
        }
      }
    }
    return out
  })

  function toggleArenaMember(member: string) {
    const at = arenaMembers.indexOf(member)
    if (at >= 0) {
      arenaMembers = arenaMembers.filter((m) => m !== member)
    } else if (arenaMembers.length < 6) {
      arenaMembers = [...arenaMembers, member]
    }
  }

  async function runArena() {
    if (!arenaPrompt.trim()) {
      notifications.error('Write the prompt first.')
      return
    }
    if (arenaMembers.length === 0) {
      notifications.error('Pick at least one member to compare.')
      return
    }
    arenaRunning = true
    arenaError = ''
    arenaResults = []
    try {
      const res = await api.runArena({ prompt: arenaPrompt.trim(), members: arenaMembers })
      arenaResults = res.results
    } catch (e) {
      arenaError = e instanceof Error ? e.message : String(e)
    } finally {
      arenaRunning = false
    }
  }
  let reconcileNote = $state('')
  async function handleReconcile() {
    isReconciling = true
    reconcileNote = ''
    try {
      const res = await api.reconcileCombos()
      const parts: string[] = [`${res.reconciled} combo${res.reconciled === 1 ? '' : 's'} updated`]
      if (res.added?.length) parts.push(`+${res.added.length} added`)
      if (res.removed?.length) parts.push(`-${res.removed.length} removed`)
      reconcileNote = parts.join(' · ')
      onRefresh()
    } catch (e) {
      reconcileNote = e instanceof Error ? e.message : String(e)
      console.error('Failed to reconcile combos:', e)
    } finally {
      isReconciling = false
    }
  }

  // Auto Free: rebuilds the free-tier combo from the free models of providers
  // with a connection. Explicit button on purpose — the write is an upsert that
  // replaces edits to that combo, so it must never run on connection changes.
  async function handleAutoFree() {
    if (isAutoFreeBusy) return
    isAutoFreeBusy = true
    try {
      const res = await api.autoFreeCombo()
      notifications.success(`${t('Auto Free Tier combo rebuilt')} (${res.models?.length ?? 0} ${t('models')})`)
      onRefresh()
    } catch (e) {
      notifications.error(formatApiError(e))
    } finally {
      isAutoFreeBusy = false
    }
  }

  // Auto Family: one fallback combo per model family (e.g. claude-sonnet)
  // across connected providers; additive, existing family combos are refreshed.
  async function handleAutoFamily() {
    if (isAutoFamilyBusy) return
    isAutoFamilyBusy = true
    try {
      const res = await api.autoFamilyCombos()
      if (res.count > 0) {
        notifications.success(`${t('Built')} ${res.count} ${res.count === 1 ? t('family combo') : t('family combos')}: ${res.created.join(', ')}`)
      } else {
        notifications.info(t('No model family has enough connected members yet'))
      }
      onRefresh()
    } catch (e) {
      notifications.error(formatApiError(e))
    } finally {
      isAutoFamilyBusy = false
    }
  }

  function openModelPicker(target: typeof modelPickerTarget) {
    modelPickerTarget = target
    showModelPicker = true
  }

  let addedModelValues = $derived.by(() => {
    if (modelPickerTarget === 'combo') return modalModels
    const poolKey = capacityPoolKey(modelPickerTarget)
    if (poolKey) return capacityAdapter[poolKey].models
    if (modelPickerTarget === 'judge') {
      const judge = editingCombo?.name ? comboStrategies[editingCombo.name]?.judgeModel : undefined
      return judge ? [judge] : []
    }
    if (modelPickerTarget === 'router') {
      const router = editingCombo?.name ? comboStrategies[editingCombo.name]?.routerModel : undefined
      return router ? [router] : []
    }
    return []
  })

  function handleSelectModel(val: string) {
    if (modelPickerTarget === 'combo') {
      if (!modalModels.includes(val)) modalModels = [...modalModels, val]
    } else if (capacityPoolKey(modelPickerTarget)) {
      const key = capacityPoolKey(modelPickerTarget)!
      const cur = capacityAdapter[key].models
      if (!cur.includes(val)) {
        saveCapacityAdapter({ ...capacityAdapter, [key]: { ...capacityAdapter[key], models: [...cur, val] } })
      }
    } else if (modelPickerTarget === 'judge' && editingCombo) {
      handleSetJudge(editingCombo.name, val)
      showModelPicker = false
    } else if (modelPickerTarget === 'router' && editingCombo) {
      handleSetRouterModel(editingCombo.name, val)
      showModelPicker = false
    }
  }

  function handleDeselectModel(val: string) {
    if (modelPickerTarget === 'combo') {
      modalModels = modalModels.filter((m) => m !== val)
    } else if (capacityPoolKey(modelPickerTarget)) {
      const key = capacityPoolKey(modelPickerTarget)!
      const cur = capacityAdapter[key].models
      saveCapacityAdapter({ ...capacityAdapter, [key]: { ...capacityAdapter[key], models: cur.filter((m) => m !== val) } })
    } else if (modelPickerTarget === 'judge' && editingCombo) {
      clearJudge(editingCombo.name)
      showModelPicker = false
    } else if (modelPickerTarget === 'router' && editingCombo) {
      handleSetRouterModel(editingCombo.name, '')
      showModelPicker = false
    }
  }
  async function handleDeleteCombos() {
    if (!confirmState) return
    const ids = confirmState.ids
    let deleted = 0
    for (const id of ids) {
      try {
        await api.deleteCombo(id)
        deleted++
      } catch (e) {
        console.error(`Failed to delete combo ${id}:`, e)
      }
    }
    confirmState = null
    clearSelection()
    onRefresh()
    if (deleted < ids.length) {
      notifications.error(`Deleted ${deleted} of ${ids.length} combo(s). The rest could not be removed.`)
    }
  }

  function handleDeleteSelected() {
    if (selectedCombos.length === 0) return
    confirmState = {
      name: selectedCombos.map((c) => c.name).join(', '),
      ids: selectedCombos.map((c) => c.id),
    }
  }

  let bulkStrategy = $state('')

  // Upstream rewrote the whole comboStrategies map and then one combo row per
  // selected combo. The settings endpoint now merges per combo, so only the
  // changed entries travel and the combo rows are not touched at all: the
  // strategy never lived on them.
  async function handleApplyBulkStrategy() {
    if (!bulkStrategy || selectedCombos.length === 0) return
    const targets = selectedCombos
    let next = comboStrategies
    for (const combo of targets) {
      next = updateComboStrategy(next, combo.name, bulkStrategy)
    }
    try {
      await saveComboStrategies(next)
      bulkStrategy = ''
      onRefresh()
    } catch (e) {
      notifications.info(
        'Failed to set strategy: ' + (e instanceof Error ? e.message : String(e))
      )
    }
  }

// Builds/refreshes the strongest-first combo from the models this gateway
  // can actually reach. The backend upserts one row and saves it on the
  // `intelligence` strategy; the list is reloaded so the new card appears.
  let autoIntelligenceLoading = $state(false)

  async function handleAutoIntelligence() {
    if (autoIntelligenceLoading) return
    autoIntelligenceLoading = true
    try {
      const res = await api.buildAutoIntelligenceCombo()
      notifications.info(
        res?.count
          ? `Auto Intelligence: ${res.count} model(s) ready in "${res.name}".`
          : t('Auto Intelligence: the combo is up to date.')
      )
      onRefresh()
    } catch (e) {
      notifications.error(formatApiError(e))
    } finally {
      autoIntelligenceLoading = false
    }
  }

</script>

<div class="flex min-w-0 flex-col gap-6 px-1 sm:px-0">
  <CombosHeader
    onCreateClick={openCreateModal}
    onAutoFree={handleAutoFree}
    onAutoFamily={handleAutoFamily}
    onOpenPresets={() => (showPresetsModal = true)}
    onAutoIntelligence={handleAutoIntelligence}
    autoFreeBusy={isAutoFreeBusy}
    autoFamilyBusy={isAutoFamilyBusy}
    autoIntelligenceLoading={autoIntelligenceLoading}
  />
  <div class="flex flex-wrap items-center justify-end gap-2">
    <div class="relative w-full sm:w-64">
      <Search class="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-text-muted" />
      <input
        type="text"
        bind:value={searchQuery}
        placeholder={t('Search combos…')}
        aria-label={t('Search combos')}
        class="w-full rounded-[10px] border border-transparent bg-surface-2 py-2 pl-9 pr-9 text-sm text-text-main transition-all duration-150 ease-out placeholder-text-muted/70 focus:border-brand-500/40 focus:outline-none focus:ring-2 focus:ring-brand-500/30"
      />
      {#if searchQuery}
        <button
          type="button"
          onclick={() => (searchQuery = '')}
          aria-label={t('Clear search')}
          class="absolute right-2 top-1/2 -translate-y-1/2 rounded p-1 text-text-muted transition-colors hover:text-text-main"
        >
          <X class="h-4 w-4" />
        </button>
      {/if}
    </div>
    <Button onclick={handleReconcile} variant="ghost" size="sm" loading={isReconciling}>{t('Reconcile rules')}</Button>
    {#if reconcileNote}
      <span class="text-[11px] text-text-muted">{reconcileNote}</span>
    {/if}
  </div>

  <!-- Upstream selection bar: the count is on the checkbox, and the bulk
       actions only exist while something is selected, so the destructive
       Delete is never sitting next to Create. -->
  {#if llmCombos.length > 0}
    <div
      class="flex min-w-0 flex-col gap-2 rounded-lg border border-black/5 bg-black/[0.015] px-3 py-2 dark:border-white/5 dark:bg-white/[0.02] sm:flex-row sm:items-center sm:justify-between"
    >
      <label class="flex cursor-pointer items-center gap-2 text-xs text-text-muted hover:text-primary select-none">
        <input
          type="checkbox"
          checked={allSelected}
          onchange={toggleSelectAll}
          class="h-3.5 w-3.5 rounded border-gray-300 text-primary focus:ring-primary"
        />
        <span>
          {selectedCombos.length > 0 ? `${selectedCombos.length} selected` : `Select all (${filteredCombos.length})`}
        </span>
      </label>

      {#if selectedCombos.length > 0 || normalizedQuery}
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          {#if normalizedQuery}
            <span class="text-xs text-text-muted">
              {filteredCombos.length} {t("of")} {llmCombos.length} {t("shown")}
            </span>
          {/if}
          {#if selectedCombos.length > 0}
            <div class="w-full min-w-[160px] sm:w-[200px]">
              <select
                bind:value={bulkStrategy}
                class="w-full bg-surface-2 border border-border rounded-lg px-2.5 py-1.5 text-xs text-text-main focus:outline-none focus:ring-brand-500 focus:border-brand-500 cursor-pointer"
              >
                <option value="" disabled>{t('Set strategy…')}</option>
                {#each comboStrategyOptions(globalComboStrategy) as strategy (strategy.value)}
                  <option value={strategy.value}>{strategy.value === INHERIT_STRATEGY
                    ? t('Inherit global') + ' — ' + t(strategy.label.slice('Inherit global — '.length))
                    : t(strategy.label)}</option>
                {/each}
              </select>
            </div>
            <Button
              size="sm"
              variant="outline"
              onclick={handleApplyBulkStrategy}
              disabled={!bulkStrategy}
              class="whitespace-nowrap"
            >{t('Apply Strategy')}</Button>
            <Button
              icon="delete"
              size="sm"
              variant="danger"
              onclick={handleDeleteSelected}
              class="whitespace-nowrap"
            >
              {t("Delete (")}{selectedCombos.length})
            </Button>
            <Button size="sm" variant="ghost" onclick={clearSelection} class="whitespace-nowrap">{t('Clear')}</Button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}

  <!-- Model arena (N18b): one prompt against up to six combo members. -->
  <div class="mb-6 rounded-xl border border-border bg-surface">
    <button
      type="button"
      class="w-full flex items-center gap-2 px-4 py-3 text-left"
      onclick={() => (arenaResults = [])}
      aria-expanded={arenaResults.length > 0 || arenaRunning}
    >
      <span class="material-symbols-outlined text-[18px] text-brand-500">compare_arrows</span>
      <span class="text-sm font-bold">{t('Model arena')}</span>
      <span class="text-xs text-text-muted">{t('— run one prompt against several members side by side')}</span>
    </button>
    <div class="px-4 pb-4 space-y-3">
      <textarea
        rows={2}
        bind:value={arenaPrompt}
        placeholder={t('Ask every selected member the same thing…')}
        class="w-full rounded-lg border border-border bg-surface-2 px-3 py-2 text-sm text-text-main focus:outline-none focus:border-brand-500"
      ></textarea>
      {#if arenaCandidates.length === 0}
        <p class="text-xs text-text-muted">{t('Combo members appear here once a combo has models.')}</p>
      {:else}
        <div class="flex flex-wrap gap-1.5">
          {#each arenaCandidates as candidate (candidate)}
            <button
              type="button"
              onclick={() => toggleArenaMember(candidate)}
              class="rounded-full border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer {arenaMembers.includes(candidate)
                ? 'border-brand-500 bg-brand-500/10 text-brand-500'
                : 'border-border text-text-muted hover:text-text-main'}"
            >
              {candidate}
            </button>
          {/each}
        </div>
      {/if}
      <div class="flex items-center gap-2">
        <button
          type="button"
          onclick={runArena}
          disabled={arenaRunning || arenaMembers.length === 0}
          class="rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-50 transition-colors"
        >
          {arenaRunning ? 'Running…' : `Run on ${arenaMembers.length} member${arenaMembers.length === 1 ? '' : 's'}`}
        </button>
        {#if arenaMembers.length > 0}
          <span class="text-[11px] text-text-muted">{arenaMembers.length}{t("/6 selected")}</span>
        {/if}
      </div>
      {#if arenaError}
        <p class="text-xs text-red-500" role="alert">{arenaError}</p>
      {/if}
      {#if arenaResults.length > 0}
        <div class="grid gap-3 md:grid-cols-2">
          {#each arenaResults as res (res.member)}
            <div class="rounded-lg border border-border bg-surface-2 p-3 space-y-1">
              <div class="flex items-center gap-2">
                <span class="text-xs font-bold text-text-main">{res.member}</span>
                {#if res.latencyMs}
                  <span class="text-[11px] text-text-muted">{res.latencyMs}{t("ms")}</span>
                {/if}
                {#if res.tokens}
                  <span class="text-[11px] text-text-muted">{res.tokens} tok</span>
                {/if}
              </div>
              {#if res.skipped}
                <p class="text-[11px] text-amber-500">{t("skipped —")} {res.skipped}</p>
              {:else if res.error}
                <p class="text-[11px] text-red-500">{res.error}</p>
              {:else}
                <p class="text-xs text-text-main whitespace-pre-wrap">{res.content}</p>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </div>

  <!-- Combos List -->
  {#if llmCombos.length === 0}
    <Card>
      <div class="text-center py-12">
        <div class="inline-flex items-center justify-center w-16 h-16 rounded-full bg-brand-500/10 text-brand-500 mb-4">
          <Layers class="w-8 h-8" />
        </div>
        <p class="text-text-main font-medium mb-1">{t('No combos yet')}</p>
        <p class="text-sm text-text-muted mb-4">{t('Create model combos with fallback support')}</p>
        <Button icon="add" onclick={openCreateModal} class="w-full sm:w-auto">{t('Create Combo')}</Button>
      </div>
    </Card>
  {:else}
    {#if filteredCombos.length === 0}
      <Card>
        <div class="text-center py-10">
          <p class="text-text-main font-medium mb-1">{t('No combos match “{query}”').replace('{query}', () => searchQuery.trim())}</p>
          <p class="text-sm text-text-muted mb-4">
            {t("Try a shorter query, or clear the search to see all")} {llmCombos.length} {t("combos.")}
          </p>
          <Button variant="secondary" onclick={() => (searchQuery = '')}>{t('Clear search')}</Button>
        </div>
      </Card>
    {:else}
      <div class="flex flex-col gap-4">
        {#each filteredCombos as combo (combo.id)}
          <ComboCard
            {combo}
            strategyInfo={comboStrategies[combo.name]}
            globalStrategy={globalComboStrategy}
            {copiedId}
            onSetStrategy={handleSetStrategy}
            onSetResponseTimeout={handleSetResponseTimeout}
            onToggleStoredOrder={handleToggleStoredOrder}
            onOpenJudgePicker={(c) => { editingCombo = c; openModelPicker('judge') }}
            onClearJudge={clearJudge}
            onOpenRouterPicker={(c) => { editingCombo = c; openModelPicker('router') }}
            onOpenPolicyModal={(c) => (policyCombo = c)}
            onCopy={copyName}
            onEdit={openEditModal}
            onDelete={(c) => (confirmState = { name: c.name, ids: [c.id] })}
            onTest={handleTestCombo}
            isTesting={!!testingCombos[combo.id]}
            testData={comboTestResults[combo.id]}
            isSelected={selectedIds.has(combo.id)}
            onToggleSelect={toggleSelect}
          />
        {/each}
      </div>
    {/if}
  {/if}

  <!-- Vision / Audio Adapter Section -->
  <CapacityAdapterSection
    {capacityAdapter}
    onSaveAdapter={saveCapacityAdapter}
    onOpenModelPicker={openModelPicker}
  />
</div>

<!-- Create / Edit Combo Modal (key forces remount = upstream remount reset) -->
{#key editingCombo?.id || modalNameResetKey}
  <CreateComboModal
    isOpen={isCreatingOpen}
    {editingCombo}
    models={modalModels}
    isSaving={isSavingCombo}
    saveError={comboSaveError}
    responseTimeoutMs={editingCombo ? comboStrategies[editingCombo.name]?.firstTokenTimeoutMs ?? 0 : 0}
    responseGraceMs={editingCombo ? comboStrategies[editingCombo.name]?.firstTokenGraceMs : undefined}
    budgetLimitUsd={editingCombo?.budgetLimitMicros ? editingCombo.budgetLimitMicros / 1_000_000 : undefined}
    budgetPeriodSeed={editingCombo?.budgetPeriod || 'monthly'}
    onClose={closeModal}
    onSave={handleSaveCombo}
    onOpenModelPicker={() => openModelPicker('combo')}
    onUpdateModels={(newModels) => (modalModels = newModels)}
  />
{/key}

<!-- Model Picker Modal -->
<ModelPickerModal
  isOpen={showModelPicker}
  target={modelPickerTarget}
  {connections}
  combos={llmCombos}
  {providerNodes}
  currentComboName={editingCombo?.name}
  {addedModelValues}
  onSelect={handleSelectModel}
  onDeselect={handleDeselectModel}
  onClose={() => (showModelPicker = false)}
/>

<!-- Smart Router policy editor (upstream SmartPolicyModal parity) -->
<SmartPolicyModal
  isOpen={!!policyCombo}
  onClose={() => (policyCombo = null)}
  comboName={policyCombo?.name || ''}
  currentPolicy={policyCombo ? comboStrategies[policyCombo.name]?.smartPolicy : undefined}
  currentThreshold={policyCombo ? comboStrategies[policyCombo.name]?.confidenceThreshold : undefined}
  onSave={(cfg) => policyCombo && handleSaveSmartPolicy(policyCombo.name, cfg)}
/>

<!-- Confirm Delete Modal (upstream ConfirmModal parity) -->
<ConfirmModal
  isOpen={!!confirmState}
  title={t('Delete Combo')}
  message={
    confirmState
      ? confirmState.ids.length === 1
        ? `Delete combo "${confirmState.name}"?`
        : `Delete ${confirmState.ids.length} combo(s)? (${confirmState.name})`
      : 'Delete this combo?'
  }
  onClose={() => (confirmState = null)}
  onConfirm={handleDeleteCombos}
/>

<!-- Combo presets import (Cursor / Claude) -->
<ComboPresetsModal
  isOpen={showPresetsModal}
  onClose={() => (showPresetsModal = false)}
  onCreated={onRefresh}
/>
