<!-- 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from '../lib/i18n.svelte'
  import { onMount, tick } from 'svelte'
  import { api } from '../api/client'
  import AsciiRoutingBg from './AsciiRoutingBg.svelte'
  import { routingBurst } from '../lib/routingBurst'
  import { scramble } from '../lib/scramble'

  let {
    onSuccess,
    // autoResume=false blocks the onMount session-resume: right after an
    // explicit logout the auth/status probe still answers requireLogin=false
    // on an open-dashboard install, and resuming then would bounce the
    // operator straight back into the dashboard they just left.
    autoResume = true,
  }: {
    onSuccess?: () => void
    autoResume?: boolean
  } = $props()

  let password = $state('')
  let newPassword = $state('')
  let showPassword = $state(false)
  let isLoading = $state(false)
  let errorMessage = $state('')
  let resetHint = $state('')
  let retryAfter = $state(0)
  let hasPassword = $state<boolean | null>(null)
  let authMode = $state('password')
  let ssoType = $state('oidc')
  let oidcConfigured = $state(false)
  let oidcLoginLabel = $state('Sign in with OIDC')
  let samlConfigured = $state(false)
  let samlLoginLabel = $state('Sign in with SAML SSO')
  let mustChange = $state(false)
  let totpRequired = $state(false)
  let totpCode = $state('')

  function completeLogin() {
    // Live routing flow (TASK-9routerX-anim-bg 2.5.2), wiring point 2 of
    // 2: a successful login submit fires a background data burst.
    routingBurst()
    if (onSuccess) {
      onSuccess()
    } else {
      window.location.assign('/dashboard')
    }
  }

  // Countdown for rate-limit lockout (upstream retryAfter).
  $effect(() => {
    if (retryAfter <= 0) return
    const id = setInterval(() => {
      retryAfter = retryAfter > 0 ? retryAfter - 1 : 0
    }, 1000)
    return () => clearInterval(id)
  })

  onMount(() => {
    // Surface SSO callback failures (?error=...) like upstream /login.
    const queryError = new URLSearchParams(window.location.search).get('error')
    if (queryError) errorMessage = queryError
    fetch('/api/auth/status', { signal: AbortSignal.timeout(5000) })
      .then(async (res) => {
        if (!res.ok) {
          // Safe fallback to avoid an infinite loading state.
          hasPassword = true
          tick().then(focusPasswordField)
          return
        }
        const data = await res.json()
        if (autoResume && (data.authenticated === true || data.requireLogin === false)) {
          if (onSuccess) {
            onSuccess()
          } else {
            window.location.assign('/dashboard')
          }
          return
        }
        hasPassword = !!data.hasPassword
        authMode = data.authMode || 'password'
        ssoType = data.ssoType || 'oidc'
        oidcConfigured = data.oidcConfigured === true
        oidcLoginLabel = data.oidcLoginLabel || 'Sign in with OIDC'
        samlConfigured = data.samlConfigured === true
        samlLoginLabel = data.samlLoginLabel || 'Sign in with SAML SSO'
        // The form only exists once hasPassword has left null, so focus it as
        // soon as the state that reveals it has been applied.
        tick().then(focusPasswordField)
      })
      .catch(() => {
        // A timeout (TimeoutError) or a gateway that is down lands here:
        // safe fallback to the password form either way.
        hasPassword = true
        tick().then(focusPasswordField)
      })
  })

  // Focus the field the user has to type into, once the form is on screen.
  //
  // The `autofocus` attribute was the obvious way to do this and it warned in
  // the console: "Autofocus processing was blocked because a document already
  // has a focused element." Reached from /dashboard without a session the app
  // mounts this view beside the page it was already showing, and the browser
  // resolves autofocus per document — the body had already taken focus, so the
  // attribute was refused. Asking for focus after mount gets the same result
  // without asking the browser to arbitrate.
  //
  // Desktop only: on a phone the auto-raised keyboard would cover the panel,
  // so the field waits for a tap there (glyph spec 5.3).
  function focusPasswordField() {
    if (!window.matchMedia('(min-width: 768px)').matches) return
    document.querySelector<HTMLElement>('#login-password')?.focus()
  }

  type LoginFailure = Error & {
    retryAfter?: number
    resetHint?: string
    mustChangePassword?: boolean
  }

  async function handleSubmit(e: SubmitEvent) {
    e.preventDefault()
    if (!password.trim() || isLoading || retryAfter > 0) return

    isLoading = true
    errorMessage = ''
    resetHint = ''

    try {
      const res = await api.login(password)
      if (res.totpRequired) {
        // Password passed; the server issued no session. Ask for the second
        // factor on this same screen instead of reloading the login page.
        totpRequired = true
        errorMessage = ''
      } else if (res.success) {
        completeLogin()
      } else {
        errorMessage = res.error || 'Invalid password'
      }
    } catch (err: unknown) {
      const failure = err as LoginFailure
      if (failure?.mustChangePassword) {
        // Remote fresh install on the well-known default: rotate first. The
        // login attempt never issues a session, so set the new password from
        // the local host (or set INITIAL_PASSWORD) before retrying.
        mustChange = true
        errorMessage = err instanceof Error ? err.message : t('Default password must be changed before remote access.')
      } else {
        errorMessage = err instanceof Error ? err.message : 'Invalid password'
        if (typeof failure?.retryAfter === 'number') retryAfter = failure.retryAfter
        if (typeof failure?.resetHint === 'string') resetHint = failure.resetHint
      }
    } finally {
      isLoading = false
    }
  }

  // Force a new password before entering the dashboard (default + remote).
  async function handleSetNewPassword(e: SubmitEvent) {
    e.preventDefault()
    if (!newPassword || isLoading) return

    isLoading = true
    errorMessage = ''

    try {
      const res = await api.login(password, newPassword)
      if (res.totpRequired) {
        totpRequired = true
        errorMessage = ''
      } else if (res.success) {
        completeLogin()
      } else {
        errorMessage = res.error || 'Failed to set password'
      }
    } catch (err: unknown) {
      errorMessage = err instanceof Error ? err.message : 'Failed to set password'
    } finally {
      isLoading = false
    }
  }

  async function handleTotpSubmit(e: SubmitEvent) {
    e.preventDefault()
    const code = totpCode.trim()
    if (!password.trim() || !code || isLoading || retryAfter > 0) return

    isLoading = true
    errorMessage = ''

    try {
      // Keep the pending password rotation in the same request: the first
      // step never changed it, so the second factor sees the stored password.
      const res = await api.loginTotp(password, code, mustChange ? newPassword : undefined)
      if (res.success) {
        completeLogin()
      } else {
        errorMessage = res.error || 'Invalid authentication code'
      }
    } catch (err: unknown) {
      const failure = err as LoginFailure
      errorMessage = err instanceof Error ? err.message : 'Invalid authentication code'
      if (typeof failure?.retryAfter === 'number') retryAfter = failure.retryAfter
      if (typeof failure?.resetHint === 'string') resetHint = failure.resetHint
    } finally {
      isLoading = false
    }
  }

  function handleOidcLogin() {
    errorMessage = t('SSO login is not supported in this build')
  }

  function handleSamlLogin() {
    errorMessage = t('SSO login is not supported in this build')
  }

  const isSsoEnabled = $derived(['sso', 'oidc', 'saml', 'both'].includes(authMode))
  const activeSsoType = $derived(ssoType || (authMode === 'saml' ? 'saml' : 'oidc'))
  const samlAvailable = $derived(isSsoEnabled && activeSsoType === 'saml' && samlConfigured)
  const oidcAvailable = $derived(isSsoEnabled && activeSsoType === 'oidc' && oidcConfigured)
  const ssoAvailable = $derived(samlAvailable || oidcAvailable)
  const passwordAvailable = $derived(authMode === 'password' || authMode === 'both' || !ssoAvailable)

  const version = typeof __APP_VERSION__ !== 'undefined' ? __APP_VERSION__ : ''
  const GITHUB_URL = 'https://github.com/yanstd888/9routerx'
  const DOCS_URL = 'https://github.com/yanstd888/9routerx/wiki'
</script>

<div class="relative min-h-screen flex flex-col overflow-hidden bg-[var(--9x-bg)] text-[var(--9x-ink)]">
  <!--
    ASCII routing-map background mount point (FASE UI-GLEPH, later commit).
    The background component slots into this layer — it sits behind the
    gridline overlay and the glass panel, and must render into it (canvas or
    one <pre>) so the panel's backdrop-blur blurs the tiles behind it.
  -->
  <div id="glyph-bg-mount" data-glyph-bg="mount" class="absolute inset-0" aria-hidden="true">
    <AsciiRoutingBg />
  </div>
  <div
    class="absolute inset-0 pointer-events-none"
    aria-hidden="true"
    style="background-image: linear-gradient(to right, var(--9x-gridline) 1px, transparent 1px), linear-gradient(to bottom, var(--9x-gridline) 1px, transparent 1px); background-size: var(--9x-cell) var(--9x-cell);"
  ></div>

  <!-- Thin top header -->
  <header class="relative z-10 flex items-center justify-between px-4 sm:px-6 h-14 shrink-0">
    <div class="flex items-center gap-2.5 min-w-0">
      <img src="/android-chrome-192x192.png" alt="" class="size-6 object-contain" />
      <span class="font-headline font-bold tracking-tight text-[15px]">{t('9RouterX')}</span>
      {#if version}
        <span class="hidden sm:inline font-code text-[11px] text-[var(--9x-ink)]/40">v{version}</span>
      {/if}
    </div>
    <!-- Pills live top-right on every viewport (owner request: on mobile they
         belong in the header corner, not below the panel) -->
    <nav class="flex items-center gap-2" aria-label={t('Resources')}>
      <a href={DOCS_URL} target="_blank" rel="noopener noreferrer" class="gl-pill gl-uiverse">{t("docs")}</a>
      <a href={GITHUB_URL} target="_blank" rel="noopener noreferrer" class="gl-pill gl-uiverse">github</a>
    </nav>
  </header>

  <!-- Center column -->
  <main class="relative z-10 flex-1 flex items-center justify-center p-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
    <div class="flex items-start justify-center gap-10 w-full">
      <div class="w-full max-w-[400px]">
      {#if hasPassword === null}
        <div class="gl-panel flex items-center justify-center py-10">
          <span class="gl-dots" role="status" aria-label={t('Loading')}><i></i><i></i><i></i></span>
        </div>
      {:else}
          <div class="gl-panel" class:gl-shake={errorMessage}>
            <!-- Lockup -->
            <div class="flex items-center gap-2.5 mb-5">
              <img src="/android-chrome-192x192.png" alt="9RouterX" class="size-7 object-contain" />
              <span class="font-code text-[10px] tracking-[0.18em] text-[var(--9x-ink)]/40">{t('9R Next Go Generation')}</span>
            </div>

            <!-- Text-scramble decode on first appearance (spec 2.5.4); the
                 action only rewrites text node values, so the accent span
                 below survives it. -->
            <h1 class="font-headline font-light lowercase text-[clamp(24px,5vw,30px)] leading-tight mb-6 tracking-tight" use:scramble>{t('welcome back,')}<span class="text-[var(--9x-accent)]">&rarr;9x:</span>
            </h1>

            {#if totpRequired}
              <form onsubmit={handleTotpSubmit} class="flex flex-col gap-4">
                <p class="text-xs text-[var(--9x-ink)]/60 text-center font-code leading-relaxed">
                  {t('Enter the code from your authenticator app, or a backup code.')}
                </p>
                <div class="flex flex-col gap-2">
                  <label for="login-totp-code" class="text-sm font-medium text-[var(--9x-ink)]/80 font-headline">{t('Authentication code')}</label>
                  <input
                    id="login-totp-code"
                    type="text"
                    inputmode="numeric"
                    autocomplete="one-time-code"
                    placeholder="000000"
                    bind:value={totpCode}
                    required
                    data-login-focus
                    class="gl-input"
                  />
                  {#if errorMessage}
                    <p class="gl-error" role="alert">{errorMessage}</p>
                  {/if}
                  {#if retryAfter > 0}
                    <p class="text-xs text-[var(--9x-wait)] font-code">{t('Locked. Retry in')}<span>{retryAfter}s</span>.
                    </p>
                  {/if}
                </div>
                <button type="submit" disabled={isLoading || !totpCode.trim() || retryAfter > 0} class="gl-btn">
                  {#if isLoading}
                    <span class="gl-dots" aria-hidden="true"><i></i><i></i><i></i></span>
                    <span>{t('routing...')}</span>
                  {:else}
                    <span>{t('sign in')}</span>
                  {/if}
                </button>
              </form>
            {:else if mustChange}
              <form onsubmit={handleSetNewPassword} class="flex flex-col gap-4">
                <p class="text-sm text-[var(--9x-wait)] text-center font-code text-xs leading-relaxed">{t('Set a new password before accessing the dashboard remotely.')}</p>
                <div class="flex flex-col gap-2">
                  <label for="login-new-password" class="text-sm font-medium text-[var(--9x-ink)]/80 font-headline">{t('New password')}</label>
                  <input
                    id="login-new-password"
                    type="password"
                    autocomplete="new-password"
                    placeholder={t('Enter new password')}
                    bind:value={newPassword}
                    required
                    data-login-focus
                    class="gl-input"
                  />
                  {#if errorMessage}
                    <p class="gl-error">{errorMessage}</p>
                  {/if}
                </div>
                <button type="submit" disabled={isLoading || !newPassword} class="gl-btn">
                  {#if isLoading}
                    <span class="gl-dots" aria-hidden="true"><i></i><i></i><i></i></span>
                    <span>{t('routing...')}</span>
                  {:else}
                    <span>{t('set password')}</span>
                  {/if}
                </button>
                <p class="gl-kbd-hint hidden md:block" aria-hidden="true">&#8629; set password</p>
              </form>
            {:else}
              <div class="flex flex-col gap-4">
                {#if samlAvailable}
                  <button type="button" onclick={handleSamlLogin} class="gl-btn">{samlLoginLabel}</button>
                {/if}

                {#if oidcAvailable}
                  <button type="button" onclick={handleOidcLogin} class="gl-btn">{oidcLoginLabel}</button>
                {/if}

                {#if ssoAvailable && passwordAvailable}
                  <div class="h-px bg-[var(--9x-line)]"></div>
                {/if}

                {#if passwordAvailable}
                  <form onsubmit={handleSubmit} class="flex flex-col gap-4">
                    {#if isSsoEnabled && !ssoAvailable}
                      <p class="text-xs text-[var(--9x-wait)] text-center font-code leading-relaxed">
                        {activeSsoType === 'saml' ? 'SAML SSO' : 'OIDC'} {t("login is enabled, but configuration is incomplete. Password login is still available for recovery.")}
                      </p>
                    {/if}

                    {#if authMode === 'both' && ssoAvailable}
                      <p class="text-xs text-[var(--9x-ink)]/50 text-center font-code">
                        {t("Password and")} {activeSsoType === 'saml' ? 'SAML SSO' : 'OIDC'} {t("login are both enabled.")}
                      </p>
                    {/if}

                    <div class="flex flex-col gap-2">
                      <label for="login-password" class="text-sm font-medium text-[var(--9x-ink)]/80 font-headline">{t('Password')}</label>
                      <div class="relative">
                        <input
                          id="login-password"
                          type={showPassword ? 'text' : 'password'}
                          autocomplete="current-password"
                          placeholder={t('Enter password')}
                          bind:value={password}
                          required
                          data-login-focus
                          class="gl-input gl-input-trailing"
                        />
                        <button
                          type="button"
                          onclick={() => (showPassword = !showPassword)}
                          class="absolute inset-y-0 right-0 flex items-center justify-center w-11 text-[var(--9x-ink)]/50 hover:text-[var(--9x-ink)] transition-colors cursor-pointer"
                          aria-label={showPassword ? 'Hide password' : 'Show password'}
                        >
                          <span class="material-symbols-outlined text-[20px]">
                            {showPassword ? 'visibility_off' : 'visibility'}
                          </span>
                        </button>
                      </div>
                      {#if errorMessage}
                        <p class="gl-error" role="alert">{errorMessage}</p>
                      {/if}
                      {#if retryAfter > 0}
                        <p class="text-xs text-[var(--9x-wait)] font-code">{t('Locked. Retry in')}<span>{retryAfter}s</span>.
                        </p>
                      {/if}
                      {#if resetHint}
                        <p class="text-xs text-[var(--9x-ink)]/50 font-code">{resetHint}</p>
                      {/if}
                    </div>

                    <button
                      type="submit"
                      disabled={isLoading || !password || retryAfter > 0}
                      class="gl-btn"
                    >
                      {#if isLoading}
                        <span class="gl-dots" aria-hidden="true"><i></i><i></i><i></i></span>
                        <span>{t('routing...')}</span>
                      {:else if retryAfter > 0}
                        <span>{t("wait")} {retryAfter}s</span>
                      {:else}
                        <span>{t('sign in')}</span>
                      {/if}
                    </button>

                    <p class="gl-kbd-hint hidden md:block" aria-hidden="true">&#8629; sign in</p>

                    <p class="text-xs text-center text-[var(--9x-ink)]/50 font-code">{t('default password is')} <code class="bg-[var(--9x-btn)] border border-[var(--9x-line)] px-1.5 py-0.5 rounded text-[var(--9x-ink)]">123456</code>
                    </p>
                    {#if hasPassword === false}
                      <p class="text-xs text-center text-[var(--9x-wait)] font-code">{t('Security risk: no password set. You will be asked to set one when logging in remotely.')}</p>
                    {/if}
                  </form>
                {:else if errorMessage}
                  <p class="gl-error" role="alert">{errorMessage}</p>
                {/if}
              </div>
            {/if}

            <!-- Telegram community link. Outside the form so it stays visible
                 in password, TOTP, set-password and error states alike. -->
            <a
              href="https://t.me/aiclub_id"
              target="_blank"
              rel="noopener noreferrer"
              class="gl-uiverse mt-4 w-full"
            >
              <span class="gl-uiverse-shine" aria-hidden="true"></span>
              <svg class="w-4 h-4 shrink-0" viewBox="0 0 24 24" fill="#26A5E4" aria-hidden="true">
                <path d="M21.8 3.2 18.1 20.3c-.3 1.1-1 1.4-2 .9l-5.4-4-2.6 2.5c-.3.3-.6.5-1.2.5l.4-5.7 9.8-8.9c.4-.4-.1-.6-.6-.3L6.6 12.6 1.5 11c-1.1-.3-1.1-1.1.2-1.6l18.6-7.2c.9-.3 1.6.2 1.5 1Z"/>
              </svg>
              <span>{t('Telegram — AICLUB')}</span>
            </a>
            <!-- Mobile: pills move under the panel; neutral line instead of the keyboard hint -->
            <p class="md:hidden font-code text-[10px] text-[var(--9x-ink)]/40 text-center mt-4 tracking-[0.14em]">
              9RouterX &middot; 9R Next Go Generation
            </p>
          </div>
      {/if}
      </div>

      {#if hasPassword !== null}
        <!-- Desktop >=1024px only: infrastructure status column -->
        <aside class="hidden lg:flex flex-col gap-2 pt-2 font-code text-[11px] text-[var(--9x-ink)]/45 shrink-0" aria-hidden="true">
          <span class="text-[var(--9x-ink)]/60 tracking-[0.14em]">9RouterX &middot; 9R Next Go Generation</span>
          <span>{t("gateway ·")} <span class="text-[var(--9x-ok)]">{t("ready")}</span></span>
          <span>{t("region · local")}</span>
          {#if version}<span>{t("version · v")}{version}</span>{/if}
        </aside>
      {/if}
    </div>
  </main>
</div>

<!--
  Glyph login styles. Scoped to this component; the tokens they read are
  defined once in web/src/index.css and rebind per theme (:root / .dark).
-->
<style>
  /*
   * Button treatment ported from uiverse.io/elijahgummer/bright-chicken-11
   * (MIT license, attribution to elijahgummer). Colours are rebound to
   * --9x-* tokens so the same treatment follows light and dark themes.
   * Hover-only effects are gated behind (hover: hover) and disabled under
   * prefers-reduced-motion so touch devices never stick in a hover state.
   */
  .gl-uiverse {
    position: relative;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    height: 2.25rem;
    padding: 0 1rem;
    max-width: 100%;
    overflow: hidden;
    border-radius: 0.375rem;
    background: var(--9x-btn);
    color: var(--9x-btn-ink);
    font-family: var(--font-code);
    font-size: 0.75rem;
    font-weight: 500;
    text-decoration: none;
    transition: background-color 0.3s var(--9x-ease);
  }
  .gl-uiverse-shine {
    position: absolute;
    right: 0;
    margin-top: -3rem;
    height: 8rem;
    width: 2rem;
    transform: translateX(3rem) rotate(12deg);
    background: white;
    opacity: 0.1;
    transition: transform 1s var(--9x-ease);
    pointer-events: none;
  }
  @media (hover: hover) {
    .gl-uiverse:hover {
      background: var(--9x-btn-hover);
      box-shadow: 0 0 0 2px var(--9x-btn), 0 0 0 4px var(--9x-ink);
    }
    .gl-uiverse:hover .gl-uiverse-shine {
      transform: translateX(-10rem) rotate(12deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .gl-uiverse, .gl-uiverse-shine { transition: none; }
    .gl-uiverse-shine { display: none; }
  }
  /* Frosted glass panel over the ASCII background */
  .gl-panel {
    background: var(--9x-glass);
    -webkit-backdrop-filter: blur(18px);
    backdrop-filter: blur(18px);
    border: 1px solid var(--9x-line);
    border-radius: 16px;
    box-shadow: var(--9x-shadow);
    padding: 24px;
  }
  @media (min-width: 768px) {
    .gl-panel {
      border-radius: 18px;
      padding: 32px;
    }
  }

  /* Pill: white-on-dark rounded chip, hairline border */
  .gl-pill {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    padding: 0 16px;
    border-radius: 999px;
    border: 1px solid var(--9x-line);
    background: var(--9x-btn);
    color: var(--9x-btn-ink);
    font-family: var(--font-code);
    font-size: 12px;
    text-decoration: none;
    transition: background-color 0.2s var(--9x-ease), transform 0.2s var(--9x-ease);
  }
  .gl-pill:hover {
    background: var(--9x-btn-hover);
  }
  @media (hover: hover) {
    .gl-pill:hover {
      transform: translateY(-1px);
      box-shadow: var(--9x-shadow-sm);
    }
  }
  .gl-pill:active {
    transform: translateY(0) scale(0.98);
  }
  .gl-pill:focus-visible {
    outline: 2px solid var(--9x-accent);
    outline-offset: 2px;
  }

  /* Input: dark surface, hairline border, mono — 16px font prevents iOS zoom.
     Depth (polish pass): a quiet inset recess at rest, and the accent halo +
     accent border on focus instead of the flat outline. */
  .gl-input {
    width: 100%;
    min-height: 44px;
    padding: 10px 12px;
    font-size: 16px;
    font-family: var(--font-code);
    color: var(--9x-ink);
    background: var(--9x-btn);
    border: 1px solid var(--9x-line);
    border-radius: 12px;
    outline: none;
    box-shadow: var(--9x-inset-rest);
    transition: border-color var(--9x-transition);
  }
  .gl-input::placeholder {
    color: color-mix(in srgb, var(--9x-ink) 65%, transparent);
  }
  /* Room for the visibility toggle inside the field */
  .gl-input-trailing {
    padding-right: 44px;
  }
  .gl-input:focus-visible {
    outline: none;
    border-color: var(--9x-accent);
    box-shadow: var(--9x-ring), var(--9x-inset-rest);
  }

  /* Primary button: btn surface, hover brightens and lifts 1px with the shadow
     growing a step; active presses it back down (transform/shadow only). */
  .gl-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    width: 100%;
    min-height: 44px;
    padding: 10px 16px;
    font-family: var(--font-headline);
    font-weight: 500;
    font-size: 14px;
    color: var(--9x-btn-ink);
    background: var(--9x-btn);
    border: 1px solid var(--9x-line);
    border-radius: 12px;
    cursor: pointer;
    transition: background-color var(--9x-transition), transform var(--9x-transition),
      box-shadow var(--9x-transition);
  }
  @media (hover: hover) {
    .gl-btn:hover:not(:disabled) {
      background: var(--9x-btn-hover);
      transform: translateY(-1px);
      box-shadow: var(--9x-shadow-md);
    }
  }
  .gl-btn:active:not(:disabled) {
    transform: translateY(0) scale(0.98);
    box-shadow: var(--9x-shadow-sm);
  }
  .gl-btn:focus-visible {
    outline: 2px solid var(--9x-accent);
    outline-offset: 2px;
  }
  .gl-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  /* Keyboard hint */
  .gl-kbd-hint {
    font-family: var(--font-code);
    font-size: 11px;
    color: color-mix(in srgb, var(--9x-ink) 65%, transparent);
    text-align: center;
  }

  /* Error: mono, small, glyph red */
  .gl-error {
    font-family: var(--font-code);
    font-size: 12px;
    color: var(--9x-err);
    overflow-wrap: anywhere;
  }

  /* Gentle shake on a failed attempt (300ms, transform only) */
  .gl-shake {
    animation: gl-shake 0.3s var(--9x-ease);
  }
  @keyframes gl-shake {
    0%, 100% { transform: translateX(0); }
    25% { transform: translateX(-4px); }
    50% { transform: translateX(4px); }
    75% { transform: translateX(-2px); }
  }
  @media (prefers-reduced-motion: reduce) {
    .gl-shake {
      animation: none;
    }
  }

  /* Mono dots spinner: three dots pulsing in sequence */
  .gl-dots {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .gl-dots i {
    width: 4px;
    height: 4px;
    border-radius: 999px;
    background: currentColor;
    animation: gl-dot-pulse 1s infinite var(--9x-ease);
  }
  .gl-dots i:nth-child(2) {
    animation-delay: 0.15s;
  }
  .gl-dots i:nth-child(3) {
    animation-delay: 0.3s;
  }
  @keyframes gl-dot-pulse {
    0%, 100% { opacity: 0.25; }
    50% { opacity: 1; }
  }
</style>
