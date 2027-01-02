<!-- 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id -->
<script lang="ts">
  import { untrack } from 'svelte'
  import { t, tCount } from '../../lib/i18n.svelte'
  import { api, type APIKey, type APIKeyPolicy, type Plan } from '../../api/client'
  import { Loader2, Save, X } from 'lucide-svelte'
  import { isNavEntryHidden } from '../../lib/navVisibility.svelte'

  interface Props {
    apiKey: APIKey
    onClose: () => void
    onSaved: () => void
  }

  let { apiKey, onClose, onSaved }: Props = $props()

  // 0 means unlimited everywhere, so the initial value of an unset column is
  // 0 rather than blank: the operator sees "no limit" without guessing.
  let rpm = $state(untrack(() => apiKey.rateLimitRpm ?? 0))
  let tpm = $state(untrack(() => apiKey.rateLimitTpm ?? 0))
  let concurrency = $state(untrack(() => apiKey.rateLimitConcurrency ?? 0))
  // The lifetime budget and the concurrency wait are the two governance columns
  // the modal gained alongside the per-window rates. Both read 0 as "unset":
  // no quota, and the server's default queue timeout.
  let tokenQuota = $state(untrack(() => apiKey.tokenQuota ?? 0))
  let queueTimeoutMs = $state(untrack(() => apiKey.queueTimeoutMs ?? 0))

  // serenhope per-key governance (port(serenhope)). The same "0 means
  // unlimited" convention; the whitelist renders as chips and is stored as a
  // JSON array string, the permissions field is a JSON object the operator
  // edits as text.
  let dailyCostLimit = $state(untrack(() => apiKey.dailyCostLimit ?? 0))
  let requestLimit = $state(untrack(() => apiKey.requestLimit ?? 0))
  let requestResetInterval = $state(untrack(() => apiKey.requestResetInterval ?? 0))
  let ipEntries = $state<string[]>(untrack(() => parseWhitelist(apiKey.ipWhitelist)))
  let ipDraft = $state('')
  let systemPrompt = $state(untrack(() => apiKey.systemPrompt ?? ''))
  let permissions = $state(untrack(() => prettyPermissions(apiKey.permissions)))

  // expiresAt is stored as RFC3339. The input is a plain datetime-local because
  // the browser needs a local time and the server needs UTC; convert at the edge
  // instead of asking the operator to type a timezone.
  let expiresLocal = $state(untrack(() => toLocalInput(apiKey.expiresAt)))
  let metadata = $state(untrack(() => apiKey.metadata ?? ''))
  // Renaming lives here rather than in the table's row menu: the issue asked
  // for one dialog per key that edits the name and shows the policy, so
  // splitting it across two dialogs would undo that.
  let name = $state(untrack(() => apiKey.name ?? ''))
  let models = $state<string[]>([])
  let modelDraft = $state('')
  let isLoadingModels = $state(false)
  let isSaving = $state(false)
  let error = $state<string | null>(null)
  // Whether the stored allowlist has been fetched. A key's allowlist is part of
  // the policy this modal edits, so it has to be present on open rather than
  // behind a button press.
  let hasLoadedModels = $state(false)
  // FASE 10.3 model visibility: the key's hide list, edited one pattern per
  // line (the same textarea pattern the system prompt uses). Like the
  // allowlist, the stored list is fetched on open: saving before it loaded
  // would write an empty draft and un-hide everything.
  let hiddenModelsText = $state('')
  let hasLoadedHidden = $state(false)
  // F-3 plan assignment. The plan is part of this same policy, so it is loaded
  // on open next to the allowlist rather than behind a second dialog.
  let planId = $state(untrack(() => apiKey.planId ?? ''))
  let plans = $state<Plan[]>([])
  let isLoadingPlans = $state(false)

  // The Plan field belongs to the Advanced usage feature: with the sidebar
  // entry hidden, the plans page is unreachable, so the field is not offered.
  let plansHidden = $derived(isNavEntryHidden('plans'))

  function toLocalInput(rfc3339?: string): string {
    if (!rfc3339) return ''
    const parsed = new Date(rfc3339)
    if (Number.isNaN(parsed.getTime())) return ''
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())}T${pad(parsed.getHours())}:${pad(parsed.getMinutes())}`
  }

  function toRFC3339(local: string): string {
    if (!local) return ''
    const parsed = new Date(local)
    if (Number.isNaN(parsed.getTime())) return ''
    return parsed.toISOString()
  }

  function nonNegative(value: number): number {
    return Number.isFinite(value) && value > 0 ? Math.floor(value) : 0
  }

  // The daily cost cap is USD, so it keeps its fraction instead of flooring.
  function nonNegativeNumber(value: number): number {
    return Number.isFinite(value) && value > 0 ? value : 0
  }

  // The whitelist may arrive as the JSON array the dashboard writes or as the
  // comma-separated shape a restore from upstream carries; both parse here.
  function parseWhitelist(raw?: string): string[] {
    const v = (raw ?? '').trim()
    if (!v) return []
    try {
      const parsed = JSON.parse(v)
      if (Array.isArray(parsed)) return parsed.filter((x) => typeof x === 'string' && x.trim() !== '')
    } catch {
      /* fall through to the comma shape */
    }
    return v.split(',').map((s) => s.trim()).filter(Boolean)
  }

  // Stored pretty so a saved object stays readable on reopen; an unparsable
  // stored value is shown as-is rather than silently discarded.
  function prettyPermissions(raw?: string): string {
    const v = (raw ?? '').trim()
    if (!v) return ''
    try {
      return JSON.stringify(JSON.parse(v), null, 2)
    } catch {
      return v
    }
  }

  function addIpEntry() {
    const value = ipDraft.trim()
    if (!value || ipEntries.includes(value)) return
    ipEntries = [...ipEntries, value]
    ipDraft = ''
  }

  async function loadModels() {
    isLoadingModels = true
    try {
      const res = await api.getApiKeyModels(apiKey.id)
      models = res.models ?? []
      // Only a fetch that actually returned may unblock the save. Marking it
      // on failure too would leave `models` empty while the save believed the
      // list was authoritative — and "Save Policy" would then write that empty
      // list, deleting a real allowlist. A failed load must block the write and
      // say so, not silently replace a restriction with "allow everything".
      hasLoadedModels = true
      error = null
    } catch (err) {
      error = `Could not load the model allowlist: ${err instanceof Error ? err.message : String(err)}. Saving the policy will not change the allowlist — press Reload first.`
    } finally {
      isLoadingModels = false
    }
  }

  // FASE 10.3: the hide list is part of the same policy, so it loads on open
  // beside the allowlist. A failed read blocks the save like the allowlist's
  // does — writing the empty draft would un-hide a hidden model.
  async function loadHiddenModels() {
    try {
      const res = await api.getApiKeyHiddenModels(apiKey.id)
      hiddenModelsText = (res.patterns ?? []).join('\n')
      hasLoadedHidden = true
      error = null
    } catch (err) {
      error = `Could not load the hidden models list: ${err instanceof Error ? err.message : String(err)}. Saving the policy will not change it — press Reload first.`
    }
  }

  /** One pattern per line, trimmed; blank lines dropped. */
  function parseHiddenPatternsText(text: string): string[] {
    return text
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean)
  }

  // An existing allowlist is part of the policy this modal edits, exactly like
  // the rate limits, so it has to be fetched on open. The list used to start
  // empty and only filled after "Load" was pressed, so the modal claimed "every
  // model is allowed" for a key that was in fact restricted — and the empty
  // draft that resulted then overwrote the stored list on the next save.
  // Plans are the templates this key can inherit from. They are read once on
  // open: a failed read leaves the select empty but does NOT block the save,
  // because the plan is only written when the operator picks one — an omitted
  // planId leaves the stored assignment alone.
  $effect(() => {
    if (!hasLoadedModels) loadModels()
    if (!hasLoadedHidden) void loadHiddenModels()
    if (!plansHidden) void loadPlans()
  })

  async function loadPlans() {
    isLoadingPlans = true
    try {
      const res = await api.getPlans()
      plans = res.plans ?? []
    } catch {
      plans = []
    } finally {
      isLoadingPlans = false
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault()
    error = null
    const metadataValue = metadata.trim()
    if (metadataValue) {
      try {
        const parsed = JSON.parse(metadataValue)
        if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
          error = 'Metadata must be a JSON object, e.g. {"customerId":"acme"}'
          return
        }
      } catch {
        error = 'Metadata is not valid JSON'
        return
      }
    }

    // The allowlist may only be written once it has actually been read back.
    // That covers both an in-flight fetch (nothing loaded yet) and a failed one
    // (the list is empty because we never got it, not because the key is
    // unrestricted). In either case writing `models` would replace a real
    // restriction with an empty list, so the save is refused and the operator is
    // told to retry rather than being shown a success that lost data.
    if (!hasLoadedModels) {
      error = isLoadingModels
        ? 'Still loading the model allowlist — try Save again in a moment.'
        : t('The model allowlist could not be read, so saving now could erase it. Press Reload, then Save.')
      return
    }

    // The hide list has the same guard: an unread list must not be replaced by
    // the empty draft.
    if (!hasLoadedHidden) {
      error = 'The hidden models list could not be read, so saving now could erase it. Reload, then Save.'
      return
    }

    // serenhope per-key governance. The permissions field is validated as a
    // JSON object here so a typo is refused before the server does it, and an
    // empty value is a deliberate "every family allowed".
    let permissionsValue = permissions.trim()
    if (permissionsValue) {
      try {
        const parsed = JSON.parse(permissionsValue)
        if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
          error = 'Permissions must be a JSON object, e.g. {"endpoints":["chat"]}'
          return
        }
      } catch {
        error = 'Permissions is not valid JSON'
        return
      }
    }

    try {
      isSaving = true
      const policy: APIKeyPolicy = {
        rateLimitRpm: nonNegative(rpm),
        rateLimitTpm: nonNegative(tpm),
        rateLimitConcurrency: nonNegative(concurrency),
        tokenQuota: nonNegative(tokenQuota),
        queueTimeoutMs: nonNegative(queueTimeoutMs),
        expiresAt: toRFC3339(expiresLocal),
        metadata: metadataValue,
        name: name.trim(),
        // The plan is written only when one is selected: an empty string is a
        // deliberate detach, and the server refuses an id that does not exist
        // rather than storing a dangling one.
        planId,
        // serenhope per-key governance (port(serenhope)).
        dailyCostLimit: nonNegativeNumber(dailyCostLimit),
        requestLimit: nonNegative(requestLimit),
        requestResetInterval: nonNegative(requestResetInterval),
        ipWhitelist: ipEntries.length ? JSON.stringify(ipEntries) : '',
        systemPrompt,
        permissions: permissionsValue,
      }
      await api.updateApiKeyPolicy(apiKey.id, policy)
      // The allowlist is part of the same policy the operator pressed Save for.
      // Leaving it out meant a pattern added in this dialog was accepted with a
      // 200 and then never stored, and — because the list started empty — the
      // very next save also wiped whatever was already configured.
      await api.setApiKeyModels(apiKey.id, models)
      // The hide list rides the same save.
      await api.setApiKeyHiddenModels(apiKey.id, parseHiddenPatternsText(hiddenModelsText))
      onSaved()
      onClose()
    } catch (err) {
      error = err instanceof Error ? err.message : String(err)
    } finally {
      isSaving = false
    }
  }

  function addModel() {
    const value = modelDraft.trim()
    if (!value || models.includes(value)) return
    models = [...models, value]
    modelDraft = ''
  }

  // Escape closes the dialog, matching every other modal in this dashboard.
  function onKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') onClose()
  }
</script>

<svelte:window onkeydown={onKeydown} />

<div class="fixed inset-0 z-50 flex items-center justify-center bg-black/80 backdrop-blur-md p-4">
  <div class="w-full max-w-2xl max-h-[90vh] overflow-y-auto rounded-2xl bg-surface-2 border border-border shadow-2xl">
    <div class="sticky top-0 bg-surface-2 border-b border-border px-6 py-4 flex items-center justify-between z-10">
      <div class="min-w-0">
        <h2 class="font-headline text-sm font-bold text-text-main truncate">
          {t("Policy —")} {apiKey.name || apiKey.keyDisplay || apiKey.key}
        </h2>
        <p class="font-code text-[10px] text-text-subtle truncate">{apiKey.id}</p>
      </div>
      <button
        type="button"
        onclick={onClose}
        aria-label={t('Close policy dialog')}
        class="p-1.5 rounded-lg text-text-subtle hover:text-text-main hover:bg-surface-3 transition cursor-pointer"
      >
        <X class="w-4 h-4" />
      </button>
    </div>

    <form onsubmit={save} class="px-6 py-5 space-y-6 font-body text-xs">

      <!-- Rename. The name is dashboard-only, and an empty value clears it so
           the row falls back to the masked token. -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('Name')}</h3>
          <p class="text-text-subtle mt-0.5">{t('Shown in this dashboard only. Clearing it falls back to the masked token.')}</p>
        </div>
        <input
          id="key-name"
          type="text"
          bind:value={name}
          maxlength="200"
          placeholder={t('Client Token')}
          aria-label={t('Key name')}
          class="w-full bg-surface border border-border rounded-lg px-3 py-2 text-xs text-text-main x9-field"
        />
      </section>

      <!-- F-3 plan template. Part of the Advanced usage feature: with the
           sidebar entry hidden the plans page is unreachable, so the field goes
           with it instead of pointing at a page that redirects. -->
      {#if !plansHidden}
        <section class="space-y-3">
          <div>
            <h3 class="font-headline text-xs font-bold text-text-main">{t('Plan')}</h3>
            <p class="text-text-subtle mt-0.5">{t('The key inherits this plan\'s limits as defaults. Any limit set below overrides the plan. Choose')}<span class="font-code">{t('No plan')}</span>{t('to detach the key.')}</p>
          </div>
          <select
            bind:value={planId}
            aria-label={t('Plan')}
            class="w-full bg-surface border border-border rounded-lg px-3 py-2 text-xs text-text-main x9-field"
          >
            <option value="">{t('No plan — this key\'s own columns only')}</option>
            {#each plans as plan (plan.id)}
              <option value={plan.id}>{plan.name}</option>
            {/each}
          </select>
          {#if isLoadingPlans}
            <p class="text-text-subtle text-[11px]">{t('Loading plans…')}</p>
          {:else if plans.length === 0}
            <p class="text-text-subtle text-[11px]">{t('No plans defined yet. Create one on the Plans page.')}</p>
          {/if}
        </section>
      {/if}

      <!-- Rate limits -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('Rate limits')}</h3>
          <p class="text-text-subtle mt-0.5">{t('Applied per key.')}<span class="font-code">0</span>{t('means unlimited — a rejected request returns 429 with')}<span class="font-code">{t('Retry-After')}</span>{t('and never reaches the provider.')}</p>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <div>
            <label for="pol-rpm" class="block font-semibold text-text-muted mb-1">{t('Requests / minute')}</label>
            <input
              id="pol-rpm"
              type="number"
              min="0"
              step="1"
              bind:value={rpm}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
          </div>
          <div>
            <label for="pol-tpm" class="block font-semibold text-text-muted mb-1">{t('Tokens / minute')}</label>
            <input
              id="pol-tpm"
              type="number"
              min="0"
              step="1"
              bind:value={tpm}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
          </div>
          <div>
            <label for="pol-conc" class="block font-semibold text-text-muted mb-1">{t('Concurrency')}</label>
            <input
              id="pol-conc"
              type="number"
              min="0"
              step="1"
              bind:value={concurrency}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label for="pol-quota" class="block font-semibold text-text-muted mb-1">{t('Lifetime token quota')}</label>
            <input
              id="pol-quota"
              type="number"
              min="0"
              step="1"
              bind:value={tokenQuota}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
            <p class="text-text-subtle mt-1">{t('Total prompt + completion tokens for the key\'s lifetime. Once spent, requests are refused with 403.')}</p>
          </div>
          <div>
            <label for="pol-queue" class="block font-semibold text-text-muted mb-1">{t('Queue timeout (ms)')}</label>
            <input
              id="pol-queue"
              type="number"
              min="0"
              step="1"
              bind:value={queueTimeoutMs}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
            <p class="text-text-subtle mt-1">{t('How long a request waits for a free concurrency slot before it is refused with 429. Leave 0 for the server default.')}</p>
          </div>
        </div>
      </section>

      <!-- serenhope per-key budget caps (port(serenhope)): a USD-per-day cost
           ceiling and a per-interval request cap, both with the same "0 means
           unlimited" convention as the fields above. -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t("Daily cost & request caps")}</h3>
          <p class="text-text-subtle mt-0.5">{t('Cost is USD per UTC day (reset at midnight UTC); the request cap rolls every')}<span class="font-code">{t('reset interval')}</span>{t('minutes — set the interval to')}<span class="font-code">0</span>{t('to make the cap lifetime.')}</p>
        </div>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <div>
            <label for="pol-cost" class="block font-semibold text-text-muted mb-1">{t('Daily cost limit ($)')}</label>
            <input
              id="pol-cost"
              type="number"
              inputmode="decimal"
              min="0"
              step="0.01"
              bind:value={dailyCostLimit}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
            {#if (apiKey.dailyCostLimit ?? 0) > 0}
              <p class="text-text-subtle mt-1">
                {t("Spent today: $")}{(apiKey.costDay === new Date().toISOString().slice(0, 10)
                  ? Math.round((apiKey.costSpent ?? 0) * 100) / 100
                  : 0).toFixed(2)}
              </p>
            {/if}
          </div>
          <div>
            <label for="pol-reqlimit" class="block font-semibold text-text-muted mb-1">{t('Request limit')}</label>
            <input
              id="pol-reqlimit"
              type="number"
              min="0"
              step="1"
              bind:value={requestLimit}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
            <p class="text-text-subtle mt-1">
              {t("Requests served before a 429. Used:")} {apiKey.usedRequests ?? 0}.
            </p>
          </div>
          <div>
            <label for="pol-reqinterval" class="block font-semibold text-text-muted mb-1">{t('Reset interval (min)')}</label>
            <input
              id="pol-reqinterval"
              type="number"
              min="0"
              step="1"
              bind:value={requestResetInterval}
              class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
            />
            <p class="text-text-subtle mt-1">{t('0 = lifetime cap that never rolls.')}</p>
          </div>
        </div>
      </section>

      <!-- Per-key IP whitelist: chips stored as a JSON array; entries may be
           single addresses or CIDR ranges. -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('IP whitelist')}</h3>
          <p class="text-text-subtle mt-0.5">{t('Addresses or CIDR ranges that may use this key, e.g.')}<span class="font-code">203.0.113.7</span>{t('or')}<span class="font-code">10.0.0.0/8</span>{t('. An empty list allows every address.')}</p>
        </div>
        <div class="flex gap-2">
          <input
            type="text"
            bind:value={ipDraft}
            onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addIpEntry())}
            placeholder="10.0.0.0/8"
            class="flex-1 bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field"
          />
          <button
            type="button"
            onclick={addIpEntry}
            class="px-3 py-2 rounded-lg bg-surface-3 border border-border text-[11px] text-text-main hover:border-brand-500/40 transition cursor-pointer"
          >{t('Add')}</button>
        </div>
        {#if ipEntries.length > 0}
          <div class="flex flex-wrap gap-1.5">
            {#each ipEntries as entry, i (entry)}
              <span
                class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-brand-500/10 border border-brand-500/25 font-code text-[11px] text-brand-500"
              >
                {entry}
                <button
                  type="button"
                  onclick={() => (ipEntries = ipEntries.filter((_, idx) => idx !== i))}
                  aria-label={t('Remove') + ' ' + entry}
                  class="hover:text-danger transition cursor-pointer"
                >
                  <X class="w-3 h-3" />
                </button>
              </span>
            {/each}
          </div>
        {:else}
          <p class="text-text-subtle font-code text-[11px]">{t('No whitelist — every address is allowed.')}</p>
        {/if}
      </section>

      <!-- Per-key system prompt: appended after the global prompt on every
           request the key sends. -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('System prompt')}</h3>
          <p class="text-text-subtle mt-0.5">{t('Injected into every request this key sends, after the global prompt. Empty disables it.')}</p>
        </div>
        <textarea
          bind:value={systemPrompt}
          rows="4"
          spellcheck="false"
          placeholder={t('You are terse. Answer in one sentence.')}
          class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field resize-y"
        ></textarea>
      </section>

      <!-- Per-key endpoint permissions: a JSON object of endpoint families.
           An empty value allows every family. -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('Permissions')}</h3>
          <p class="text-text-subtle mt-0.5">{t('JSON object naming the endpoint families the key may call:')}<span class="font-code">chat</span>, <span class="font-code">models</span>,
            <span class="font-code">embeddings</span>, <span class="font-code">media</span>,
            <span class="font-code">web</span>, <span class="font-code">files</span>,
            <span class="font-code">batches</span>{t('. Empty allows every family.')}</p>
        </div>
        <textarea
          bind:value={permissions}
          rows="3"
          spellcheck="false"
          placeholder={'{\n  "endpoints": ["chat"],\n  "admin": false\n}'}
          class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field resize-y"
        ></textarea>
      </section>

      <!-- Expiry -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('Contract expiry')}</h3>
          <p class="text-text-subtle mt-0.5">{t('After this instant the key is rejected with 401. Leave empty for a key that never expires.')}</p>
        </div>
        <input
          type="datetime-local"
          bind:value={expiresLocal}
          aria-label={t('Expiry date and time')}
          class="w-full sm:w-64 bg-surface border border-border rounded-lg px-3 py-2 font-code text-xs text-text-main x9-field"
        />
      </section>

      <!-- Metadata -->
      <section class="space-y-3">
        <div>
          <h3 class="font-headline text-xs font-bold text-text-main">{t('Resale metadata')}</h3>
          <p class="text-text-subtle mt-0.5">{t('JSON object kept with the key. Accepted keys:')}<span class="font-code">{t('customerId')}</span>,
            <span class="font-code">{t('priceCents')}</span>{t('(whole cents),')}<span class="font-code">{t('billingCycle')}</span>{t('(one-off, monthly, quarterly, yearly),')}<span class="font-code">contact</span>,
            <span class="font-code">notes</span>{t('— up to 2 KB. Any other key is refused, so a typo cannot silently drop the key out of the resale report.')}</p>
        </div>
        <textarea
          bind:value={metadata}
          rows="3"
          spellcheck="false"
          placeholder={'{\n  "customerId": "acme",\n  "priceCents": 5000,\n  "billingCycle": "monthly"\n}'}
          class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field resize-y"
        ></textarea>
      </section>

      <!-- Model allowlist -->
      <section class="space-y-3">
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 class="font-headline text-xs font-bold text-text-main">{t('Model access')}</h3>
            <p class="text-text-subtle mt-0.5">{t('Patterns may use')}<span class="font-code">*</span>{t('per segment, e.g.')}<span class="font-code">{t('e2e/allowed-*')}</span>{t('. An empty list allows every model.')}</p>
          </div>
          <button
            type="button"
            onclick={loadModels}
            disabled={isLoadingModels}
            class="shrink-0 px-2.5 py-1.5 rounded-lg border border-border text-[11px] text-text-muted hover:text-text-main hover:border-brand-500/40 transition cursor-pointer disabled:opacity-50"
          >
            {#if isLoadingModels}
              <Loader2 class="w-3.5 h-3.5 animate-spin inline" />
            {:else}
              {t("Reload")}
            {/if}
          </button>
        </div>

        <div class="flex gap-2">
          <input
            type="text"
            bind:value={modelDraft}
            onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), addModel())}
            placeholder={t('e2e/allowed-*')}
            class="flex-1 bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field"
          />
          <button
            type="button"
            onclick={addModel}
            class="px-3 py-2 rounded-lg bg-surface-3 border border-border text-[11px] text-text-main hover:border-brand-500/40 transition cursor-pointer"
          >{t('Add')}</button>
        </div>

        {#if models.length > 0}
          <div class="flex flex-wrap gap-1.5">
            {#each models as pattern, i (pattern)}
              <span
                class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-brand-500/10 border border-brand-500/25 font-code text-[11px] text-brand-500"
              >
                {pattern}
                <button
                  type="button"
                  onclick={() => (models = models.filter((_, idx) => idx !== i))}
                  aria-label={t('Remove') + ' ' + pattern}
                  class="hover:text-danger transition cursor-pointer"
                >
                  <X class="w-3 h-3" />
                </button>
              </span>
            {/each}
          </div>
        {:else}
          <p class="text-text-subtle font-code text-[11px]">
            {#if isLoadingModels}{t("Loading allowlist…")}{:else}{t("No allowlist — every model is allowed.")}{/if}
          </p>
        {/if}

      </section>

      <!-- FASE 10.3 model visibility: patterns dropped from this key's
           /v1/models listing; dispatching one answers 404, never 403, so the
           client cannot tell a hidden model from a nonexistent one. -->
      <section class="space-y-3">
        <div class="flex items-start justify-between gap-3">
          <div>
            <h3 class="font-headline text-xs font-bold text-text-main">{t('Hidden models')}</h3>
            <p class="text-text-subtle mt-0.5">{t('One pattern per line — exact,')}<span class="font-code">{t('prefix*')}</span>{t('or')}<span class="font-code">{t('*suffix')}</span>{t('. Hidden models disappear from this key\'s model list and return 404 when called. Empty hides nothing.')}</p>
          </div>
          <button
            type="button"
            onclick={loadHiddenModels}
            class="shrink-0 px-2.5 py-1.5 rounded-lg border border-border text-[11px] text-text-muted hover:text-text-main hover:border-brand-500/40 transition cursor-pointer"
          >{t('Reload')}</button>
        </div>
        <textarea
          bind:value={hiddenModelsText}
          rows="4"
          spellcheck="false"
          placeholder={"oc/*-free\nopenrouter/*:free\n*haiku*"}
          aria-label={t('Hidden model patterns, one per line')}
          class="w-full bg-surface border border-border rounded-lg px-3 py-2 font-code text-[11px] text-text-main x9-field resize-y"
        ></textarea>
        {#if parseHiddenPatternsText(hiddenModelsText).length > 0}
          <p class="text-text-subtle text-[11px]">
            {tCount(parseHiddenPatternsText(hiddenModelsText).length, 'Hiding {count} pattern for this key.', 'Hiding {count} patterns for this key.')}
          </p>
        {/if}
      </section>

      {#if error}
        <p class="text-danger text-[11px] border border-danger/30 bg-danger/5 rounded-lg px-3 py-2">
          {error}
        </p>
      {/if}

      <div class="flex justify-end gap-2 pt-3 border-t border-border">
        <button
          type="button"
          onclick={onClose}
          class="px-4 py-2 rounded-lg text-text-muted hover:text-text-main cursor-pointer"
        >{t('Cancel')}</button>
        <button
          type="submit"
          disabled={isSaving}
          class="flex items-center gap-1.5 px-4 py-2 rounded-lg bg-brand-500 hover:bg-brand-600 text-white font-bold shadow-md shadow-brand-500/25 transition cursor-pointer disabled:opacity-60"
        >
          {#if isSaving}
            <Loader2 class="w-3.5 h-3.5 animate-spin" />
          {:else}
            <Save class="w-3.5 h-3.5" />
          {/if}
          <span>{t('Save Policy')}</span>
        </button>
      </div>
    </form>
  </div>
</div>