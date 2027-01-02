<!-- 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id -->
<script lang="ts">
  import { t } from './lib/i18n.svelte'
  import { onMount } from 'svelte'
  import { Loader2 } from 'lucide-svelte'
  import {
    api,
    onUnauthorized,
    type APIKey,
    type Combo,
    type ProviderConnection,
    type ProviderNode,
    type Settings
  } from './api/client'
  import { pendingShareLinks, type ProviderShareLink } from './lib/providerShare'
  import LoginView from './components/LoginView.svelte'
  import SkillsView from './components/SkillsView.svelte'
  import FreeTierView from './components/FreeTierView.svelte'
  import WebExecView from './components/webexec/WebExecView.svelte'
  import SecurityLogView from './components/security/SecurityLogView.svelte'
  import AuditLogView from './components/security/AuditLogView.svelte'
  import Sidebar from './components/Sidebar.svelte'
  import UpdateModal from './components/UpdateModal.svelte'
  import UpdateBanner from './components/UpdateBanner.svelte'
  import type { SystemVersionInfo } from './api/client'
  import Toasts from './lib/ui/Toasts.svelte'
  import LazyView from './lib/ui/LazyView.svelte'
  import ChunkLoadError from './lib/ui/ChunkLoadError.svelte'
  import { loadView } from './lib/chunkLoad'
  import { notifications } from './lib/notifications'
  import TerminalView from './components/TerminalView.svelte'
  import TlsStealthBanner from './components/TlsStealthBanner.svelte'
  import CredentialVaultBanner from './components/CredentialVaultBanner.svelte'
  import TopBar from './components/TopBar.svelte'
  import CommandPalette from './components/CommandPalette.svelte'
  import AsciiRoutingBg from './components/AsciiRoutingBg.svelte'
  import { parseMediaProvider, parseProviderId, pathToTab, providerPath, mediaProviderPath, TAB_ROUTES, type ActiveTab, type MediaProviderRoute } from './lib/router'
  import { PROVIDER_CATALOG, loadProviderCatalog } from './lib/providers'
  import { getIconPath } from './components/connections/types'
  import { isNavHidden, NAV_ORDER, normalizeHiddenNav, normalizeNavOrder } from './lib/nav'
  import { setHiddenNavEntries } from './lib/navVisibility.svelte'
  import { loadPinnedNavEntries } from './lib/navFavorites.svelte'
  import { setDisplayCurrency } from './lib/currency.svelte'
  import { setBackgroundAnimation } from './lib/backgroundAnim.svelte'
  import { applyAnimationLevel } from './lib/displayPrefs'

  let activeTab = $state<ActiveTab>(
    typeof window !== 'undefined' ? pathToTab(window.location.pathname) : 'endpoint'
  )
  let connections = $state<ProviderConnection[]>([])
  let providerNodes = $state<ProviderNode[]>([])
  let combos = $state<Combo[]>([])
  let apiKeys = $state<APIKey[]>([])
  let settings = $state<Settings>({})
  // True once the boot fetch has resolved, so the visibility guard can tell
  // "this deployment stores no hide list" from "the list has not arrived yet".
  let settingsLoaded = $state(false)

  // Feature Visibility: the entries the operator hid, and the arrangement they
  // moved them into. The sidebar and this guard read the same settings
  // (web/src/lib/nav.ts).
  let hiddenNav = $derived(normalizeHiddenNav(settings.navVisibility))
  let navOrder = $derived(normalizeNavOrder(settings.navVisibility))

  // Mirror the list for the components that read it outside the settings flow
  // (the API-key editor drops its Plan field with the entry).
  $effect(() => setHiddenNavEntries(hiddenNav))
  // The pinned entries are a per-operator localStorage preference, read once
  // against this build's ids so an entry removed from nav.ts leaves no pin
  // that renders nothing.
  $effect(() => loadPinnedNavEntries(NAV_ORDER))

  // A hidden tab must not stay reachable by its own URL: the panel promises the
  // entry is gone, and a bookmark or a back navigation would otherwise reopen
  // it. Endpoint & Key is never hideable, so the redirect always terminates.
  //
  // The guard waits for the boot fetch: until it resolves `settings` is empty,
  // so the fallback list would bounce a deep link to an entry the operator has
  // since made visible.
  $effect(() => {
    if (!settingsLoaded) return
    if (isNavHidden(activeTab, hiddenNav)) {
      navigate('endpoint', true)
    }
  })

  let isLoading = $state(true)
  let isAuthChecking = $state(true)
  let isAuthenticatedState = $state(false)
  // A share link waiting to be reviewed, and the import surface that fills it.
  // The receiver modal is the only place a link is confirmed and written.
  let pendingAddLinks = $state<ProviderShareLink[]>([])
  let isImportOpen = $state(false)
  let isFreeProvidersOpen = $state(false)
  let requireLogin = $state(false)

  // N13: the first-run setup card renders itself and decides from the
  // onboarding status whether to show; the flag only controls the chunk load.
  let showOnboarding = $state(true)
  // Set by onLogout and consumed by the LoginView mount: without it, an
  // open-dashboard install (requireLogin=false) auto-resumes the session the
  // moment the login view mounts, undoing the logout redirect.
  let justLoggedOut = $state(false)
  let isCreateComboOpen = $state(false)
  let isMobileMenuOpen = $state(false)
  // The global search palette. Ctrl+K / Cmd+K anywhere in the dashboard opens
  // it, which is why the listener lives here rather than in a component that
  // would have to be mounted first.
  let isPaletteOpen = $state(false)
  let selectedProviderId = $state<string | null>(
    typeof window !== 'undefined' ? parseProviderId(window.location.pathname) : null
  )
  let selectedMedia = $state<MediaProviderRoute | null>(
    typeof window !== 'undefined' ? parseMediaProvider(window.location.pathname) : null
  )
  // OAuth callback tab (provider redirect target): standalone page, no login
  // gate — it only hands the code over to the dashboard tab via storage.
  let isOAuthCallback = $state(
    typeof window !== 'undefined' && window.location.pathname.replace(/\/+$/, '') === '/callback'
  )

  function navigate(tab: ActiveTab, replace = false, providerId?: string | null) {
    activeTab = tab
    selectedMedia = null
    if (tab === 'connections') {
      selectedProviderId = providerId || null
      const path = providerId ? providerPath(providerId) : TAB_ROUTES.connections
      if (typeof window !== 'undefined' && window.location.pathname !== path) {
        const snapshot = { tab, providerId: providerId ?? null }
        if (replace) {
          window.history.replaceState(snapshot, '', path)
        } else {
          window.history.pushState(snapshot, '', path)
        }
      }
      return
    }
    selectedProviderId = null
    const path = TAB_ROUTES[tab]
    if (typeof window !== 'undefined' && window.location.pathname !== path) {
      const snapshot = { tab }
      if (replace) {
        window.history.replaceState(snapshot, '', path)
      } else {
        window.history.pushState(snapshot, '', path)
      }
    }
  }

  function navigateMediaProvider(kind: string, providerId: string, replace = false) {
    const path = mediaProviderPath(kind, providerId)
    activeTab = pathToTab(path)
    selectedMedia = { kind, providerId }
    selectedProviderId = null
    if (typeof window !== 'undefined' && window.location.pathname !== path) {
      const snapshot = { tab: activeTab, mediaKind: kind, mediaProviderId: providerId }
      if (replace) {
        window.history.replaceState(snapshot, '', path)
      } else {
        window.history.pushState(snapshot, '', path)
      }
    }
  }

  async function loadData() {
    // The provider catalog is the one input no provider view can render without:
    // every card reads its icon, colour and category from it. It is fetched
    // here, inside the authenticated branch, rather than at module scope,
    // because an unauthenticated fetch answers 401 and leaves the catalog empty
    // for the whole session — the login page does not need it, and a fresh
    // install would render an error where the login form belongs.
    try {
      await loadProviderCatalog()
    } catch (err) {
      console.error('provider catalog failed to load', err)
    }
    try {
      const [connsRes, nodesRes, combosRes, keysRes, settingsRes] = await Promise.all([
        api.getConnections().catch(() => []),
        api.getProviderNodes().catch(() => []),
        api.getCombos().catch(() => []),
        api.getApiKeys().catch(() => []),
        api.getSettings().catch(() => ({})),
      ])
      connections = connsRes
      providerNodes = nodesRes
      combos = combosRes
      apiKeys = keysRes
      settings = settingsRes
      // Every cost surface reads the display currency from the store, so it is
      // pushed in wherever the settings land.
      const settingsObj = settingsRes as Settings
      setDisplayCurrency(settingsObj.displayCurrency ?? null)
      setBackgroundAnimation(settingsObj.backgroundAnimation ?? true)
    } finally {
      settingsLoaded = true
      isLoading = false
    }
  }

  async function checkAuth() {
    try {
      const authStatus = await api.checkRequireLogin()
      requireLogin = !!authStatus.requireLogin
      if (requireLogin) {
        // When login is required, only the server-verified session cookie is authoritative.
        isAuthenticatedState = !!authStatus.authenticated
        if (!isAuthenticatedState) {
          sessionStorage.removeItem('9routerx_auth')
          localStorage.removeItem('9routerx_auth')
        }
      } else {
        isAuthenticatedState = true
      }
    } catch {
      requireLogin = false
      isAuthenticatedState = true
    } finally {
      isAuthChecking = false
    }
  }

  onMount(() => {
    applyAnimationLevel()
    // A share link is read from the fragment on mount, and from the login stash
    // when the redirect to /login lost it. sessionStorage, not localStorage: a
    // pending link must not outlive the tab it was opened in.
    const stashed = sessionStorage.getItem('9routerx_pending_add')
    if (stashed) sessionStorage.removeItem('9routerx_pending_add')
    // A malformed link is ignored instead of thrown: an exception here would
    // abort the mount before checkAuth, leaving the spinner up forever.
    pendingAddLinks = pendingShareLinks(stashed || window.location.hash)
    // ?import=1 opens the paste surface directly. It is stashed for the same
    // reason the fragment is: navigate('login', true) drops the query string, so
    // an operator who arrives unauthenticated would otherwise land on the
    // dashboard instead of the paste surface.
    if (new URLSearchParams(window.location.search).get('import') === '1') {
      sessionStorage.setItem('9routerx_pending_import', '1')
    }
    if (sessionStorage.getItem('9routerx_pending_import') === '1') {
      sessionStorage.removeItem('9routerx_pending_import')
      isImportOpen = true
    }
    // Ctrl+K / Cmd+K opens the search palette from anywhere in the dashboard.
    // The guard on the modifier is what keeps a bare "k" from opening it while
    // the operator types in a field.
    function handlePaletteShortcut(event: KeyboardEvent) {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        isPaletteOpen = !isPaletteOpen
      }
    }
    window.addEventListener('keydown', handlePaletteShortcut)
    const unsubscribeUnauthorized = onUnauthorized(() => {
      isAuthenticatedState = false
      requireLogin = true
      if (activeTab !== 'login') {
        navigate('login', true)
      }
    })

    checkAuth().then(() => {
      if (requireLogin && !isAuthenticatedState) {
        if (activeTab !== 'login') {
          navigate('login', true)
        }
      } else {
        if (activeTab === 'login') {
          navigate('endpoint', true)
        }
        loadData()
      }
    })

    const rawPath = window.location.pathname.replace(/\/+$/, '') || '/'
    if (isAuthenticatedState && (rawPath === '/' || rawPath === '/dashboard')) {
      window.history.replaceState({ tab: activeTab }, '', TAB_ROUTES[activeTab])
    }

    function handlePopState() {
      activeTab = pathToTab(window.location.pathname)
      selectedProviderId = parseProviderId(window.location.pathname)
      selectedMedia = parseMediaProvider(window.location.pathname)
    }
    window.addEventListener('popstate', handlePopState)

    // Tabs whose own content is drawn from `connections` / `providerNodes`.
    // Every other tab (Usage, Quota, Token Saver, Settings, …) renders
    // nothing from these lists, so the poll below would be re-fetching 28 KB
    // every ten seconds for a page that cannot change.
    const READS_CONNECTIONS: ActiveTab[] = [
      'endpoint',
      'connections',
      'combos',
      'proxy-pools',
      'media-embedding',
      'media-image',
      'media-tts',
      'media-stt',
      'media-video',
      'media-systemone',
      'media-web',
    ]
    const interval = setInterval(async () => {
      if (typeof document !== 'undefined' && document.hidden) return
      if (requireLogin && !isAuthenticatedState) return
      // A tab that does not draw these lists gets them from the navigation
      // that leaves it: `loadData()` runs on the way in, so the poll only has
      // to keep an already-visible list fresh.
      if (!READS_CONNECTIONS.includes(activeTab)) return
      try {
        const [connsRes, nodesRes] = await Promise.all([
          api.getConnections().catch(() => null),
          api.getProviderNodes().catch(() => null)
        ])
        if (connsRes) connections = connsRes
        if (nodesRes) providerNodes = nodesRes
      } catch {
        // silent refresh error
      }
    }, 10000)

    return () => {
      clearInterval(interval)
      window.removeEventListener('popstate', handlePopState)
      window.removeEventListener('keydown', handlePaletteShortcut)
      unsubscribeUnauthorized()
    }
  })

  let activeConnectionsCount = $derived(connections.filter((c) => c.isActive === 1).length)
  // Connections whose last probe or request failed. `lastError` is what the
  // detail page reads, so the badge counts the same thing the operator would
  // see there rather than a second opinion about health.
  let failingConnections = $derived(
    connections.filter((c) => c.isActive === 1 && !!c.lastError).length
  )
  let selectedMediaCatalogItem = $derived.by(() => {
    // On a direct reload the header reads this before the catalog is populated.
    // The catalog is a plain array, so track the end of the initial load.
    if (isLoading || !selectedMedia) return null
    return PROVIDER_CATALOG.find((p) => p.id === selectedMedia!.providerId) || null
  })
  let selectedProviderMeta = $derived.by(() => {
    if (selectedMedia && selectedMediaCatalogItem) {
      return {
        id: selectedMedia.providerId,
        name: selectedMediaCatalogItem.name || selectedMedia.providerId,
        icon: getIconPath(selectedMedia.providerId)
      }
    }
    if (activeTab !== 'connections' || !selectedProviderId) return null
    const node = providerNodes.find((n) => n.id === selectedProviderId)
    const cat = PROVIDER_CATALOG.find((p) => p.id === selectedProviderId)
    return {
      id: selectedProviderId,
      name: node?.name || cat?.name || selectedProviderId,
      icon: getIconPath(selectedProviderId, node?.apiType)
    }
  })
  const pageMeta: Record<ActiveTab, { title: string; description: string }> = {
    login: { title: 'Login', description: 'Authenticate to access 9RouterX' },
    endpoint: { title: 'Endpoint & Key', description: 'API endpoint and key configuration' },
    connections: { title: 'Providers & Endpoints', description: 'Manage your AI provider connections' },
    combos: { title: 'Combo & Routing', description: 'Model combos and failover strategies' },
    'media-video': { title: 'Media · Video', description: 'Video generation providers' },
    keys: { title: 'API Keys', description: 'API keys and access policies' },
    // The two moved tabs are sections of the Usage page, so the TopBar keeps
    // the Usage title and the section's own header below it names the section.
    'usage-cache': { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    'usage-compression': { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    analytics: { title: 'Usage & Analytics', description: 'Monitor your API usage, token consumption, and request logs' },
    quota: { title: 'Quota Tracker', description: 'Track and manage your API quota limits' },
    'token-saver': { title: 'Token Saver', description: 'Compress prompts and outputs to save tokens' },
    'cli-tools': { title: 'CLI Tools', description: 'Configure CLI tools and API keys' },
    'media-embedding': { title: 'Embedding Models', description: 'Vector embeddings and semantic retrieval' },
    'media-image': { title: 'Text to Image', description: 'Image generation and transformation models' },
    'media-tts': { title: 'Text to Speech', description: 'Voice synthesis and audio generation models' },
    'media-stt': { title: 'Speech to Text', description: 'Audio transcription and speech recognition models' },
    'media-systemone': { title: 'System One', description: 'Structured state evaluation models' },
    'media-web': { title: 'Web Fetch & Search', description: 'Configure web search and scrape tools' },
    'proxy-pools': { title: 'Proxy Pools', description: 'Manage your proxy pool configurations' },
    skills: { title: 'Agent Skills', description: 'Copy a link and paste to your AI to use 9RouterX — no install needed' },
    'console-log': { title: 'Console Log', description: 'Live server console output' },
    terminal: { title: 'Console Log', description: 'Live server console output' },
    settings: { title: 'Settings', description: 'Manage your preferences and configuration' },
    security: {
      title: 'Security',
      description: 'Encrypt provider credentials at rest, and scan prompts for personal data and injection attempts before they leave the gateway',
    },
    'security-log': {
      title: 'Security Log',
      description: 'Review authentication attempts, probe signatures, and access refusals',
    },
    'audit-log': {
      title: 'Audit Log',
      description: 'Compliance trail of dashboard mutations — who changed what, and when',
    },
    plans: { title: 'Plans', description: 'Per-key quota plans and policy resolution' },
    jailbreak: { title: 'Persona', description: 'Per-model system-prompt injection and Gemini safety bypass' },
    'free-tier': {
      title: 'Free Tier',
      description: 'Curated catalog of provider free tiers, with terms-of-service notes',
    },
    webexec: {
      title: 'Web Executors',
      description: 'Browser-session replay pool — ships OFF, may conflict with provider terms',
    },
    sessions: {
      title: 'Sessions',
      description: 'Stored web sessions and the memories distilled from them — metadata only, never the session material',
    },
    webhooks: {
      title: 'Webhooks',
      description: 'Push destinations for gateway notifications — quota, expired keys, security alerts',
    },
  }

  let isUpdateModalOpen = $state(false)
  let systemUpdateInfo = $state<SystemVersionInfo | null>(null)
  let systemVersion = $state(typeof __APP_VERSION__ !== 'undefined' ? __APP_VERSION__ : '')
</script>

<!-- Escape closes the mobile drawer from anywhere: the drawer is opened by a
     pointer press, so nothing inside it holds focus, and a keydown on the
     backdrop itself would never run. -->
<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && isMobileMenuOpen) isMobileMenuOpen = false
  }}
/>

{#if isOAuthCallback}
  {#await loadView(() => import('./components/connections/OAuthCallbackView.svelte'))}
    <div class="min-h-screen flex items-center justify-center bg-bg">
      <Loader2 class="w-6 h-6 animate-spin text-brand-500" aria-hidden="true" />
    </div>
  {:then mod}
    <mod.default />
  {:catch error}
    <ChunkLoadError {error} minHeight="min-h-screen" />
  {/await}
{:else if isAuthChecking}
  <div class="min-h-screen flex items-center justify-center bg-bg p-4">
    <div class="text-center">
      <div class="inline-block animate-spin rounded-full h-8 w-8 border-b-2 border-primary"></div>
      <p class="text-text-muted mt-4">{t('Loading...')}</p>
    </div>
  </div>
{:else if (requireLogin && !isAuthenticatedState) || activeTab === 'login'}
  <LoginView
    autoResume={!justLoggedOut}
    onSuccess={() => {
      isAuthenticatedState = true
      justLoggedOut = false
      loadData()
      if (activeTab === 'login') {
        navigate('endpoint')
      }
    }}
  />
{:else}
  <div class="flex h-screen w-full overflow-hidden bg-bg text-text-main font-body transition-colors duration-300">
    <Toasts />
    {#if isImportOpen}
      {#await loadView(() => import('./components/connections/ImportProviderModal.svelte'))}
        <span></span>
      {:then mod}
      <mod.default
        isOpen
        onClose={() => {
          isImportOpen = false
          // Drop ?import=1 so a reload does not reopen the modal.
          if (typeof window !== 'undefined' && window.location.search.includes('import=1')) {
            const url = new URL(window.location.href)
            url.searchParams.delete('import')
            window.history.replaceState({ tab: activeTab }, '', url.pathname + url.hash)
          }
        }}
        onImport={(links) => {
          isImportOpen = false
          pendingAddLinks = links
        }}
      />
      {:catch error}
        <ChunkLoadError {error} minHeight="min-h-[20vh]" />
      {/await}
    {/if}
    {#if pendingAddLinks.length}
      {#await loadView(() => import('./components/connections/AddProviderFromLinkModal.svelte'))}
        <span></span>
      {:then mod}
      <mod.default
        isOpen
        links={pendingAddLinks}
        onClose={() => (pendingAddLinks = [])}
        onDone={(prov, added, skipped) => {
          pendingAddLinks = []
          loadData()
          navigate('connections', false, prov)
          if (added > 0 || skipped > 0) {
            notifications.success(`${added} model(s) added to ${prov}${skipped ? `, ${skipped} skipped` : ''}`)
          } else {
            notifications.success(`Provider ${prov} added`)
          }
        }}
      />
      {:catch error}
        <ChunkLoadError {error} minHeight="min-h-[20vh]" />
      {/await}
    {/if}
    {#if isFreeProvidersOpen}
      {#await loadView(() => import('./components/connections/FreeProvidersModal.svelte'))}
        <span></span>
      {:then mod}
      <mod.default
        isOpen
        onClose={() => (isFreeProvidersOpen = false)}
        onSelectBuiltIn={(providerId) => {
          isFreeProvidersOpen = false
          navigate('connections', false, providerId)
        }}
        onAddProvider={(link) => {
          isFreeProvidersOpen = false
          pendingAddLinks = [link]
        }}
      />
      {:catch error}
        <ChunkLoadError {error} minHeight="min-h-[20vh]" />
      {/await}
    {/if}
    <!-- C2: skip link — first focusable element, jumps past the sidebar to
         the main content column. Visually hidden until focused. -->
    <a
      href="#main-content"
      class="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-[100] focus:rounded-lg focus:bg-brand-600 focus:px-4 focus:py-2 focus:text-white focus:text-sm focus:font-medium"
    >{t('Skip to main content')}</a>
    <!-- Mobile sidebar drawer backdrop. Escape closes the drawer from a
         <svelte:window> handler below: the backdrop div is never focused, so
         an onkeydown on it was dead wiring and the key did nothing. -->
    {#if isMobileMenuOpen}
      <div
        class="fixed inset-0 z-40 bg-black/50 backdrop-blur-sm md:hidden"
        onclick={() => (isMobileMenuOpen = false)}
        role="button"
        tabindex="-1"
        aria-label={t('Close menu backdrop')}
      ></div>
    {/if}

    <!-- Left Sidebar -->
    <!-- z-50 is the mobile drawer's layer, above its backdrop at z-40. On
         desktop the wrapper returns to normal flow (lg:static), and an index
         there made it a sibling stacking context above the content column:
         every dialog opened inside <main> painted underneath the sidebar and
         lost its left edge (issue #729). lg:z-auto drops the index exactly
         where the drawer becomes the static column. -->
    <div
      class="fixed inset-y-0 left-0 z-50 md:static md:z-auto transition-transform duration-250 transform md:transform-none {isMobileMenuOpen
        ? 'translate-x-0'
        : '-translate-x-full md:translate-x-0 pointer-events-none md:pointer-events-auto'}"
    >
      <Sidebar
        bind:activeTab
        navigate={(tab, replace) => {
          navigate(tab, replace, null)
        }}
        activeConnections={activeConnectionsCount}
        totalConnections={connections.length}
        comboCount={combos.length}
        apiKeyCount={apiKeys.length}
        failingConnections={failingConnections}
        onClose={() => (isMobileMenuOpen = false)}
        bind:showUpdateModal={isUpdateModalOpen}
        bind:updateInfo={systemUpdateInfo}
        hiddenNav={hiddenNav}
        navOrder={navOrder}
      />
    </div>

    <!-- Global Update Modal & Disconnected Overlay outside of transform containers -->
    <UpdateModal
      bind:isOpen={isUpdateModalOpen}
      updateInfo={systemUpdateInfo}
      currentVersion={systemVersion}
    />
    <!-- Global search: Ctrl+K / Cmd+K, or the button in the top bar. -->
    <CommandPalette
      bind:isOpen={isPaletteOpen}
      onClose={() => (isPaletteOpen = false)}
      onNavigate={(route) => {
        // The palette hands back a route, not a tab: a model row points at the
        // endpoint page and a provider row at the providers page, so the route
        // is the only thing every row has in common.
        window.history.pushState({}, '', route)
        activeTab = pathToTab(route)
        selectedProviderId = parseProviderId(route)
        selectedMedia = parseMediaProvider(route)
      }}
    />

    <!-- Main Viewport (TopBar + Scrollable Canvas) -->
    <div class="flex-1 flex flex-col min-w-0 h-full relative isolate">
      <!-- FASE UI-GLEPH: ASCII routing-topology canvas behind everything.
           First child, -z-10 inside the isolated viewport: it paints below
           the landing-grid overlay below it in DOM order (same z-index, grid
           wins by order) and below all content; the dashboard's glass panels
           backdrop-blur it through the transparent canvas. -->
      <div class="absolute inset-0 -z-10 pointer-events-none" aria-hidden="true">
        <AsciiRoutingBg />
      </div>
      <!-- Faint grid background (upstream landing-grid) -->
      <div class="landing-grid absolute inset-0 pointer-events-none -z-10" aria-hidden="true"></div>

      <TopBar
        {activeTab}
        pageTitle={t(pageMeta[activeTab]?.title || '')}
        pageDescription={t(pageMeta[activeTab]?.description || '')}
        selectedProvider={selectedProviderMeta}
        onBackToProviders={() => navigate('connections', false, null)}
        onMenuClick={() => (isMobileMenuOpen = !isMobileMenuOpen)}
        onLogout={() => {
          isAuthenticatedState = false
          justLoggedOut = true
          navigate('login')
        }}
        onOpenSearch={() => (isPaletteOpen = true)}
      />

      <!-- FASE 10.7: the TLS stealth compliance notice. Mandatory while the
           flag is on; renders nothing otherwise. -->
      <div class="px-6 lg:px-10 pt-4">
        <TlsStealthBanner />
      </div>

      <!-- Credential-vault state: without ROUTER_MASTER_KEY, provider
           credentials and browser sessions sit in the database unencrypted.
           Renders nothing while the vault is enabled or the read fails. -->
      <div class="px-6 lg:px-10 pt-4">
        <CredentialVaultBanner />
      </div>

      <!-- TASK updater-A: the "new version available" banner. One check per
           dashboard session, served from the engine cache; below the TopBar,
           above the content, dismissal is client-side. -->
      <div class="px-6 lg:px-10 pt-4">
        <UpdateBanner />
      </div>

      <main id="main-content" tabindex="-1" class="flex-1 overflow-y-auto custom-scrollbar p-6 lg:p-10">
        <div class="max-w-[1200px] mx-auto">
          {#if isLoading}
            <div class="flex flex-col items-center justify-center h-[70vh] gap-3 text-text-muted">
              <Loader2 class="w-7 h-7 animate-spin text-brand-500" />
              <span class="font-code text-xs">{t('Connecting to 9RouterX Localhost Gateway (:20128)...')}</span>
            </div>
          {:else}
            {#if showOnboarding && activeTab === 'endpoint'}
              {#await loadView(() => import('./components/OnboardingWizard.svelte'))}
                <div class="rounded-xl border border-border p-4 mb-6 animate-pulse h-24" aria-hidden="true"></div>
              {:then mod}
                <mod.default />
              {:catch error}
                <ChunkLoadError {error} minHeight="min-h-[20vh]" />
              {/await}
            {/if}
            {#if activeTab === 'endpoint'}
              <LazyView load={() => import('./components/EndpointView.svelte')} {apiKeys} {settings} onRefresh={loadData} navigate={(tab: ActiveTab) => navigate(tab)} />
            {:else if activeTab === 'connections'}
              {#await loadView(() => import('./components/connections/ConnectionsView.svelte'))}
                <div class="flex min-h-[60vh] items-center justify-center text-text-muted">
                  <Loader2 class="w-6 h-6 animate-spin text-brand-500" aria-hidden="true" />
                </div>
              {:then mod}
                {@const View = mod.default}
                <View
                  {connections}
                  {providerNodes}
                  onRefresh={loadData}
                  bind:selectedProviderId
                  onSelectProvider={(id) => navigate('connections', false, id)}
                  onBackToOverview={() => navigate('connections', false, null)}
                  onImport={() => (isImportOpen = true)}
                  onBrowseFreeProviders={() => (isFreeProvidersOpen = true)}
                />
              {:catch error}
                <ChunkLoadError {error} minHeight="min-h-[60vh]" />
              {/await}
            {:else if activeTab === 'combos'}
              {#await loadView(() => import('./components/combos/CombosView.svelte'))}
                <div class="flex min-h-[60vh] items-center justify-center text-text-muted">
                  <Loader2 class="w-6 h-6 animate-spin text-brand-500" aria-hidden="true" />
                </div>
              {:then mod}
                {@const View = mod.default}
                <View {combos} {connections} {providerNodes} onRefresh={loadData} bind:isCreatingOpen={isCreateComboOpen} />
              {:catch error}
                <ChunkLoadError {error} minHeight="min-h-[60vh]" />
              {/await}
            {:else if activeTab === 'analytics' || activeTab === 'usage-cache' || activeTab === 'usage-compression'}
              <!-- Cache and Compression Analytics are Usage sections (#200);
                   AnalyticsView renders all four sections under one header. -->
              <LazyView load={() => import('./components/analytics/AnalyticsView.svelte')} {connections} {providerNodes} tab={activeTab} onNavigate={(next: ActiveTab) => navigate(next)} />
            {:else if activeTab === 'quota'}
              <LazyView load={() => import('./components/QuotaTrackerView.svelte')} {connections} />
            {:else if activeTab === 'token-saver'}
              <LazyView load={() => import('./components/TokenSaverView.svelte')} {settings} onRefresh={loadData} />
            {:else if activeTab === 'cli-tools'}
              <LazyView load={() => import('./components/CliToolsView.svelte')} {apiKeys} onRefresh={loadData} />
            {:else if activeTab === 'media-embedding'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind="embedding" {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-embedding')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="embedding" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-image'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind="image" {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-image')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="image" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-tts'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind="tts" {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-tts')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="tts" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-stt'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind="stt" {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-stt')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="stt" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-video'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind="video" {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-video')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="video" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-systemone'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind={selectedMedia.kind as any} {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-systemone')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaKindView.svelte')} kind="systemone" {connections} {apiKeys} {settings} {combos} onRefresh={loadData} onSelectProvider={(k: string, id: string) => navigateMediaProvider(k, id)} />
              {/if}
            {:else if activeTab === 'media-web'}
              {#if selectedMedia && selectedMediaCatalogItem}
                <LazyView load={() => import('./components/media/MediaProviderDetail.svelte')} provider={selectedMediaCatalogItem} kind={selectedMedia.kind as any} {connections} {apiKeys} {settings} onBack={() => {
                  selectedMedia = null
                  navigate('media-web')
                }} onRefresh={loadData} />
              {:else}
                <LazyView load={() => import('./components/media/MediaWebView.svelte')} {connections} {combos} onRefresh={loadData} onSelectProvider={(kind: string, id: string) => navigateMediaProvider(kind, id)} />
              {/if}
            {:else if activeTab === 'proxy-pools'}
              <LazyView load={() => import('./components/ProxyPoolsView.svelte')} />
            {:else if activeTab === 'skills'}
              <SkillsView />
            {:else if activeTab === 'console-log' || activeTab === 'terminal'}
              <TerminalView />
            {:else if activeTab === 'settings'}
              <LazyView load={() => import('./components/ProfileSettingsView.svelte')} {settings} onRefresh={loadData} />
            {:else if activeTab === 'security'}
              <LazyView load={() => import('./components/security/SecurityPanel.svelte')} />
            {:else if activeTab === 'security-log'}
              <SecurityLogView />
            {:else if activeTab === 'audit-log'}
              <AuditLogView />
            {:else if activeTab === 'plans'}
              <LazyView load={() => import('./components/plans/PlansView.svelte')} />
            {:else if activeTab === 'jailbreak'}
              <LazyView load={() => import('./components/JailbreakView.svelte')} />
            {:else if activeTab === 'free-tier'}
              <FreeTierView />
            {:else if activeTab === 'webexec'}
              <WebExecView />
            {:else if activeTab === 'sessions'}
              <LazyView load={() => import('./components/sessions/SessionsView.svelte')} />
            {:else if activeTab === 'webhooks'}
              <LazyView load={() => import('./components/notifications/WebhookTargetsView.svelte')} />
            {/if}
            <!-- FASE UI-GLEPH: the tagline the rebrand had to keep, one mono
                 line at the foot of every dashboard page (spec §4). -->
            <footer class="mt-10 border-t border-[var(--app-border)] pt-4 pb-2 text-center">
              <span class="font-code text-[10px] tracking-[0.18em] text-[var(--app-text-subtle)]">{t('9RouterX — 9R Next Go Generation')}</span>
            </footer>
          {/if}
        </div>
      </main>
    </div>
  </div>
{/if}
