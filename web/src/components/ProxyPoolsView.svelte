<!-- 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../lib/i18n.svelte'
  // Port of upstream src/app/(dashboard)/dashboard/proxy-pools/page.js
  import { onMount } from 'svelte'
  import Badge from '../lib/ui/Badge.svelte'
  import Button from '../lib/ui/Button.svelte'
  import Card from '../lib/ui/Card.svelte'
  import Input from '../lib/ui/Input.svelte'
  import Modal from '../lib/ui/Modal.svelte'
  import Toggle from '../lib/ui/Toggle.svelte'
  import Menu from '../lib/ui/Menu.svelte'
  import MenuItem from '../lib/ui/MenuItem.svelte'
  import CountedSelect from '../lib/ui/CountedSelect.svelte'
  import { api, getAuthHeaders, type ProxyPool } from '../api/client'
  import { notifications } from '../lib/notifications'
  import { parseProxyLine } from '../lib/proxy-import'
  import {
    filterProxyPools,
    getLatencyBadge,
    getStatusVariant,
    hasMeasuredLatency,
    isFailedStatus,
    partitionFailedPools,
    poolStatusCounts,
    sortProxyPools,
    type PoolSortOption,
    type PoolStatusFilter
  } from './proxypools/helpers'

  interface BulkOutcome {
    ok: number
    blocked: number
    failed: number
    blockedBy: string[]
  }

  function formatDateTime(value: string | null | undefined): string {
    if (!value) return 'Never'
    const date = new Date(value)
    if (Number.isNaN(date.getTime())) return 'Never'
    return date.toLocaleString()
  }

  interface PoolForm {
    name: string
    proxyUrl: string
    noProxy: string
    isActive: boolean
    strictProxy: boolean
  }

  function normalizeFormData(data: Partial<ProxyPool> = {}): PoolForm {
    return {
      name: data.name || '',
      proxyUrl: data.proxyUrl || '',
      noProxy: data.noProxy || '',
      isActive: data.isActive !== false,
      strictProxy: data.strictProxy === true,
    }
  }

  let proxyPools = $state<ProxyPool[]>([])
  let loading = $state(true)
  // Set when the pool list failed to load: the page must not render the
  // "No proxy pool entries yet" empty state for a failed request.
  let loadError = $state<string | null>(null)
  let showFormModal = $state(false)
  // Which half of the add dialog is showing. Adding one pool by hand and adding
  // a pasted list were two separate modals opened by two separate buttons; they
  // are one task, so they became one dialog with two tabs (issue #224).
  let formTab = $state<'single' | 'bulk'>('single')
  let showVercelModal = $state(false)
  let showCloudflareModal = $state(false)
  let showDenoModal = $state(false)
  let showNetlifyModal = $state(false)
  let showRelayMenu = $state(false)
  let editingPool = $state<ProxyPool | null>(null)
  let formData = $state<PoolForm>(normalizeFormData())
  let batchImportText = $state('')
  let vercelForm = $state({ vercelToken: '', projectName: 'vercel-relay' })
  let cloudflareForm = $state({ accountId: '', apiToken: '', projectName: 'cloudflare-relay' })
  let denoForm = $state({ denoToken: '', orgDomain: '', projectName: '' })
  let netlifyForm = $state({ netlifyToken: '', projectName: 'netlify-relay' })
  let saving = $state(false)
  let importing = $state(false)
  let deploying = $state(false)
  let testingId = $state<string | null>(null)
  // N14 harvest: one inline panel at a time, keyed by pool id.
  let harvestPoolId = $state<string | null>(null)
  let harvestText = $state('')
  let harvestBusy = $state(false)
  let selectedIds = $state<string[]>([])
  let healthChecking = $state(false)
  let healthProgress = $state({ current: 0, total: 0 })
  let bulkBusy = $state(false)
  let confirmState = $state<{
    title: string
    message: string
    confirmText?: string
    onConfirm: () => Promise<void> | void
  } | null>(null)
  // Failed pools the delete guard cannot remove because a connection or a
  // provider strategy still pins them; listed after Delete Failed so the
  // operator sees who holds each one instead of a disappearing toast.
  let boundFailedPools = $state<ProxyPool[]>([])
  let relayMenuRef = $state<HTMLDivElement | null>(null)

  // Tested pools float to the top (most recently tested first);
  // never-tested pools keep backend order below.
  // Array.prototype.sort is stable, so ties preserve fetch order.
  function sortPools(pools: ProxyPool[]): ProxyPool[] {
    return pools.toSorted((a, b) => {
      const at = a.lastTestedAt ? Date.parse(a.lastTestedAt) || 0 : 0
      const bt = b.lastTestedAt ? Date.parse(b.lastTestedAt) || 0 : 0
      if (at !== 0 || bt !== 0) return bt - at
      return 0
    })
  }

  async function fetchProxyPools() {
    try {
      proxyPools = sortPools(await api.getProxyPools(true))
      loadError = null
    } catch (err) {
      console.error('Error fetching proxy pools:', err)
      loadError = err instanceof Error ? err.message : t('Failed to load proxy pools')
    } finally {
      loading = false
    }
  }

  onMount(() => {
    fetchProxyPools()
  })

  // Close the Deploy Relay menu on outside click (upstream parity).
  $effect(() => {
    if (!showRelayMenu || typeof document === 'undefined') return
    const onDown = (e: MouseEvent) => {
      if (relayMenuRef && !relayMenuRef.contains(e.target as Node)) showRelayMenu = false
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  })

  // Drop selections for pools that no longer exist.
  // Guard the write: assigning a fresh array unconditionally would retrigger
  // this effect forever (new identity each run) and freeze the page on loading.
  $effect(() => {
    const ids = new Set(proxyPools.map((p) => p.id))
    if (selectedIds.some((id) => !ids.has(id))) {
      selectedIds = selectedIds.filter((id) => ids.has(id))
    }
  })

  let statusFilter = $state<PoolStatusFilter>('all')
  let sortOption = $state<PoolSortOption>('default')

  let counts = $derived(poolStatusCounts(proxyPools))
  let activeCount = $derived(counts.active)
  let failedCount = $derived(counts.failed)

  let filteredPools = $derived(filterProxyPools(proxyPools, statusFilter))
  let displayedPools = $derived(sortProxyPools(filteredPools, sortOption))

  // The status filter is a dropdown rather than four pills with the count in
  // brackets: beside the sort picker and the two bulk-cleanup buttons that row
  // was the widest fixed thing left on the page, and it wrapped to three lines
  // on a phone (issue #261).
  let statusOptions = $derived([
    { value: 'all', label: 'All', count: proxyPools.length },
    { value: 'active', label: 'Active', count: counts.active },
    { value: 'passed', label: 'Passed', count: counts.passed },
    { value: 'failed', label: 'Failed', count: counts.failed }
  ] satisfies { value: PoolStatusFilter; label: string; count: number }[])

  let allSelected = $derived(
    displayedPools.length > 0 && displayedPools.every((p) => selectedIds.includes(p.id))
  )

  function toggleSelect(id: string) {
    selectedIds = selectedIds.includes(id)
      ? selectedIds.filter((x) => x !== id)
      : [...selectedIds, id]
  }

  function toggleSelectAll() {
    if (allSelected) {
      const displayedIdSet = new Set(displayedPools.map((p) => p.id))
      selectedIds = selectedIds.filter((id) => !displayedIdSet.has(id))
    } else {
      const set = new Set([...selectedIds, ...displayedPools.map((p) => p.id)])
      selectedIds = Array.from(set)
    }
  }

  function clearSelection() {
    selectedIds = []
  }

  function resetForm() {
    editingPool = null
    formData = normalizeFormData()
  }

  function openCreateModal(tab: 'single' | 'bulk' = 'single') {
    resetForm()
    batchImportText = ''
    formTab = tab
    showFormModal = true
  }

  function openEditModal(pool: ProxyPool) {
    editingPool = pool
    formData = normalizeFormData(pool)
    formTab = 'single'
    showFormModal = true
  }

  function closeFormModal() {
    // A save or a bulk import already running writes rows, so dismissing the
    // dialog mid-flight would leave the operator with no view of what landed.
    if (saving || importing) return
    showFormModal = false
    resetForm()
    batchImportText = ''
    formTab = 'single'
  }

  function openVercelModal() {
    vercelForm = { vercelToken: '', projectName: 'vercel-relay' }
    showVercelModal = true
  }

  function closeVercelModal() {
    if (deploying) return
    showVercelModal = false
  }

  function openCloudflareModal() {
    cloudflareForm = { accountId: '', apiToken: '', projectName: 'cloudflare-relay' }
    showCloudflareModal = true
  }

  function closeCloudflareModal() {
    if (deploying) return
    showCloudflareModal = false
  }

  function openDenoModal() {
    denoForm = { denoToken: '', orgDomain: '', projectName: '' }
    showDenoModal = true
  }

  function closeDenoModal() {
    if (deploying) return
    showDenoModal = false
  }

  function openNetlifyModal() {
    netlifyForm = { netlifyToken: '', projectName: 'netlify-relay' }
    showNetlifyModal = true
  }

  function closeNetlifyModal() {
    if (deploying) return
    showNetlifyModal = false
  }

  async function handleSave() {
    if (saving || importing) return
    const poolToEdit = editingPool
    const payload = {
      name: formData.name.trim(),
      proxyUrl: formData.proxyUrl.trim(),
      noProxy: formData.noProxy.trim(),
      isActive: formData.isActive === true,
      strictProxy: formData.strictProxy === true,
    }
    if (!payload.name || !payload.proxyUrl) return
    saving = true
    try {
      if (poolToEdit) {
        await api.updateProxyPool(poolToEdit.id, payload)
      } else {
        await api.createProxyPool(payload)
      }
      await fetchProxyPools()
      // The save has landed, so the in-flight guard must be released before
      // closing: closeFormModal refuses while `saving` is still true, which
      // used to leave the filled form open with Save enabled again — one
      // more click away from a duplicate pool.
      saving = false
      closeFormModal()
      notifications.success(poolToEdit ? 'Proxy pool updated' : 'Proxy pool created')
    } catch (err) {
      console.error('Error saving proxy pool:', err)
      notifications.error(err instanceof Error ? err.message : 'Failed to save proxy pool')
    } finally {
      saving = false
    }
  }

  function handleDelete(pool: ProxyPool) {
    confirmState = {
      title: 'Delete Proxy Pool',
      message: `Delete proxy pool "${pool.name}"?`,
      onConfirm: async () => {
        confirmState = null
        try {
          const res = await fetch(`/api/proxy-pools/${encodeURIComponent(pool.id)}`, {
            method: 'DELETE',
            headers: getAuthHeaders(),
          })
          if (res.ok) {
            proxyPools = proxyPools.filter((item) => item.id !== pool.id)
            notifications.success('Proxy pool deleted')
            return
          }
          const data = await res.json().catch(() => ({}))
          if (res.status === 409) {
            const who = describeUsedBy(data)
            notifications.warning(
              who
                ? `Cannot delete: the pool is still used by ${who}. Unbind it there first.`
                : `Cannot delete: the pool is still in use (${data.boundConnectionCount || 0} binding(s)).`
            )
          } else {
            notifications.error(data.error || data?.error?.message || t('Failed to delete proxy pool'))
          }
        } catch (err) {
          console.error('Error deleting proxy pool:', err)
          notifications.error(t('Failed to delete proxy pool'))
        }
      },
    }
  }

  async function handleHarvest(poolId: string) {
    const lines = harvestText
      .split(/\n/)
      .map((l) => l.trim())
      .filter((l) => l.length > 0)
    if (lines.length === 0) {
      notifications.error('Paste at least one proxy URL, one per line.')
      return
    }
    harvestBusy = true
    try {
      const res = await api.harvestProxyPool(poolId, { proxies: lines })
      notifications.success(
        `Harvest: ${res.added} ingested, ${res.alive} alive, ${res.dropped} dropped (pool now ${res.poolSize}).`
      )
      harvestPoolId = null
      harvestText = ''
      await fetchProxyPools()
    } catch (e) {
      notifications.error(`Harvest failed: ${e instanceof Error ? e.message : String(e)}`)
    } finally {
      harvestBusy = false
    }
  }

  async function handleTest(poolId: string) {
    testingId = poolId
    try {
      const data = await api.testProxyPool(poolId)
      proxyPools = proxyPools.map((p) =>
        p.id === poolId
          ? {
              ...p,
              testStatus: data.status || (data.success ? 'passed' : 'failed'),
              latency: typeof data.latency === 'number' ? data.latency : p.latency,
              lastTestedAt: new Date().toISOString(),
            }
          : p
      )
      await fetchProxyPools()
      if (data.success) {
        notifications.success(
          typeof data.total === 'number' && data.total > 0
            ? `Proxy test passed (${data.alive ?? data.total}/${data.total} alive)`
            : 'Proxy test passed'
        )
      } else {
        notifications.error(data.error || 'Proxy test failed')
      }
    } catch (err) {
      console.error('Error testing proxy pool:', err)
      notifications.error('Failed to test proxy')
    } finally {
      testingId = null
    }
  }

  async function handleToggleActive(pool: ProxyPool) {
    const next = !pool.isActive
    proxyPools = proxyPools.map((p) => (p.id === pool.id ? { ...p, isActive: next } : p))
    try {
      await api.updateProxyPool(pool.id, { isActive: next })
    } catch (err) {
      console.error('Error toggling active:', err)
      proxyPools = proxyPools.map((p) => (p.id === pool.id ? { ...p, isActive: pool.isActive } : p))
      notifications.error('Failed to update active state')
    }
  }

  async function bulkSetActive(isActive: boolean) {
    const targets = selectedIds.length > 0 ? selectedIds : proxyPools.map((p) => p.id)
    if (targets.length === 0) return
    bulkBusy = true
    try {
      let ok = 0
      let failed = 0
      for (const id of targets) {
        try {
          await api.updateProxyPool(id, { isActive })
          ok += 1
        } catch {
          failed += 1
        }
      }
      await fetchProxyPools()
      notifications.success(
        `${isActive ? 'Activated' : 'Deactivated'} ${ok}${failed ? `, failed ${failed}` : ''}`
      )
    } finally {
      bulkBusy = false
    }
  }

  function bulkDelete() {
    if (selectedIds.length === 0) return
    const count = selectedIds.length
    confirmState = {
      title: 'Delete Proxy Pools',
      message: `Delete ${count} proxy pool(s)?`,
      onConfirm: async () => {
        confirmState = null
        bulkBusy = true
        try {
          const outcome = await deletePools(selectedIds)
          await fetchProxyPools()
          clearSelection()
          reportBulk(outcome, 'Deleted')
        } finally {
          bulkBusy = false
        }
      },
    }
  }

  // The raw fetch is deliberate here: the gateway answers 409 while a pool is
  // pinned by a connection or provider strategy, and the caller has to tell
  // that apart from a real failure instead of collapsing both into one thrown
  // Error. blockedBy keeps the first "used by" names so the summary can say
  // what still pins a pool instead of only how many were kept.
  async function deletePools(ids: string[]): Promise<BulkOutcome> {
    const outcome: BulkOutcome = { ok: 0, blocked: 0, failed: 0, blockedBy: [] }
    for (const id of ids) {
      try {
        const res = await fetch(`/api/proxy-pools/${encodeURIComponent(id)}`, {
          method: 'DELETE',
          headers: getAuthHeaders(),
        })
        if (res.ok) outcome.ok += 1
        else if (res.status === 409) {
          outcome.blocked += 1
          const data = await res.json().catch(() => ({}))
          const who = describeUsedBy(data)
          if (who) outcome.blockedBy.push(who)
        } else outcome.failed += 1
      } catch {
        outcome.failed += 1
      }
    }
    return outcome
  }

  // describeUsedBy renders the 409/usedBy block the API returns: which
  // connections (with provider) and provider strategies still pin the pool.
  function describeUsedBy(data: any): string {
    const parts: string[] = []
    const conns = data?.usedBy?.connections as Array<{ name?: string; provider?: string; id?: string }> | undefined
    for (const c of conns ?? []) {
      const label = c.name || c.id || 'connection'
      parts.push(c.provider ? `connection "${label}" (${c.provider})` : `connection "${label}"`)
    }
    const provs = data?.usedBy?.providers as string[] | undefined
    for (const p of provs ?? []) parts.push(`provider strategy "${p}"`)
    return parts.join(', ')
  }

  async function disablePools(ids: string[]): Promise<BulkOutcome> {
    const outcome: BulkOutcome = { ok: 0, blocked: 0, failed: 0, blockedBy: [] }
    for (const id of ids) {
      try {
        await api.updateProxyPool(id, { isActive: false })
        outcome.ok += 1
      } catch {
        outcome.failed += 1
      }
    }
    return outcome
  }

  // A bulk action must never claim more than the server confirmed: a pool left
  // active keeps carrying live traffic, and the user needs to see that.
  function reportBulk(outcome: BulkOutcome, verb: string) {
    const parts = [`${verb} ${outcome.ok}`]
    if (outcome.blocked > 0) {
      const who = outcome.blockedBy.length > 0 ? ` (${outcome.blockedBy[0]}${outcome.blockedBy.length > 1 ? ', …' : ''})` : ''
      parts.push(`${outcome.blocked} still in use${who}`)
    }
    if (outcome.failed > 0) parts.push(`${outcome.failed} failed`)
    const summary = parts.join(', ')
    if (outcome.blocked === 0 && outcome.failed === 0) notifications.success(summary)
    else notifications.warning(summary)
  }

  async function handleHealthCheck(forceAll = false) {
    const targets =
      !forceAll && selectedIds.length > 0
        ? proxyPools.filter((p) => selectedIds.includes(p.id))
        : proxyPools
    if (targets.length === 0) return
    healthChecking = true
    healthProgress = { current: 0, total: targets.length }
    let alive = 0
    const deadIds: string[] = []
    let done = 0
    const CONCURRENCY = 10
    const queue = [...targets]

    const worker = async () => {
      while (queue.length > 0) {
        const pool = queue.shift()
        if (!pool) break
        try {
          const data = await api.testProxyPool(pool.id)
          if (data.success) {
            alive += 1
          } else {
            deadIds.push(pool.id)
          }
          proxyPools = proxyPools.map((p) =>
            p.id === pool.id
              ? {
                  ...p,
                  testStatus: data.status || (data.success ? 'passed' : 'failed'),
                  latency: typeof data.latency === 'number' ? data.latency : p.latency,
                  lastTestedAt: new Date().toISOString(),
                }
              : p
          )
        } catch {
          deadIds.push(pool.id)
          proxyPools = proxyPools.map((p) =>
            p.id === pool.id
              ? {
                  ...p,
                  testStatus: 'failed',
                  latency: 0,
                  lastTestedAt: new Date().toISOString(),
                }
              : p
          )
        } finally {
          done += 1
          healthProgress = { current: done, total: targets.length }
        }
      }
    }

    await Promise.all(
      Array.from({ length: Math.min(CONCURRENCY, targets.length) }, () => worker())
    )
    await fetchProxyPools()
    healthChecking = false
    healthProgress = { current: 0, total: 0 }

    if (deadIds.length > 0) {
      const dead = deadIds.length
      confirmState = {
        title: 'Delete Dead Proxies',
        message: `Alive: ${alive}, Dead: ${dead}.\n\nDead pools were deactivated by the check. Delete ${dead} dead ${dead === 1 ? 'proxy' : 'proxies'}? Pools pinned by a connection or provider strategy are kept.`,
        confirmText: 'Delete Dead',
        onConfirm: async () => {
          confirmState = null
          bulkBusy = true
          try {
            const outcome = await deletePools(deadIds)
            await fetchProxyPools()
            reportBulk(outcome, 'Deleted')
          } finally {
            bulkBusy = false
          }
        },
      }
    } else {
      notifications.success(`Health check done. Alive: ${alive}, Dead: ${deadIds.length}`)
    }
  }

  async function handleDisableFailed() {
    const failed = proxyPools.filter((p) => isFailedStatus(p) && p.isActive !== false)
    if (failed.length === 0) {
      notifications.info('No active failed proxies found')
      return
    }
    bulkBusy = true
    try {
      const outcome = await disablePools(failed.map((p) => p.id))
      await fetchProxyPools()
      reportBulk(outcome, 'Disabled')
    } finally {
      bulkBusy = false
    }
  }

  function handleDeleteFailed() {
    const { deletable, bound } = partitionFailedPools(proxyPools)
    if (deletable.length === 0 && bound.length === 0) {
      notifications.info('No failed proxies to delete')
      return
    }
    confirmState = {
      title: 'Delete Failed Proxies',
      message:
        bound.length > 0
          ? `${deletable.length} of ${deletable.length + bound.length} failed proxy pool${deletable.length + bound.length === 1 ? '' : 's'} can be deleted. ${bound.length} ${bound.length === 1 ? 'is' : 'are'} still bound to a connection or provider strategy and will be kept.`
          : `Are you sure you want to delete ${deletable.length} failed proxy pool${deletable.length === 1 ? '' : 's'}? This action cannot be undone.`,
      confirmText: deletable.length > 0 ? 'Delete Failed' : 'Close',
      onConfirm: async () => {
        confirmState = null
        if (deletable.length === 0) {
          boundFailedPools = bound
          return
        }
        bulkBusy = true
        try {
          // Bound pools are skipped entirely: DELETE answers 409 for them, and
          // disabling them first would only mutate their state for nothing.
          await disablePools(deletable.map((p) => p.id))
          const outcome = await deletePools(deletable.map((p) => p.id))
          await fetchProxyPools()
          reportBulk(outcome, 'Deleted')
          if (bound.length > 0) boundFailedPools = bound
        } finally {
          bulkBusy = false
        }
      },
    }
  }

  async function handleBatchImport() {
    const lines = batchImportText
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean)

    if (lines.length === 0) {
      notifications.warning('Please paste at least one proxy line.')
      return
    }

    const parsedEntries: { proxyUrl: string; name: string }[] = []
    const invalidLines: string[] = []

    lines.forEach((line, index) => {
      try {
        const parsed = parseProxyLine(line)
        if (parsed) parsedEntries.push(parsed)
      } catch (err) {
        invalidLines.push(`Line ${index + 1}: ${err instanceof Error ? err.message : 'Invalid'}`)
      }
    })

    if (invalidLines.length > 0) {
      notifications.error(`Invalid proxy format:\n${invalidLines.join('\n')}`)
      return
    }

    importing = true
    try {
      // Dedupe on the proxy URL alone, normalised. The old key appended the
      // existing pool's noProxy list (``url|||noProxy``) but compared against
      // the imported entry's ``url|||``, so a pool with a noProxy set never
      // matched and the same URL was imported as a duplicate. Every member of
      // a multi-URL pool counts as taken.
      const normalizeImportKey = (raw: string) => (raw || '').trim().replace(/\/+$/, '').toLowerCase()
      const existingKeys = new Set(
        proxyPools.flatMap((pool) => {
          const urls = Array.isArray(pool.urls) && pool.urls.length > 0 ? pool.urls : [pool.proxyUrl || '']
          return urls.map(normalizeImportKey).filter(Boolean)
        })
      )

      let created = 0
      let skipped = 0
      let failed = 0

      for (const entry of parsedEntries) {
        const dedupeKey = normalizeImportKey(entry.proxyUrl)
        if (!dedupeKey || existingKeys.has(dedupeKey)) {
          skipped += 1
          continue
        }
        try {
          await api.createProxyPool({
            name: entry.name,
            proxyUrl: entry.proxyUrl,
            noProxy: '',
            isActive: true,
          })
          created += 1
          existingKeys.add(dedupeKey)
        } catch {
          failed += 1
        }
      }

      await fetchProxyPools()
      // The import ran to completion, so the dialog can close now. closeFormModal
      // refuses while `importing` is still true, which is why this clears the
      // draft directly instead of going through it.
      showFormModal = false
      batchImportText = ''
      formTab = 'single'
      notifications.success(
        `Batch import completed: Created ${created}, Skipped ${skipped}, Failed ${failed}`
      )
    } catch (err) {
      console.error('Error batch importing proxies:', err)
      notifications.error('Batch import failed')
    } finally {
      importing = false
    }
  }

  async function handleVercelDeploy() {
    if (!vercelForm.vercelToken.trim()) return
    deploying = true
    try {
      const data = await api.deployVercelRelay({
        vercelToken: vercelForm.vercelToken.trim(),
        projectName: vercelForm.projectName.trim() || undefined,
      })
      await fetchProxyPools()
      closeVercelModal()
      notifications.success(`Deployed: ${data.deployUrl || data.proxyUrl || ''}`)
    } catch (err) {
      console.error('Error deploying Vercel relay:', err)
      notifications.error(err instanceof Error ? err.message : 'Deploy failed')
    } finally {
      deploying = false
    }
  }

  async function handleCloudflareDeploy() {
    if (!cloudflareForm.accountId.trim() || !cloudflareForm.apiToken.trim()) return
    deploying = true
    try {
      const data = await api.deployCloudflareRelay({
        accountId: cloudflareForm.accountId.trim(),
        apiToken: cloudflareForm.apiToken.trim(),
        projectName: cloudflareForm.projectName.trim() || undefined,
      })
      await fetchProxyPools()
      closeCloudflareModal()
      notifications.success(`Deployed: ${data.deployUrl || data.proxyUrl || ''}`)
    } catch (err) {
      console.error('Error deploying Cloudflare relay:', err)
      notifications.error(err instanceof Error ? err.message : 'Deploy failed')
    } finally {
      deploying = false
    }
  }

  async function handleDenoDeploy() {
    if (!denoForm.denoToken.trim() || !denoForm.orgDomain.trim()) return
    deploying = true
    try {
      const data = await api.deployDenoRelay({
        denoToken: denoForm.denoToken.trim(),
        orgDomain: denoForm.orgDomain.trim(),
        projectName: denoForm.projectName.trim() || undefined,
      })
      await fetchProxyPools()
      closeDenoModal()
      notifications.success(`Deployed: ${data.deployUrl || data.proxyUrl || ''}`)
    } catch (err) {
      console.error('Error deploying Deno relay:', err)
      notifications.error(err instanceof Error ? err.message : 'Deploy failed')
    } finally {
      deploying = false
    }
  }

  async function handleNetlifyDeploy() {
    if (!netlifyForm.netlifyToken.trim()) return
    deploying = true
    try {
      const data = await api.deployNetlifyRelay({
        netlifyToken: netlifyForm.netlifyToken.trim(),
        projectName: netlifyForm.projectName.trim() || undefined,
      })
      await fetchProxyPools()
      closeNetlifyModal()
      notifications.success(`Deployed: ${data.deployUrl || data.proxyUrl || ''}`)
    } catch (err) {
      console.error('Error deploying Netlify relay:', err)
      notifications.error(err instanceof Error ? err.message : 'Deploy failed')
    } finally {
      deploying = false
    }
  }
</script>

<!-- The one-pool form is shared by the Single tab and the edit dialog, so the
     fields live in one snippet rather than being written twice. -->
{#snippet singleFields()}
  <Input label={t('Name')} bind:value={formData.name} placeholder={t('Office Proxy')} />
  <Input label={t('Proxy URL')} bind:value={formData.proxyUrl} placeholder={t('http://127.0.0.1:7897')} />
  <Input
    label={t('No Proxy')}
    bind:value={formData.noProxy}
    placeholder={t('localhost,127.0.0.1,.internal')}
    hint={t('Comma-separated hosts/domains to bypass proxy')}
  />

  <div
    class="flex flex-col gap-3 rounded-lg border border-border/50 p-3 sm:flex-row sm:items-center sm:justify-between"
  >
    <div>
      <p class="font-medium text-sm">{t('Active')}</p>
      <p class="text-xs text-text-muted">{t('Inactive pools are ignored by runtime resolution.')}</p>
    </div>
    <Toggle
      checked={formData.isActive === true}
      onChange={() => (formData.isActive = !formData.isActive)}
      disabled={saving}
    />
  </div>

  <div
    class="flex flex-col gap-3 rounded-lg border border-border/50 p-3 sm:flex-row sm:items-center sm:justify-between"
  >
    <div>
      <p class="font-medium text-sm">{t('Strict Proxy')}</p>
      <p class="text-xs text-text-muted">{t('Fail request if proxy is unreachable instead of falling back to direct.')}</p>
    </div>
    <Toggle
      checked={formData.strictProxy === true}
      onChange={() => (formData.strictProxy = !formData.strictProxy)}
      disabled={saving}
    />
  </div>
{/snippet}

{#if loading}
  <div class="mx-auto flex w-full max-w-5xl flex-col gap-4 px-1 sm:gap-6 sm:px-0">
    <div class="h-20 rounded-[14px] bg-surface border border-border-subtle animate-pulse"></div>
    <div class="h-64 rounded-[14px] bg-surface border border-border-subtle animate-pulse"></div>
  </div>
{:else}
  <div class="mx-auto flex w-full max-w-5xl flex-col gap-4 px-1 sm:gap-6 sm:px-0">
    {#if loadError}
      <div
        class="flex flex-wrap items-center gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-500"
      >
        <span>{t("Failed to load proxy pools —")} {loadError}</span>
        <button
          type="button"
          onclick={() => {
            loading = true
            void fetchProxyPools()
          }}
          class="rounded-md border border-amber-500/40 px-2 py-0.5 font-semibold transition-colors hover:bg-amber-500/20 cursor-pointer"
          >{t('Retry')}</button
        >
      </div>
    {/if}
    <div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div class="min-w-0">
        <h1 class="text-xl font-semibold sm:text-2xl">{t('Proxy Pools')}</h1>
      </div>

      <!-- Test All, Batch Import and Add Proxy Pool moved into one menu: the
           header held four controls and wrapped on a phone (issue #261). The
           relay deployer keeps its own trigger — it is a separate task with
           its own submenu, not one more verb in this list. -->
      <div class="flex flex-wrap items-center gap-2">

        <div class="relative" bind:this={relayMenuRef}>
          <Button
            size="sm"
            variant="secondary"
            onclick={() => (showRelayMenu = !showRelayMenu)}
          >
            <span class="material-symbols-outlined text-[18px]">rocket_launch</span>{t('Deploy Relay')}<span class="material-symbols-outlined ml-1 text-[18px]">
              {showRelayMenu ? 'expand_less' : 'expand_more'}
            </span>
          </Button>

          {#if showRelayMenu}
            <div
              class="absolute left-0 top-full z-50 mt-1 w-48 rounded-xl border border-black/10 bg-white p-1 shadow-xl dark:border-white/10 dark:bg-zinc-900 sm:left-auto sm:right-0"
            >
              <button
                type="button"
                onclick={() => {
                  openCloudflareModal()
                  showRelayMenu = false
                }}
                class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-text-main transition-colors hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
              >
                <span class="material-symbols-outlined text-[20px] text-orange-500">cloud</span>{t('Cloudflare Relay')}</button>
              <button
                type="button"
                onclick={() => {
                  openVercelModal()
                  showRelayMenu = false
                }}
                class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-text-main transition-colors hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
              >
                <span class="material-symbols-outlined text-[20px] text-blue-500">cloud_upload</span>{t('Vercel Relay')}</button>
              <button
                type="button"
                onclick={() => {
                  openDenoModal()
                  showRelayMenu = false
                }}
                class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-text-main transition-colors hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
              >
                <span class="material-symbols-outlined text-[20px] text-green-500">terminal</span>{t('Deno Relay')}</button>
              <button
                type="button"
                onclick={() => {
                  openNetlifyModal()
                  showRelayMenu = false
                }}
                class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-text-main transition-colors hover:bg-black/5 dark:hover:bg-white/5 cursor-pointer"
              >
                <span class="material-symbols-outlined text-[20px] text-teal-500">deployed_code</span>{t('Netlify Relay')}</button>
            </div>
          {/if}
        </div>

        <Menu label={t('Proxy pool actions')} triggerIcon="menu" minWidth="15rem">
          <MenuItem
            label={healthChecking
              ? `Testing ${healthProgress.current}/${healthProgress.total}`
              : 'Test All'}
            icon={healthChecking ? 'progress_activity' : 'speed'}
            disabled={healthChecking || proxyPools.length === 0}
            onSelect={() => handleHealthCheck(true)}
          />

          <div class="my-1 border-t border-border-subtle" role="separator"></div>

          <MenuItem label={t('Add Proxy Pool')} icon="add" onSelect={() => openCreateModal('single')} />
          <MenuItem label={t('Batch Import')} icon="upload" onSelect={() => openCreateModal('bulk')} />
        </Menu>
      </div>
    </div>

    <Card>
      <!-- Filter & Sort Controls & Quick Cleanup -->
      <div class="mb-4 flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
        <div class="flex items-center gap-1.5">
          <span class="text-xs text-text-muted shrink-0">{t('Filter:')}</span>
          <CountedSelect
            value={statusFilter}
            options={statusOptions}
            ariaLabel="Filter proxy pools by status"
            onChange={(next) => (statusFilter = next as PoolStatusFilter)}
          />
        </div>

        <!-- Sort & Quick Cleanup -->
        <div class="flex items-center gap-2 flex-wrap">
          <div class="flex items-center gap-1.5">
            <span class="text-xs text-text-muted shrink-0">{t('Sort:')}</span>
            <select
              bind:value={sortOption}
              class="h-8 rounded-lg border border-border-subtle bg-surface-2 px-2 text-xs text-text-main outline-none transition-colors hover:bg-surface-3 cursor-pointer"
              aria-label={t('Sort proxy pools')}
            >
              <option value="default">{t('Default')}</option>
              <option value="fastest">{t('Fastest (Latency asc)')}</option>
              <option value="recently_tested">{t('Recently Tested')}</option>
              <option value="name">{t('Name (A-Z)')}</option>
            </select>
          </div>

          <Button
            size="sm"
            variant="secondary"
            onclick={handleDisableFailed}
            disabled={failedCount === 0 || bulkBusy || healthChecking}
          >
            <span class="material-symbols-outlined text-[16px]">pause_circle</span>{t('Disable Failed')}</Button>

          <Button
            size="sm"
            variant="danger"
            onclick={handleDeleteFailed}
            disabled={failedCount === 0 || bulkBusy || healthChecking}
          >
            <span class="material-symbols-outlined text-[16px]">delete_sweep</span>{t('Delete Failed')}</Button>
        </div>
      </div>

      <div class="mb-4 flex flex-wrap items-center justify-between gap-2 border-b border-black/[0.06] pb-3 dark:border-white/[0.06]">
        {#if displayedPools.length > 0}
          <label class="flex items-center gap-1.5 text-xs text-text-muted cursor-pointer">
            <input
              type="checkbox"
              checked={allSelected}
              onchange={toggleSelectAll}
              class="size-4 rounded border-black/20 dark:border-white/20 cursor-pointer"
            />
            {allSelected ? 'Unselect all' : 'Select all'}
          </label>
        {:else}
          <div></div>
        {/if}
        <div class="flex items-center gap-2">
          <Badge>{t("Total:")} {proxyPools.length}</Badge>
          <Badge variant="success">{t("Active:")} {activeCount}</Badge>
          {#if failedCount > 0}
            <Badge variant="error">{t("Failed:")} {failedCount}</Badge>
          {/if}
        </div>
      </div>

      {#if selectedIds.length > 0 || healthChecking}
        <div
          class="mb-4 flex flex-wrap items-center gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2"
        >
          <span class="material-symbols-outlined text-[18px] text-primary">checklist</span>
          <span class="text-xs font-medium text-primary">
            {selectedIds.length > 0 ? `${selectedIds.length} selected` : 'All pools'}
          </span>
          <div class="ml-auto flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              onclick={() => handleHealthCheck(false)}
              disabled={healthChecking || bulkBusy || proxyPools.length === 0}
            >
              <span
                class="material-symbols-outlined text-[18px]"
                style={healthChecking ? 'animation: spin 1s linear infinite' : undefined}
              >
                {healthChecking ? 'progress_activity' : 'health_and_safety'}
              </span>
              {healthChecking
                ? `Checking ${healthProgress.current}/${healthProgress.total}`
                : 'Health Check'}
            </Button>
            {#if selectedIds.length > 0}
              <Button
                size="sm"
                variant="secondary"
                onclick={() => bulkSetActive(true)}
                disabled={bulkBusy || healthChecking}
              >
                <span class="material-symbols-outlined text-[18px]">toggle_on</span>{t('Activate')}</Button>
              <Button
                size="sm"
                variant="secondary"
                onclick={() => bulkSetActive(false)}
                disabled={bulkBusy || healthChecking}
              >
                <span class="material-symbols-outlined text-[18px]">toggle_off</span>{t('Deactivate')}</Button>
              <Button
                size="sm"
                variant="danger"
                onclick={bulkDelete}
                disabled={bulkBusy || healthChecking}
              >
                <span class="material-symbols-outlined text-[18px]">delete</span>{t('Delete')}</Button>
              <Button size="sm" variant="ghost" onclick={clearSelection} disabled={bulkBusy || healthChecking}>{t('Clear')}</Button>
            {/if}
          </div>
        </div>
      {/if}

      {#if proxyPools.length === 0 && !loadError}
        <div class="text-center py-10">
          <p class="text-text-main font-medium mb-1">{t('No proxy pool entries yet')}</p>
          <p class="text-sm text-text-muted mb-4">{t('Create a proxy pool entry, then assign it to connections.')}</p>
          <Button onclick={() => openCreateModal('single')}>
            <span class="material-symbols-outlined text-[18px]">add</span>{t('Add Proxy Pool')}</Button>
        </div>
      {:else if displayedPools.length === 0 && proxyPools.length > 0}
        <div class="text-center py-10">
          <p class="text-text-main font-medium mb-1">{t('No proxy pools match current filter')}</p>
          <p class="text-sm text-text-muted mb-4">{t('Try selecting a different filter option or reset filters.')}</p>
          <Button variant="secondary" onclick={() => (statusFilter = 'all')}>{t('Reset Filter')}</Button>
        </div>
      {:else}
        <div class="flex flex-col divide-y divide-black/[0.04] dark:divide-white/[0.05]">
          {#each displayedPools as pool (pool.id)}
            {@const latencyBadge = hasMeasuredLatency(pool) ? getLatencyBadge(pool.latency) : null}
            <div class="flex flex-col gap-3 py-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="flex items-start gap-3 min-w-0 flex-1">
                <input
                  type="checkbox"
                  checked={selectedIds.includes(pool.id)}
                  onchange={() => toggleSelect(pool.id)}
                  class="mt-1 size-4 shrink-0 rounded border-black/20 dark:border-white/20 cursor-pointer"
                />
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-2 flex-wrap">
                    <p class="min-w-0 max-w-full truncate text-sm font-medium sm:max-w-[18rem]">
                      {pool.name}
                    </p>
                    <Badge variant={getStatusVariant(pool.testStatus)} size="sm" dot>
                      {pool.testStatus || 'unknown'}
                    </Badge>
                    {#if latencyBadge}
                      <Badge variant={latencyBadge.variant} size="sm">
                        {latencyBadge.text}
                      </Badge>
                    {/if}
                    <Badge variant={pool.isActive ? 'success' : 'default'} size="sm">
                      {pool.isActive ? 'active' : 'inactive'}
                    </Badge>
                    {#if pool.type === 'vercel'}
                      <Badge size="sm">{t('vercel relay')}</Badge>
                    {/if}
                    {#if pool.type === 'cloudflare'}
                      <Badge size="sm">{t('cloudflare relay')}</Badge>
                    {/if}
                    {#if pool.type === 'deno'}
                      <Badge size="sm">{t('deno relay')}</Badge>
                    {/if}
                    {#if pool.type === 'netlify'}
                      <Badge size="sm">{t('netlify relay')}</Badge>
                    {/if}
                    <Badge size="sm">
                      {pool.boundConnectionCount || 0} {t("bound")}
                    </Badge>
                  </div>
                  <p class="text-xs text-text-muted truncate mt-1">{pool.proxyUrl}</p>
                  {#if pool.noProxy}
                    <p class="text-xs text-text-muted truncate">{t("No proxy:")} {pool.noProxy}</p>
                  {/if}
                  <p class="text-[11px] text-text-muted mt-1">
                    {t("Last tested:")} {formatDateTime(pool.lastTestedAt)}
                    {pool.lastError ? ` · ${pool.lastError}` : ''}
                  </p>
                </div>
              </div>

              <div class="flex items-center justify-end gap-1">
                <Toggle
                  size="sm"
                  checked={pool.isActive === true}
                  onChange={() => handleToggleActive(pool)}
                  title={pool.isActive ? 'Disable' : 'Enable'}
                />
                <button
                  type="button"
                  onclick={() => {
                    harvestPoolId = harvestPoolId === pool.id ? null : pool.id
                    harvestText = ''
                  }}
                  class="p-2 rounded hover:bg-black/5 dark:hover:bg-white/5 text-text-muted hover:text-primary cursor-pointer"
                  title={t('Harvest proxies (bulk add + probe)')}
                  aria-label={t('Harvest proxies')}
                >
                  <span class="material-symbols-outlined text-[18px]">download</span>
                </button>
                <button
                  type="button"
                  onclick={() => handleTest(pool.id)}
                  class="p-2 rounded hover:bg-black/5 dark:hover:bg-white/5 text-text-muted hover:text-primary cursor-pointer disabled:opacity-50"
                  title={t('Test proxy')}
                  disabled={testingId === pool.id}
                >
                  <span
                    class="material-symbols-outlined text-[18px]"
                    style={testingId === pool.id ? 'animation: spin 1s linear infinite' : undefined}
                  >
                    {testingId === pool.id ? 'progress_activity' : 'science'}
                  </span>
                </button>
                <button
                  type="button"
                  onclick={() => openEditModal(pool)}
                  class="p-2 rounded hover:bg-black/5 dark:hover:bg-white/5 text-text-muted hover:text-primary cursor-pointer"
                  title={t('Edit')}
                >
                  <span class="material-symbols-outlined text-[18px]">edit</span>
                </button>
                <button
                  type="button"
                  onclick={() => handleDelete(pool)}
                  class="p-2 rounded hover:bg-red-500/10 text-red-500 cursor-pointer"
                  title={t('Delete')}
                >
                  <span class="material-symbols-outlined text-[18px]">delete</span>
                </button>
              </div>
              {#if harvestPoolId === pool.id}
                <div class="mt-3 rounded-lg border border-border bg-surface-2 p-3 space-y-2">
                  <label class="text-xs font-medium text-text-main" for="harvest-{pool.id}">{t('Harvest — paste proxy URLs, one per line; the pool probes them and keeps the alive ones')}</label>
                  <textarea
                    id="harvest-{pool.id}"
                    bind:value={harvestText}
                    rows={4}
                    class="w-full rounded-lg border border-border bg-surface px-2.5 py-2 text-xs font-code text-text-main focus:outline-none focus:border-brand-500"
                    placeholder="http://user:pass@host:port
http://host:port
..."
                  ></textarea>
                  <div class="flex items-center gap-2">
                    <button
                      type="button"
                      onclick={() => handleHarvest(pool.id)}
                      disabled={harvestBusy}
                      class="rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-50 transition-colors"
                    >
                      {harvestBusy ? 'Probing…' : 'Ingest & probe'}
                    </button>
                    <button
                      type="button"
                      onclick={() => (harvestPoolId = null)}
                      class="rounded-lg px-2.5 py-1.5 text-xs text-text-muted hover:text-text-main transition-colors"
                    >{t('Cancel')}</button>
                  </div>
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </Card>

    <Modal isOpen={showVercelModal} title={t('Deploy Vercel Relay')} onClose={closeVercelModal}>
      <div class="flex flex-col gap-4">
        <div class="rounded-lg bg-blue-500/5 border border-blue-500/10 p-3 flex flex-col gap-1.5">
          <p class="text-sm text-text-main font-medium">{t('What is Vercel Relay?')}</p>
          <p class="text-xs text-text-muted">{t('Deploys an edge relay function to Vercel. All AI provider requests will be forwarded through Vercel\'s edge network, masking your real IP from providers.')}</p>
          <ul class="text-xs text-text-muted list-disc pl-4 space-y-0.5">
            <li>{t('Your IP is replaced by Vercel\'s dynamic edge IPs (hundreds of IPs across 20+ global regions)')}</li>
            <li>{t('Vercel serves millions of apps — providers can\'t block Vercel IPs without affecting legitimate traffic')}</li>
            <li>{t('Free tier: 100GB bandwidth/month, 500K edge invocations')}</li>
            <li>{t('Deploy multiple relays on different accounts for more IP diversity')}</li>
          </ul>
        </div>
        <div>
          <Input
            label={t('Vercel API Token')}
            type="password"
            bind:value={vercelForm.vercelToken}
            placeholder={t('your-vercel-api-token')}
          />
          <p class="text-xs text-text-muted mt-1">{t('Token is used once for deployment and not stored.')}<a
              href="https://vercel.com/account/tokens"
              target="_blank"
              rel="noopener noreferrer"
              class="text-primary hover:underline"
            >{t('Get token →')}</a>
          </p>
        </div>
        <Input
          label={t('Project Name')}
          bind:value={vercelForm.projectName}
          placeholder={t('my-relay')}
          hint={t('Unique name for your Vercel project. Leave empty for auto-generated name.')}
        />
        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Button
            fullWidth
            onclick={handleVercelDeploy}
            disabled={!vercelForm.vercelToken.trim() || deploying}
          >
            {deploying ? 'Deploying... (may take ~1 min)' : 'Deploy'}
          </Button>
          <Button fullWidth variant="ghost" onclick={closeVercelModal} disabled={deploying}>{t('Cancel')}</Button>
        </div>
      </div>
    </Modal>

    <Modal
      isOpen={showCloudflareModal}
      title={t('Deploy Cloudflare Relay')}
      onClose={closeCloudflareModal}
    >
      <div class="flex flex-col gap-4">
        <div class="rounded-lg bg-orange-500/5 border border-orange-500/10 p-3 flex flex-col gap-1.5">
          <p class="text-sm text-text-main font-medium">{t('What is Cloudflare Relay?')}</p>
          <p class="text-xs text-text-muted">{t('Deploys a Cloudflare Worker as a proxy relay. All AI provider requests will be forwarded through Cloudflare\'s global edge network.')}</p>
          <ul class="text-xs text-text-muted list-disc pl-4 space-y-0.5">
            <li>{t('High performance global routing and IP masking via Cloudflare Workers')}</li>
            <li>{t('Free tier: 100,000 requests per day')}</li>
            <li>{t('Requires Cloudflare Account ID and a Workers API Token (Edit Workers permission)')}</li>
          </ul>
          <div class="mt-2 pt-2 border-t border-orange-500/10 text-xs text-text-muted">
            <p class="font-medium text-text-main mb-1">{t('How to generate your API Token:')}</p>
            <ol class="list-decimal pl-4 space-y-0.5">
              <li>{t('Go to')} <b>{t('My Profile')}</b> → <b>{t('API Tokens')}</b> → <b>{t('Create Token')}</b></li>
              <li>{t('Scroll down to')} <b>{t('Custom Token')}</b> {t('and click')} <b>{t('Get started')}</b></li>
              <li>{t('Under')} <b>{t('Permissions')}</b>{t(': Account | Workers Scripts | Edit')}</li>
              <li>{t('Under')}<b>{t('Account Resources')}</b>{t(': Include | Account |')} <i>{t('Your Account Name')}</i>
              </li>
              <li>{t('Click')} <b>{t('Continue to summary')}</b> → <b>{t('Create Token')}</b></li>
            </ol>
          </div>
        </div>
        <Input
          label={t('Account ID')}
          bind:value={cloudflareForm.accountId}
          placeholder={t('your-cloudflare-account-id')}
          hint={t('Found on the right side of the Cloudflare dashboard overview page.')}
        />
        <div>
          <Input
            label={t('API Token')}
            type="password"
            bind:value={cloudflareForm.apiToken}
            placeholder={t('your-cloudflare-api-token')}
          />
          <p class="text-xs text-text-muted mt-1">{t('Requires "Workers Scripts: Edit" permission.')}<a
              href="https://dash.cloudflare.com/profile/api-tokens"
              target="_blank"
              rel="noopener noreferrer"
              class="text-primary hover:underline"
            >{t('Get token →')}</a>
          </p>
        </div>
        <Input
          label={t('Worker Name')}
          bind:value={cloudflareForm.projectName}
          placeholder={t('my-relay')}
          hint={t('Unique name for your Cloudflare Worker. Leave empty for auto-generated name.')}
        />
        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Button
            fullWidth
            onclick={handleCloudflareDeploy}
            disabled={!cloudflareForm.accountId.trim() ||
              !cloudflareForm.apiToken.trim() ||
              deploying}
          >
            {deploying ? 'Deploying...' : 'Deploy Worker'}
          </Button>
          <Button fullWidth variant="ghost" onclick={closeCloudflareModal} disabled={deploying}>{t('Cancel')}</Button>
        </div>
      </div>
    </Modal>

    <Modal isOpen={showDenoModal} title={t('Deploy Deno Relay')} onClose={closeDenoModal}>
      <div class="flex flex-col gap-4">
        <div
          class="rounded-lg bg-black/5 dark:bg-white/5 border border-black/10 dark:border-white/10 p-3 flex flex-col gap-1.5"
        >
          <p class="text-sm text-text-main font-medium">{t('What is Deno Relay?')}</p>
          <p class="text-xs text-text-muted">{t('Deploys a relay worker to Deno Deploy\'s global edge network. All AI provider requests are forwarded through Deno\'s edge, masking your real IP.')}</p>
          <ul class="text-xs text-text-muted list-disc pl-4 space-y-0.5">
            <li>{t('Deno Deploy v2 runs on a high-performance global edge network')}</li>
            <li>{t("Free tier: 1M requests & 100GiB outbound traffic per month")}</li>
            <li>{t('No per-request CPU time limits (unlike Vercel/Cloudflare)')}</li>
            <li>{t("Support up to 20 active apps & 50 custom domains")}</li>
            <li>{t('Deploy multiple relays for maximum IP diversity')}</li>
          </ul>
          <div
            class="mt-2 pt-2 border-t border-black/10 dark:border-white/10 text-xs text-text-muted"
          >
            <p class="font-medium text-text-main mb-1">{t('How to generate API token:')}</p>
            <ol class="list-decimal pl-4 space-y-0.5">
              <li>{t('Go to')} <b>{t('console.deno.com')}</b></li>
              <li>{t('Select your')} <b>{t('Organization')}</b> → <b>{t('Settings')}</b> → <b>{t('Organization Tokens')}</b></li>
              <li>{t('Create a')} <b>{t('Organization Token')}</b> {t('(prefix')} <b>ddo_</b>)</li>
            </ol>
          </div>
        </div>
        <div>
          <Input
            label={t('Deno Deploy API Token')}
            type="password"
            bind:value={denoForm.denoToken}
            placeholder=ddo_xxxxxxxxxxxxxxxx
          />
          <p class="text-xs text-text-muted mt-1">{t('Token is used once for deployment, not stored. Found in Organization Settings.')}</p>
        </div>
        <Input
          label={t('Organization Domain')}
          bind:value={denoForm.orgDomain}
          placeholder={t('your-org.deno.net')}
          hint={t("Organization's default domain. Your relay URL will be in the format: https://my-relay.your-org.deno.net")}
        />
        <Input
          label={t('App Name')}
          bind:value={denoForm.projectName}
          placeholder={t('deno-relay')}
          hint={t('Unique app name. Leave empty for auto-generated name.')}
        />
        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Button
            fullWidth
            onclick={handleDenoDeploy}
            disabled={!denoForm.denoToken.trim() || !denoForm.orgDomain.trim() || deploying}
          >
            {deploying ? 'Deploying...' : 'Deploy Relay'}
          </Button>
          <Button fullWidth variant="ghost" onclick={closeDenoModal} disabled={deploying}>{t('Cancel')}</Button>
        </div>
      </div>
    </Modal>

    <Modal
      isOpen={showNetlifyModal}
      title={t('Deploy Netlify Relay')}
      onClose={closeNetlifyModal}
    >
      <div class="flex flex-col gap-4">
        <div
          class="rounded-lg bg-black/5 dark:bg-white/5 border border-black/10 dark:border-white/10 p-3 flex flex-col gap-1.5"
        >
          <p class="text-sm text-text-main font-medium">{t('What is Netlify Relay?')}</p>
          <p class="text-xs text-text-muted">{t('Deploys a serverless relay function to Netlify\'s global edge network. All AI provider requests are forwarded through Netlify\'s edge, masking your real IP.')}</p>
          <ul class="text-xs text-text-muted list-disc pl-4 space-y-0.5">
            <li>{t('Runs on Netlify Functions with a streaming response and a 30-second execution limit')}</li>
            <li>{t('Free tier: 125,000 function invocations and 100GB bandwidth per month')}</li>
            <li>{t('Relay URL format: https://your-site.netlify.app/.netlify/functions/relay')}</li>
            <li>{t('Deploy multiple relays on different accounts for more IP diversity')}</li>
          </ul>
          <div
            class="mt-2 pt-2 border-t border-black/10 dark:border-white/10 text-xs text-text-muted"
          >
            <p class="font-medium text-text-main mb-1">{t('How to generate API token:')}</p>
            <ol class="list-decimal pl-4 space-y-0.5">
              <li>{t('Go to')} <b>{t('User Settings')}</b> → <b>{t('Applications')}</b> → <b>{t('Personal access tokens')}</b></li>
              <li>{t('Select')} <b>{t('New access token')}</b> {t('and generate a token')}</li>
              <li>{t('Copy the token — you won\'t see it again after leaving the page')}</li>
            </ol>
          </div>
        </div>
        <div>
          <Input
            label={t('Netlify API Token')}
            type="password"
            bind:value={netlifyForm.netlifyToken}
            placeholder=nfp_xxxxxxxxxxxxxxxx
          />
          <p class="text-xs text-text-muted mt-1">{t('Token is used once for deployment, not stored.')}</p>
        </div>
        <Input
          label={t('Site Name')}
          bind:value={netlifyForm.projectName}
          placeholder={t('netlify-relay')}
          hint={t('Unique site name (lowercase letters, numbers, hyphens). Your relay URL will be https://site-name.netlify.app/.netlify/functions/relay')}
        />
        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Button
            fullWidth
            onclick={handleNetlifyDeploy}
            disabled={!netlifyForm.netlifyToken.trim() || deploying}
          >
            {deploying ? 'Deploying...' : 'Deploy Relay'}
          </Button>
          <Button fullWidth variant="ghost" onclick={closeNetlifyModal} disabled={deploying}>{t('Cancel')}</Button>
        </div>
      </div>
    </Modal>

    <Modal
      isOpen={showFormModal}
      title={editingPool ? 'Edit Proxy Pool' : 'Add Proxy Pools'}
      onClose={closeFormModal}
    >
      <div class="flex flex-col gap-4">
        {#if editingPool}
          {@render singleFields()}
          <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <Button
              fullWidth
              onclick={handleSave}
              disabled={!formData.name.trim() || !formData.proxyUrl.trim() || saving}
            >
              {saving ? 'Saving...' : 'Save'}
            </Button>
            <Button fullWidth variant="ghost" onclick={closeFormModal} disabled={saving}>{t('Cancel')}</Button>
          </div>
        {:else}
          <!-- Adding one pool by hand and adding a pasted list were two modals
               behind two buttons (issue #224). They are one task, so they are
               one dialog with two tabs: the Batch Import button opens this same
               dialog on the Bulk Add tab rather than a second window. -->
          <div class="flex gap-1 rounded-lg border border-border/50 bg-surface-2 p-1">
            {#each [{ value: 'single', label: 'Single' }, { value: 'bulk', label: 'Bulk Add' }] as tab (tab.value)}
              <button
                type="button"
                role="tab"
                aria-selected={formTab === tab.value}
                onclick={() => (formTab = tab.value as 'single' | 'bulk')}
                class="flex-1 rounded-md px-3 py-1.5 text-xs font-medium transition-colors {formTab ===
                tab.value
                  ? 'bg-brand-500 text-white shadow-sm'
                  : 'text-text-muted hover:text-text-main'}"
              >
                {tab.label}
              </button>
            {/each}
          </div>

          {#if formTab === 'single'}
            {@render singleFields()}
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Button
                fullWidth
                onclick={handleSave}
                disabled={!formData.name.trim() || !formData.proxyUrl.trim() || saving}
              >
                {saving ? 'Saving...' : 'Save'}
              </Button>
              <Button fullWidth variant="ghost" onclick={closeFormModal} disabled={saving}>{t('Cancel')}</Button>
            </div>
          {:else}
            <div>
              <label for="bulk-proxies" class="text-sm font-medium text-text-main mb-1 block">{t('Paste Proxy List (One per line)')}</label>
              <textarea
                id="bulk-proxies"
                bind:value={batchImportText}
                placeholder={'http://user:pass@127.0.0.1:7897\n127.0.0.1:7897:user:pass'}
                class="w-full min-h-[180px] py-2 px-3 text-sm text-text-main bg-surface-2 border border-transparent rounded-[10px] focus:ring-1 focus:ring-primary/30 focus:border-primary/50 focus:outline-none transition-all font-mono"
              ></textarea>
              <p class="text-xs text-text-muted mt-1">{t('Supported formats: protocol://user:pass@host:port, host:port:user:pass')}</p>
            </div>

            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <Button fullWidth onclick={handleBatchImport} disabled={!batchImportText.trim() || importing}>
                {importing ? 'Importing...' : 'Import'}
              </Button>
              <Button fullWidth variant="ghost" onclick={closeFormModal} disabled={importing}>{t('Cancel')}</Button>
            </div>
          {/if}
        {/if}
      </div>
    </Modal>

    <Modal
      isOpen={!!confirmState}
      title={confirmState?.title || 'Confirm'}
      size="sm"
      onClose={() => (confirmState = null)}
    >
      {#snippet footer()}
        <Button variant="ghost" onclick={() => (confirmState = null)}>{t('Cancel')}</Button>
        <Button variant="danger" onclick={() => confirmState?.onConfirm()}>
          {confirmState?.confirmText || 'Confirm'}
        </Button>
      {/snippet}
      <p class="text-text-muted whitespace-pre-wrap">{confirmState?.message}</p>
    </Modal>

    <Modal
      isOpen={boundFailedPools.length > 0}
      title={t('Failed proxies still in use')}
      size="lg"
      onClose={() => (boundFailedPools = [])}
    >
      {#snippet footer()}
        <Button variant="ghost" onclick={() => (boundFailedPools = [])}>{t('Close')}</Button>
      {/snippet}
      <p class="text-text-muted">
        {t('These failed proxy pools were kept because a connection or provider strategy still uses them. Unbind them first, then run Delete Failed again.')}
      </p>
      <ul class="mt-3 max-h-64 space-y-2 overflow-auto">
        {#each boundFailedPools as pool (pool.id)}
          <li class="rounded-lg border border-border p-2 text-xs">
            <p class="font-medium text-text-main">{pool.name}</p>
            <p class="break-all text-text-muted">{pool.proxyUrl}</p>
            <p class="text-text-muted">
              {describeUsedBy(pool.usedBy) || `${pool.boundConnectionCount || 0} binding(s)`}
            </p>
          </li>
        {/each}
      </ul>
    </Modal>
  </div>
{/if}
