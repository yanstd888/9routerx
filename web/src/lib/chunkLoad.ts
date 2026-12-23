// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
/**
 * Lazy-chunk recovery for the dashboard.
 *
 * Every heavy view is a `{#await import(...)}` block, so a tab only renders
 * after its async chunk arrives. A deploy replaces the hashed chunk names: a
 * tab still running the previous entry bundle asks for
 * `assets/CombosView-<old>.js`, which the new binary does not embed, and the
 * import rejects with "Failed to fetch dynamically imported module". With no
 * catch the block stays on its spinner forever, so the sidebar looks dead —
 * the view that was already loaded keeps working while every tab not yet
 * visited renders nothing.
 *
 * Recovery is one reload per tab. The reload picks up the new index.html (it is
 * served `no-cache`) and with it the current chunk names. The attempted flag
 * keeps that to a single retry: a genuinely broken deploy must not reload-loop
 * the page, and after the retry the catch panel asks the operator to try again
 * by hand.
 */

/** sessionStorage key marking "this tab already reloaded once for a chunk gap". */
const RECOVERY_FLAG = '9routerx_chunk_recovery'

/**
 * The browser messages differ, but every one of them means the same thing: a
 * chunk this bundle refers to is not on the server. Chrome: "Failed to fetch
 * dynamically imported module"; Firefox: "error loading dynamically imported
 * module"; Safari: "Importing a module script failed"; Vite's preload helper:
 * "Unable to preload CSS/JS". A bare 404 for the chunk arrives as the same
 * TypeError, which is why the message is what gets matched.
 *
 * The MIME pair covers the service-worker path: its fetch handler answers a
 * failed asset with a text/plain 503, and the browser then refuses the module
 * with "Expected a JavaScript module script but the server responded with a
 * MIME type of text/plain".
 */
export function isChunkLoadError(error: unknown): boolean {
  const message = error instanceof Error ? `${error.name}: ${error.message}` : String(error ?? '')
  return /failed to fetch dynamically imported module|error loading dynamically imported module|importing a module script failed|failed to load module script|expected a javascript module script|unable to preload|chunkloaderror/i.test(
    message
  )
}

/**
 * Reloads the tab once per session. Returns true when a reload was started and
 * false when this tab already spent its retry, which is what keeps a broken
 * deploy from reload-looping the page.
 */
function reloadOnce(): boolean {
  if (typeof window === 'undefined') return false
  try {
    if (sessionStorage.getItem(RECOVERY_FLAG)) return false
    sessionStorage.setItem(RECOVERY_FLAG, String(Date.now()))
  } catch {
    // Storage blocked: skip the automatic retry rather than risk a loop.
    return false
  }
  window.location.reload()
  return true
}

/**
 * Reloads the tab once when a chunk could not be fetched. Returns true when a
 * reload was started, false when the error is not a chunk gap or this tab
 * already spent its retry (the caller then leaves the error panel on screen).
 */
export function recoverFromChunkError(error: unknown): boolean {
  if (!isChunkLoadError(error)) return false
  return reloadOnce()
}

/**
 * Loads a lazily split module, recovering from a stale-chunk failure.
 *
 * The retry flag is deliberately not cleared by a successful load. Several lazy
 * views mount in one page load (the route view, the onboarding card, a modal),
 * so one of them succeeding says nothing about the one that failed — clearing
 * on success let an unrelated chunk reset the flag and put the page back into
 * the reload loop this recovery exists to prevent. A tab gets one automatic
 * reload for its whole session; the panel's Reload button covers anything later.
 */
export function loadView<T>(importer: () => Promise<T>): Promise<T> {
  return importer().catch((error: unknown) => {
    recoverFromChunkError(error)
    throw error
  })
}

/**
 * Installs the Vite-level hook for the same failure. Vite dispatches
 * `vite:preloadError` when its own modulepreload step cannot fetch a chunk —
 * that path never reaches an `{#await}` block, so without this listener the
 * event is reported as an unhandled error and the page is left half-rendered.
 */
export function installChunkPreloadRecovery(): void {
  if (typeof window === 'undefined') return
  // The event itself is the proof: Vite only dispatches it when a module
  // preload failed, so there is no message to match here.
  window.addEventListener('vite:preloadError', (event) => {
    if (reloadOnce()) event.preventDefault()
  })
}