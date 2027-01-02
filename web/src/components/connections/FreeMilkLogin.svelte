<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type FreeMilkAuthorization } from '../../api/client'
  import { t } from '../../lib/i18n.svelte'
  import Toggle from '../../lib/ui/Toggle.svelte'

  interface Props {
    onRefresh: () => void
  }

  let { onRefresh }: Props = $props()
  let login = $state.raw<FreeMilkAuthorization | null>(null)
  let callback = $state('')
  let busy = $state(false)
  let error = $state('')
  let laneEnabled = $state(false)
  let laneBusy = $state(false)
  let laneError = $state('')

  onMount(async () => {
    try {
      const settings = await api.getSettings()
      laneEnabled = settings.freemilkEnabled === true
    } catch {
      // The card still works for login; the switch just shows its last value.
    }
  })

  async function toggleLane(next: boolean) {
    if (laneBusy) return
    laneBusy = true
    laneError = ''
    try {
      const result = await api.setFreeMilkEnabled(next)
      laneEnabled = result.enabled
      onRefresh()
    } catch (err) {
      laneError = err instanceof Error ? err.message : t('Failed to update FreeMilk.')
    } finally {
      laneBusy = false
    }
  }

  function clearLogin() {
    login = null
    callback = ''
    error = ''
  }

  async function start() {
    clearLogin()
    busy = true
    try {
      login = await api.freeMilkAuthorize()
      window.open(login.url, '_blank', 'noopener,noreferrer')
    } catch (err) {
      error = err instanceof Error ? err.message : 'Gagal memulai login FreeMilk.'
    } finally {
      busy = false
    }
  }

  async function finish(event: SubmitEvent) {
    event.preventDefault()
    if (busy || !login || !callback.trim()) return
    busy = true
    try {
      await api.freeMilkExchange(login, callback.trim())
      clearLogin()
      onRefresh()
    } catch (err) {
      clearLogin()
      error = err instanceof Error ? err.message : 'Login gagal. Silakan coba lagi.'
    } finally {
      busy = false
    }
  }
</script>

<section aria-label={t('Hubungkan FreeMilk')} class="my-3 space-y-3 rounded-[14px] border border-border bg-surface-2 p-4 text-sm">
  <h3 class="font-semibold text-text-main">{t("Hubungkan akun FreeMilk")}</h3>
  <div class="flex items-center justify-between gap-3 rounded-[10px] border border-border bg-surface px-3 py-2">
    <div class="min-w-0">
      <p class="font-medium text-text-main">
        {t('FreeMilk lane')}
        <span class="ml-2 rounded-full px-2 py-0.5 text-xs {laneEnabled ? 'bg-primary/15 text-primary' : 'bg-surface-3 text-text-muted'}">
          {laneEnabled ? t('FreeMilk is enabled') : t('FreeMilk is disabled')}
        </span>
      </p>
      <p class="mt-0.5 text-xs text-text-muted">{t('FREEMILK_ENABLED only seeds the first start; the dashboard switch wins after that.')}</p>
    </div>
    <Toggle checked={laneEnabled} disabled={laneBusy} label={t('Toggle FreeMilk')} onChange={toggleLane} />
  </div>
  {#if laneError}<p role="alert" class="text-text-main">{laneError}</p>{/if}
  {#if login}
    <form onsubmit={finish} class="space-y-3">
      <p class="text-text-muted">
        {t("Browser akan gagal membuka halaman pengalihan setelah login Google — itu bagian dari alur. Jika tab belum terbuka,")} <a class="text-primary underline" href={login.url} target="_blank" rel="noopener noreferrer">{t("buka halaman login")}</a>.
      </p>
      <ul class="list-disc space-y-1 pl-5 text-text-muted">
        <li>{t("Halaman pengalihan yang gagal terbuka atau kosong itu normal; jangan ulangi login karena itu.")}</li>
        <li>{t("Salin URL pengalihan dari riwayat browser (cari")} <code>oauth2callback</code>{t("), atau buka DevTools → Network dan centang Preserve log di tab Google sebelum menyelesaikan login: setelah redirect gagal, buka baris failed")} <code>ERR_UNKNOWN_URL_SCHEME</code>{t(", lalu Copy link address.")}</li>
        <li>{t("Tempel maksimal 10 menit sejak klik login; sesi kedaluwarsa setelah itu.")}</li>
        <li>{t("Klik \"Selesaikan login\" sekali saja.")}</li>
      </ul>
      <label class="block text-text-main">
        {t("URL pengalihan")}
        <input type="url" required bind:value={callback} disabled={busy} autocomplete="off" spellcheck="false"
          class="mt-1 block min-h-11 w-full rounded-[10px] border border-border bg-surface px-3 focus:outline-primary"
          placeholder={t('Tempel URL lengkap di sini')} />
      </label>
      <div class="flex gap-2">
        <button type="submit" disabled={busy || !callback.trim()} class="min-h-11 rounded-[10px] bg-primary px-4 font-semibold text-white hover:bg-primary-hover disabled:opacity-50">
          {busy ? t('Menghubungkan…') : t('Selesaikan login')}
        </button>
        <button type="button" disabled={busy} onclick={clearLogin} class="min-h-11 rounded-[10px] px-4 text-text-main hover:bg-surface-3">{t("Batal")}</button>
      </div>
    </form>
  {:else}
    <button type="button" disabled={busy} onclick={start} class="min-h-11 rounded-[10px] bg-primary px-4 font-semibold text-white hover:bg-primary-hover disabled:opacity-50">
      {busy ? t('Membuka…') : t('Login dengan Google')}
    </button>
  {/if}
  {#if error}
    <p role="alert" class="text-text-main">{error}</p>
    <p class="text-xs text-text-muted">{t("Sesi login berlaku 10 menit dan sekali pakai. URL dari percobaan login sebelumnya tidak berlaku untuk sesi baru; mulai login ulang bila galat berulang.")}</p>
  {/if}
</section>
