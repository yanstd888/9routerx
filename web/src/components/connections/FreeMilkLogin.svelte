<script lang="ts">
  import { api, type FreeMilkAuthorization } from '../../api/client'

  interface Props {
    onRefresh: () => void
  }

  let { onRefresh }: Props = $props()
  let login = $state.raw<FreeMilkAuthorization | null>(null)
  let callback = $state('')
  let busy = $state(false)
  let error = $state('')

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

<section aria-label="Hubungkan FreeMilk" class="my-3 space-y-3 rounded-[14px] border border-border bg-surface-2 p-4 text-sm">
  <h3 class="font-semibold text-text-main">Hubungkan akun FreeMilk</h3>
  {#if login}
    <form onsubmit={finish} class="space-y-3">
      <p class="text-text-muted">
        Selesaikan login di tab Google, lalu salin seluruh URL pengalihan dari bilah alamat.
        Jika tab belum terbuka, <a class="text-primary underline" href={login.url} target="_blank" rel="noopener noreferrer">buka halaman login</a>.
      </p>
      <label class="block text-text-main">
        URL pengalihan
        <input type="url" required bind:value={callback} disabled={busy} autocomplete="off" spellcheck="false"
          class="mt-1 block min-h-11 w-full rounded-[10px] border border-border bg-surface px-3 focus:outline-primary"
          placeholder="Tempel URL lengkap di sini" />
      </label>
      <div class="flex gap-2">
        <button type="submit" disabled={busy || !callback.trim()} class="min-h-11 rounded-[10px] bg-primary px-4 font-semibold text-white hover:bg-primary-hover disabled:opacity-50">
          {busy ? 'Menghubungkan…' : 'Selesaikan login'}
        </button>
        <button type="button" disabled={busy} onclick={clearLogin} class="min-h-11 rounded-[10px] px-4 text-text-main hover:bg-surface-3">Batal</button>
      </div>
    </form>
  {:else}
    <button type="button" disabled={busy} onclick={start} class="min-h-11 rounded-[10px] bg-primary px-4 font-semibold text-white hover:bg-primary-hover disabled:opacity-50">
      {busy ? 'Membuka…' : 'Login dengan Google'}
    </button>
  {/if}
  {#if error}<p role="alert" class="text-text-main">{error}</p>{/if}
</section>
