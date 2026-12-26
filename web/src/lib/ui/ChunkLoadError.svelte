<!-- 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  // Shown when a lazy view's chunk cannot be fetched: the tab is running a
  // bundle from before a deploy, so the chunk it asks for no longer exists on
  // the server. Without this panel the await block sat on its spinner forever
  // and the sidebar looked broken. chunkLoad.ts already tried one reload; this
  // is the state after that retry, so it asks the operator to reload by hand.
  import { AlertTriangle, RotateCw } from 'lucide-svelte'
  import { t } from '../i18n.svelte'
  import Button from './Button.svelte'

  interface Props {
    error?: unknown
    /** Vertical space reserved for the panel; matches the caller's spinner. */
    minHeight?: string
  }

  let { error, minHeight = 'min-h-[60vh]' }: Props = $props()

  const detail = $derived(error instanceof Error ? error.message : String(error ?? ''))
</script>

<div
  class="{minHeight} flex flex-col items-center justify-center gap-3 rounded-[14px] border border-dashed border-border bg-surface p-6 text-center"
  role="alert"
>
  <AlertTriangle class="h-6 w-6 text-brand-500" aria-hidden="true" />
  <p class="text-sm font-semibold text-text-main">{t('This page could not be loaded')}</p>
  <p class="max-w-md text-xs text-text-muted">
    {t('The gateway was updated while this tab was open, so part of the dashboard is out of date. Reload to pick up the new version.')}
  </p>
  <Button size="sm" onclick={() => window.location.reload()}>
    <RotateCw class="mr-1 h-3.5 w-3.5" />{t('Reload')}
  </Button>
  {#if detail}
    <p class="max-w-md break-all text-[10px] text-text-subtle">{detail}</p>
  {/if}
</div>