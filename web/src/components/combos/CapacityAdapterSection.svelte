<!-- 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import { ArrowDown, ArrowUp, Brain, Eye, X } from 'lucide-svelte'
  import Button from '../../lib/ui/Button.svelte'
  import Card from '../../lib/ui/Card.svelte'
  import Toggle from '../../lib/ui/Toggle.svelte'
  import type { CapacityAdapterState } from './types'
  import { getModelCaps } from '../../lib/models'

  type PoolKey = keyof CapacityAdapterState
  const previewLimit = 3
  let expanded = $state<Partial<Record<PoolKey, boolean>>>({})

  interface Props {
    capacityAdapter: CapacityAdapterState
    onSaveAdapter: (next: CapacityAdapterState) => void
    onOpenModelPicker: (target: PoolKey) => void
  }

  let {
    capacityAdapter,
    onSaveAdapter,
    onOpenModelPicker,
  }: Props = $props()

  // One descriptor per pool, so the four cards render from one block instead
  // of four hand-copied ones that drift apart.
  const pools: { key: PoolKey; label: string; hint: string; icon: string; showCaps: boolean }[] = [
    { key: 'vision', label: 'Vision', hint: '— images (png, jpg, webp, …)', icon: 'visibility', showCaps: true },
    { key: 'audioInput', label: 'Audio', hint: '— audio input', icon: 'graphic_eq', showCaps: false },
    { key: 'pdf', label: 'PDF', hint: '— document input', icon: 'description', showCaps: false },
    { key: 'videoInput', label: 'Video', hint: '— video input', icon: 'videocam', showCaps: false },
  ]

  function toggleAdapter(type: PoolKey, enabled: boolean) {
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], enabled },
    })
  }

  function toggleAdapterRoundRobin(type: PoolKey, roundRobin: boolean) {
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], roundRobin },
    })
  }

  function moveAdapterModel(type: PoolKey, index: number, delta: number) {
    const arr = [...capacityAdapter[type].models]
    const target = index + delta
    if (target < 0 || target >= arr.length) return
    // Keep the moved row visible when it crosses the preview boundary.
    if (target >= previewLimit) expanded[type] = true
    const temp = arr[index]
    arr[index] = arr[target]
    arr[target] = temp
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], models: arr },
    })
  }

  function removeAdapterModel(type: PoolKey, index: number) {
    const arr = capacityAdapter[type].models.filter((_, i) => i !== index)
    onSaveAdapter({
      ...capacityAdapter,
      [type]: { ...capacityAdapter[type], models: arr },
    })
  }
</script>

<div class="flex flex-col gap-3">
  <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
    <div class="min-w-0">
      <p class="text-sm font-medium text-text-main">{t('Vision Adapter')}</p>
      <p class="text-xs text-text-muted mt-0.5">{t('Your model can\'t read image/audio? Auto-switches to a model in the pool below.')}</p>
    </div>
  </div>
  <div class="flex flex-col gap-4">
    {#each pools as pool (pool.key)}
      {@const { enabled, roundRobin, models } = capacityAdapter[pool.key]}
      {@const isExpanded = expanded[pool.key] ?? false}
      {@const visibleModels = isExpanded ? models : models.slice(0, previewLimit)}
      <Card padding="sm" class={enabled ? '' : 'opacity-50'}>
        <div class="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div class="flex min-w-0 flex-1 items-start gap-3 sm:items-center">
            <Toggle
              checked={enabled}
              onChange={(v) => toggleAdapter(pool.key, v)}
            />

            <div class="size-8 rounded-lg bg-brand-500/10 flex items-center justify-center shrink-0">
              <span class="material-symbols-outlined text-brand-500 text-[18px]">{pool.icon}</span>
            </div>

            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-1.5">
                <code class="font-mono text-sm font-medium text-text-main">{t(pool.label)}</code>
                <span class="text-[10px] text-text-muted">{t(pool.hint)}</span>
              </div>
            </div>
          </div>

          <div class="flex w-full flex-col gap-2 sm:w-auto sm:flex-row sm:items-center sm:gap-3 sm:shrink-0">
            <label class="flex items-center gap-1.5 text-xs text-text-muted cursor-pointer select-none">
              <Toggle
                checked={roundRobin}
                disabled={!enabled}
                onChange={(v) => toggleAdapterRoundRobin(pool.key, v)}
              />
              <span>{t('Round')}</span>
            </label>
            <Button
              icon="add"
              variant="ghost"
              size="sm"
              onclick={() => onOpenModelPicker(pool.key)}
              disabled={!enabled}
              title={t('Add ' + pool.label + ' model')}
            >{t('Add Model')}</Button>
          </div>
        </div>

        {#if models.length === 0}
          <p class="mt-3 text-center text-xs text-text-muted italic">{t('No models')}</p>
        {:else}
          <ol
            id={`adapter-${pool.key}-models`}
            aria-label={t(pool.label)}
            class="mt-3 divide-y divide-border-subtle rounded-[10px] border border-border-subtle text-xs"
          >
            {#each visibleModels as model, idx (`${model}-${idx}`)}
              {@const caps = pool.showCaps && getModelCaps(model)}
              <li class="flex items-center gap-2 px-2 py-1 hover:bg-surface-2">
                <span class="w-6 shrink-0 text-center tabular-nums text-text-muted">{idx + 1}</span>
                <code class="min-w-0 flex-1 wrap-anywhere font-mono text-text-main">{model}</code>
                {#if caps && caps.vision}
                  <span title={t('Vision — Supports image input')}><Eye class="size-3 text-blue-500" /></span>
                {/if}
                {#if caps && caps.reasoning}
                  <span title={t('Reasoning — Supports reasoning / thinking')}><Brain class="size-3 text-amber-500" /></span>
                {/if}
                <div class="flex shrink-0 items-center gap-1 text-text-muted">
                  <button
                    type="button"
                    onclick={() => moveAdapterModel(pool.key, idx, -1)}
                    disabled={!enabled || idx === 0}
                    class="cursor-pointer rounded p-1.5 enabled:hover:text-brand-500 disabled:cursor-not-allowed disabled:opacity-30"
                    title={t('Move up')}
                  >
                    <ArrowUp class="size-4" />
                  </button>
                  <button
                    type="button"
                    onclick={() => moveAdapterModel(pool.key, idx, 1)}
                    disabled={!enabled || idx === models.length - 1}
                    class="cursor-pointer rounded p-1.5 enabled:hover:text-brand-500 disabled:cursor-not-allowed disabled:opacity-30"
                    title={t('Move down')}
                  >
                    <ArrowDown class="size-4" />
                  </button>
                  <button
                    type="button"
                    onclick={() => removeAdapterModel(pool.key, idx)}
                    disabled={!enabled}
                    class="cursor-pointer rounded p-1.5 enabled:hover:text-red-500 disabled:cursor-not-allowed disabled:opacity-30"
                    title={t('Remove model')}
                  >
                    <X class="size-4" />
                  </button>
                </div>
              </li>
            {/each}
          </ol>
          {#if models.length > previewLimit}
            <button
              type="button"
              aria-expanded={isExpanded}
              aria-controls={`adapter-${pool.key}-models`}
              onclick={() => (expanded[pool.key] = !isExpanded)}
              class="mt-1 cursor-pointer px-2 py-1 text-xs font-medium text-brand-500 hover:underline"
            >
              {isExpanded ? t('Show less') : `+${models.length - previewLimit} ${t('more')}`}
            </button>
          {/if}
        {/if}
      </Card>
    {/each}
  </div>
</div>
