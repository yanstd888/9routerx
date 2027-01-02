// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
export interface DatabaseStats {
  databaseSizeBytes: number
  reclaimableBytes: number
  requestDetailsCount: number
  usageHistoryCount: number
  usageHistoryOldestTimestamp?: string
  usageHistoryNewestTimestamp?: string
}

export interface PruneUsageResult {
  success: boolean
  dryRun: boolean
  wouldDelete?: number
  pruned?: number
  carriedTokens?: number
  cutoff: string
}
// Typed API client for the 9RouterX native dashboard

export interface ProviderConnection {
  id: string
  provider: string
  authType: string
  name: string | null
  email: string | null
  priority: number | null
  isActive: number // 1 or 0
  /** Credential-failure marking from the auto-prune path (F13). */
  disabledReason?: string
  disabledAt?: string
  data: string // JSON string
  createdAt: string
  updatedAt: string
  /** Masked hint of the stored credential; the raw secret is never listed. */
  apiKeyMasked?: string
  /** RFC3339 UTC — connection is rate-limit-locked and skipped until then. */
  rateLimitedUntil?: string
  /** RFC3339 UTC — OAuth credential is locked and skipped until then. */
  oauthLockedUntil?: string
  testStatus?: string | null
  lastError?: string | null
  lastErrorModel?: string | null
  lastErrorSource?: 'chat' | null
  displayName?: string | null
  assignedModel?: string | null
  providerSpecificData?: { assignedModel?: string | null; [key: string]: unknown }
  /** Weighted scheduling weight (B8): 0 = excluded, absent = egalitarian. */
  scheduleWeight?: number | null
}

export interface ComboModelTestResult {
  ok: boolean
  skipped?: boolean
  latencyMs: number
  error?: string
  note?: string
  status?: number
}

/** Per-member health status GET /api/combos derives from connection rows. */
export type ComboMemberHealthStatus =
  | 'ok'
  | 'cooldown'
  | 'error'
  | 'disabled'
  | 'no-connection'
  | 'nested-combo'
  | 'unknown'

/** One combo member's derived health snapshot (never stored server-side). */
export interface ComboMemberHealth {
  member: string
  provider?: string
  model?: string
  status: ComboMemberHealthStatus
  lastError?: string
  /** RFC3339 — when the last error was recorded. */
  lastAt?: string
  /** RFC3339 — cooldown/lock recovery time, when cooling down. */
  until?: string
}

export interface Combo {
  id: string
  name: string
  kind: string | null
  models: string // JSON array string
  strategy: string
  createdAt: string
  updatedAt: string
  /** Raw JSON of the combo's smart rules. Absent means the combo has none. */
  matchRules?: string
  /** Derived server-side: the members the rules currently own. */
  autoMembers?: string[]
  /** Derived server-side: per-member last known state, in ladder order. */
  memberHealth?: ComboMemberHealth[]
  /** N3 spending ceiling in USD micros; absent/0 = unbounded. */
  budgetLimitMicros?: number
  /** Budget window the ceiling is measured over. */
  budgetPeriod?: string
}

/** One operator-minted dashboard access token (N5 RBAC). The plaintext is
 * shown once at mint time and never stored in a form the list can read. */
export interface DashboardToken {
  id: string
  name: string
  scope: 'admin' | 'write' | 'read'
  createdAt: string
  lastUsedAt?: string
  revokedAt?: string
}

/** One smart-select rule: a pattern plus the membership it currently owns. */
export interface SmartRule {
  id: string
  pattern: string
  mode: 'glob' | 'keyword' | 'regex'
  effect: 'include' | 'exclude'
  enabled: boolean
  /** 0 means unlimited. */
  maxMembers: number
  allKinds: boolean
  resolved?: string[]
  excluded?: string[]
}

/** What one rule would contribute, as the preview endpoint reports it. */
export interface SmartRulePreview {
  id: string
  matched: number
  applied: number
  capped: boolean
}

/** The dry run of a rule list against the live model set. */
export interface ComboRulesPreview {
  combo: string
  candidates: number
  models: string[]
  added: string[]
  removed: string[]
  rules: SmartRulePreview[]
}
/** Resolved server-side capabilities for one catalog model. */
export interface ModelCaps {
  vision: boolean
  search: boolean
  reasoning: boolean
  /** Uncensored / unrestricted — accepts prompts a filtered model refuses. */
  jailbreak: boolean
  contextWindow: number
  maxOutput: number
  /** Selectable thinking levels, or empty for a model without reasoning. */
  thinkingLevels: string[]
  free?: boolean
}

/**
 * A model the gateway has confirmed is gone upstream.
 *
 * `status` is "gone" when a live request drew an HTTP 410 naming the model,
 * and "retired" when a catalogue sync found it absent from a complete list.
 */
export interface ModelDeprecation {
  provider: string
  model: string
  status: 'gone' | 'retired' | ''
  message?: string
  /** The upstream's own replacement, when it named one. */
  successor?: string
  detectedAt?: string
}

/** Deprecations keyed "<provider>/<model>" — the same key a combo entry uses. */
export type ModelDeprecationMap = Record<string, ModelDeprecation>

export interface APIKey {
  id: string
  /**
   * The stored secret. Empty for a caller authenticated with an engine client
   * key, and for rows created before #199, whose plaintext was hashed away and
   * cannot be recovered — the UI falls back to `keyDisplay` in both cases.
   */
  key: string
  /**
   * True only while the row still holds a plaintext secret the dashboard may
   * reveal. Keys issued by this build store a hash, so they are not revealable:
   * the value is shown once at create/rotate and never again.
   */
  revealable?: boolean
  name: string | null
  machineId: string | null
  isActive: number
  createdAt: string
  /** Masked secret, same length as the key itself, e.g. `sk-6••008f`. Always present. */
  keyDisplay?: string
  /** Rate limits. 0 means unlimited. */
  rateLimitRpm?: number
  rateLimitTpm?: number
  rateLimitConcurrency?: number
  /** Lifetime prompt+completion token budget. 0 means unlimited. */
  tokenQuota?: number
  /** Spend recorded against tokenQuota since the budget was last reset (#365). */
  usedTokens?: number
  /** How long a request waits for a free concurrency slot, in ms. 0 uses the server default. */
  queueTimeoutMs?: number
  /** RFC3339 UTC. Empty means the key never expires. */
  expiresAt?: string
  lastUsedAt?: string
  usedCount?: number
  /** Free-form JSON object, e.g. { customerId, priceCents }. */
  metadata?: string
  /** Plan template this key inherits from. Empty means no plan. */
  planId?: string
  /** serenhope per-key governance (port(serenhope)). USD per UTC day; 0 = unlimited. */
  dailyCostLimit?: number
  /** Spend accumulated on costDay (UTC YYYY-MM-DD). A stale stamp reads as zero. */
  costSpent?: number
  costDay?: string
  /** JSON array of IP/CIDR entries. Empty allows every address. */
  ipWhitelist?: string
  /** Per-key system prompt, injected on the client's wire format. Empty disables. */
  systemPrompt?: string
  /** JSON object of endpoint permissions. Empty allows every family. */
  permissions?: string
  /** Requests per interval. 0 = unlimited. */
  requestLimit?: number
  usedRequests?: number
  /** Window length in minutes. 0 makes the cap lifetime. */
  requestResetInterval?: number
  /** RFC3339 stamp of the request window's start. Empty means none opened yet. */
  requestResetAt?: string
}

export interface APIKeyPolicy {
  rateLimitRpm?: number
  rateLimitTpm?: number
  rateLimitConcurrency?: number
  /** Lifetime token budget. 0 means unlimited. */
  tokenQuota?: number
  /** Concurrency queue timeout in ms. 0 uses the server default. */
  queueTimeoutMs?: number
  expiresAt?: string
  metadata?: string
  /** Renames the key. An empty string clears the stored name. */
  name?: string
  /** Plan template to inherit. An empty string detaches the key. */
  planId?: string
  /** serenhope per-key governance (port(serenhope)). Omitted fields stay as stored. */
  dailyCostLimit?: number
  /** JSON array of IP/CIDR entries. An empty string allows every address. */
  ipWhitelist?: string
  /** Per-key system prompt. An empty string disables the injection. */
  systemPrompt?: string
  /** JSON object of endpoint permissions. An empty string allows every family. */
  permissions?: string
  /** Requests per interval. 0 = unlimited. */
  requestLimit?: number
  /** Window length in minutes. 0 makes the cap lifetime. */
  requestResetInterval?: number
}

/** A reusable policy template (F-3). Keys inherit its limits as defaults. */
export interface Plan {
  id: string
  name: string
  description: string
  limitMicros: number
  limitTokens: number
  rpmLimit: number
  tpmLimit: number
  concurrencyLimit: number
  period: PlanPeriod
  alertPct: number
  hardCutoff: boolean
  allowedModels: string[]
  createdAt: string
  updatedAt: string
}

export type PlanPeriod = 'daily' | 'weekly' | 'monthly' | 'total'

/** One web-session executor's dashboard status line (GET /api/webexec). */
export interface WebExecStatus {
  provider: string
  enabled: boolean
  sessionValid: boolean
  /** RFC3339 of the most recent use; absent when the pool never served. */
  lastUsed?: string
  /** Worst-case remaining requests/min across the provider's accounts. */
  rateLimitRemaining: number
}

export interface WebExecStatusResponse {
  providers: WebExecStatus[]
  globalEnabled?: boolean
}

/** One account's outcome in a manual health pass (POST /api/webexec/{provider}/test). */
export interface WebExecAccountCheck {
  accountId: string
  ok: boolean
  error?: string
}

export interface WebExecCheckResult {
  provider: string
  accounts: number
  ok: boolean
  failures?: WebExecAccountCheck[]
}

/** One stored web session as the vault lists it (GET /api/sessions). The session material is never sent. */
export interface StoredSession {
  provider: string
  accountId: string
  createdAt: string
  lastValidated?: string
}

/** One distilled memory (GET /api/sessions/memories): topics, never session material. */
export interface AgentMemory {
  scope: string
  account?: string
  topics: string[]
  text: string
  at: string
}

/** What one distill run did (POST /api/sessions/distill). */
export interface DistillResult {
  read: number
  added: number
  skipped: number
}

/** One webhook fan-out destination (FASE 10.4, GET /api/webhooks). */
export interface WebhookTarget {
  id: string
  /** telegram | discord | slack | generic. */
  type: string
  url: string
  enabled: boolean
  /** "*" or a JSON array of event types the target subscribed to. */
  filterEvents: string
  createdAt: string
}

export interface WebhookTargetInput {
  type: string
  url: string
  enabled?: boolean
  filterEvents?: string
}

/** One provider's live free-tier counter (GET /api/free-tier/live). */
export interface FreeTierLiveRow {
  /** Gateway provider id — the key the usage ledger books under. */
  provider: string
  /** Tokens the tier admits per period; 0 = unpublished, never badges low. */
  monthlyQuota: number
  /** Day of month the counter rolls over; 0 = never (one-off credit). */
  resetDay: number
  used: number
  remaining: number
  /** 0-100; a tier without a published quota reports 100. */
  remainingPct: number
  /** Pre-computed <10% remaining verdict. */
  low: boolean
  lastUpdated: string
}

export interface FreeTierLiveResponse {
  providers: FreeTierLiveRow[]
  generatedAt: string
}

/** One free provider's health row — the fallback chain's own view of it. */
export interface FreeProviderHealthRow {
  provider: string
  /** healthy | flaky | cooling */
  status: string
  coolingUntil?: string
  /** True when the wait has no clock (spent credit; success lifts it). */
  coolingOpenEnded?: boolean
  /** -1 = no data in the 24h window. */
  successRatePct: number
  samples: number
  recent429: number
  recent403: number
  p95LatencyMs: number
  p50LatencyMs: number
  uptimePct: number
  regime?: string
  freeModels: number
}

export interface FreeProvidersHealthResponse {
  providers: FreeProviderHealthRow[]
  coolingNow: number
  generatedAt: string
}

/** A plan write. Omitted fields keep their stored value on update. */
export type PlanInput = Partial<Omit<Plan, 'id' | 'createdAt' | 'updatedAt'>>

export interface GuardrailPolicy {
  id: string
  tenantId: string
  scope: string
  scopeId: string
  name: string
  enabled: boolean
  config: string
  createdAt: string
  updatedAt: string
}

export interface GuardrailLog {
  id: string
  tenantId: string
  apiKeyId?: string
  provider?: string
  model?: string
  detector: string
  direction: string
  action: string
  severity?: string
  reason?: string
  findings?: string
  createdAt: string
}

export interface VaultStatus {
  enabled: boolean
  sealedCount: number
  plaintextCount: number
}

export interface ProviderStrategyConfig {
  proxyPoolId?: string
  rotateStrategy?: string
  strictModelAssignment?: boolean
  [key: string]: unknown
}

export interface Settings {
  requireApiKey?: boolean
  tunnelDashboardAccess?: boolean
  tunnelWatchdogEnabled?: boolean
  tailscaleWatchdogEnabled?: boolean
  hideUnusedTunnel?: boolean
  tunnelWorkerUrl?: string
  rtkEnabled?: boolean
  rtkMode?: 'simple' | 'advance' | string
  rtkIntensity?: 'minimal' | 'standard' | 'aggressive' | string
  rtkMaxLines?: number
  rtkMaxChars?: number
  rtkDeduplicate?: boolean
  rtkCategories?: Record<string, boolean>
  rtkFilters?: Record<string, boolean>
  rtkRawRetention?: 'never' | 'failures' | 'always' | string
  cavemanEnabled?: boolean
  cavemanMode?: 'simple' | 'advance' | string
  cavemanLevel?: string
  cavemanAutoClarity?: boolean
  cavemanLanguage?: string
  cavemanInputMode?: boolean
  cavemanPreserveKeywords?: string
  freemilkEnabled?: boolean
  ponytailEnabled?: boolean
  ponytailLevel?: string
  adhdEnabled?: boolean
  adhdLevel?: string
  antislopLevel?: string
  headroomEnabled?: boolean
  headroomUrl?: string
  headroomTimeoutMs?: number
  headroomKompress?: boolean
  semanticCacheEnabled?: boolean
  semanticCacheTTL?: number
  semanticCacheMaxEntries?: number
  /** A8: auto-group the combo model picker by capability (vision/reasoning/general). */
  comboCapabilityGrouping?: boolean
  autoUpdate?: boolean
  /**
   * "Check updates" toggle (default ON server-side): governs the version check
   * (banner + background ticker), not the auto-update install switch above.
   * Treated as true when the stored settings never wrote the key.
   */
  updateCheckEnabled?: boolean
  /** Dashboard security & SSO (profile page, Next parity). */
  requireLogin?: boolean
  /** Opt-in unofficial claude.ai lane (CLAUDE_WEB_ENABLED / toggle). */
  claudeWebEnabled?: boolean
  hasPassword?: boolean
  authMode?: string
  ssoType?: string
  oidcIssuerUrl?: string
  oidcClientId?: string
  oidcScopes?: string
  oidcLoginLabel?: string
  samlEntryPoint?: string
  samlIssuer?: string
  samlCert?: string
  samlLoginLabel?: string
  samlAttributeEmail?: string
  samlAttributeName?: string
  /** Routing and network preferences (profile page). */
  fallbackStrategy?: string
  comboStrategy?: string
  stickyRoundRobinLimit?: number
  comboStickyRoundRobinLimit?: number
  /** Serve requests from the account that frees up first when all are cooling down. */
  forceFallback?: boolean
  enableObservability?: boolean
  /** Store untruncated request messages and response content in new request details. */
  disablePayloadTruncation?: boolean
  /** Proxy harvester daemon (default off: it dials public proxy feeds). */
  proxyHarvestEnabled?: boolean
  proxyHarvestTarget?: number
  proxyHarvestLoopMinutes?: number
  /** Global system prompt: prefix leads the system prompt, suffix ends it. */
  systemPromptEnabled?: boolean
  systemPromptPrefix?: string
  systemPromptSuffix?: string
  /** Response watermark footer appended to the API-key completion lanes. */
  watermarkEnabled?: boolean
  watermarkText?: string
  /** Strip a recognised upstream provider footer from the answer before the watermark footer is added. */
  watermarkStripProviders?: boolean
  /** Per-provider-account admission bounds (0 = built-in default). */
  providerMaxConcurrency?: number
  providerMaxQueue?: number
  /** Quota wait (B2): hold an exhausted combo request for the earliest reset. */
  quotaWaitEnabled?: boolean
  quotaWaitMaxSeconds?: number
  /** Context-window fallback (B7): reroute a combo to a candidate that fits. */
  contextWindowFallbackEnabled?: boolean
  /** Weighted credential scheduling (B8); per-connection weights live in data.scheduleWeight. */
  weightedCredentialScheduling?: boolean
  /** Reversible compaction (B10): park oversized output behind a ref marker. */
  reversibleCompaction?: boolean
  /** Per-attempt seat budget in ms (0 = off). */
  seatAttemptBudgetMs?: number
  /** Serve the lightweight statusline JSON at /api/statusline. */
  statuslineEnabled?: boolean
  /** Allow provider base URLs on private/loopback addresses. */
  allowPrivateProviderURLs?: boolean
  /** Uptime Kuma / Push-Monitor heartbeat. */
  uptimeKumaEnabled?: boolean
  uptimeKumaPushUrl?: string
  uptimeKumaInterval?: number
  /** Global hidden-model list, a JSON array string of patterns. */
  hiddenModels?: string
  providerStrategies?: Record<string, ProviderStrategyConfig>
  /**
   * Sidebar layout: the entry ids the operator hid, and the arrangement they
   * moved the entries into. The canonical id list lives in web/src/lib/nav.ts;
   * the server only checks the shape
   * (internal/handlers/dashboard/navvisibility.go).
   */
  navVisibility?: { hidden?: string[]; order?: string[] }
  /**
   * Display currency for every cost surface. Costs themselves are stored in USD;
   * see web/src/lib/currency.ts for the catalog and the formatting rules.
   */
  displayCurrency?: {
    code?: string
    rates?: Record<string, number>
    showBoth?: boolean
    updatedAt?: string
  }
  [key: string]: unknown
}

export interface NotificationItem {
  id: string
  at: string
  dedupeKey?: string
  type: string
  severity: string
  title: string
  body: string
  readAt?: string
  ackAt?: string
  read: boolean
  acked: boolean
}

/** One team cost center (OmniRoute port). Mirrors the dashboard teamResponse. */
export interface Team {
  id: string
  name: string
  description: string
  status: string
  maxBudgetUsd: number
  budgetDuration: '' | '1d' | '7d' | '30d' | string
  budgetResetAt?: string
  archivedAt?: string
  createdAt: string
  updatedAt: string
}

/** A team write. Every field is optional: PUT merges over the stored row. */
export interface TeamWrite {
  name?: string
  description?: string
  maxBudgetUsd?: number
  budgetDuration?: string
}

export interface TeamUsageSummary {
  requests: number
  successfulRequests: number
  inputTokens: number
  outputTokens: number
  estimatedCostUsd: number
}

export interface TeamUsagePerKey {
  apiKey: string
  requests: number
  cost: number
}

export interface TeamUsageReport {
  summary: TeamUsageSummary
  byApiKey: TeamUsagePerKey[]
}

export interface SecurityLogEntry {
  id: number
  at: string
  type: string
  severity: string
  ip: string
  actor?: string
  method?: string
  path?: string
  status?: number
  detail?: string
  userAgent?: string
  level?: string
  classification?: string
  label?: string
}

export interface SecurityLogSummary {
  counts: Record<string, number>
  classifications: Record<string, number>
  logins: {
    success: number
    failed: number
    viaApiKey: number
  }
  total: number
}

/**
 * One provider's outbound header overrides. `builtinHeaders` is what the
 * registry already sends on this provider's requests; `blockedHeaders` is the
 * set an override may never carry (credentials, framing, destination), so the
 * UI can disable those fields instead of discovering them through a 400.
 */
export interface ProviderOverridesResponse {
  provider: string
  headers: Record<string, string>
  /** Per-provider seat budget override in ms (0 = use the global setting). */
  seatBudgetMs?: number
  builtinHeaders: Record<string, string>
  blockedHeaders: string[]
}

export interface TunnelStatusResponse {
  tunnel?: {
    enabled?: boolean
    settingsEnabled?: boolean
    tunnelUrl?: string
    publicUrl?: string
    running?: boolean
    state?: string
    mode?: string
    shortId?: string
    customDomain?: string
    token?: string
    cfApiToken?: string
    previousUrl?: string
    rotatedAt?: string
    workerUrl?: string
    reachable?: boolean
    everReachable?: boolean
    connectingLabel?: string
  }
  tailscale?: {
    enabled?: boolean
    settingsEnabled?: boolean
    tunnelUrl?: string
    running?: boolean
    loggedIn?: boolean
    installed?: boolean
    reachable?: boolean
    everReachable?: boolean
    authUrl?: string
    authMode?: string
    authKey?: string
    statusText?: string
    repairTunnelOrigin?: boolean
  }
  download?: {
    downloading?: boolean
    progress?: number
  }
}

// --- Hermes per-profile configuration (upstream decolua/9router#4660) ---

/** One Hermes profile as reported by `GET /api/cli-tools/hermes-profiles`. */
export interface HermesProfile {
  name: string
  dir: string
  isDefault: boolean
  displayName: string | null
  command: string
  alias: string | null
  model: string | null
  baseUrl: string | null
  has9Router: boolean
}

export interface HermesProfilesResponse {
  profiles: HermesProfile[]
}

/** The top-level `model:` block of `~/.hermes/config.yaml`. */
export interface HermesModelBlock {
  default: string
  provider: string
  base_url: string
  api_key: string
}

/** The top-level `delegation:` block. */
export interface HermesDelegationBlock {
  model: string
  provider: string
  base_url: string
}

/** One entry of the `auxiliary:` map, keyed by role id. */
export interface HermesAuxRole {
  model: string
  provider: string
  base_url: string
}

export interface HermesSettings {
  model: HermesModelBlock | null
  delegation: HermesDelegationBlock | null
  auxiliary: Record<string, HermesAuxRole>
}

export interface HermesSettingsResponse {
  installed: boolean
  profile?: { name: string; dir: string; isDefault: boolean }
  settings: HermesSettings | null
  has9Router?: boolean
  configPath?: string
  message?: string
}

/** One `{ role, model }` pair in an apply payload. `default` is the main block. */
export interface HermesSelection {
  role: string
  model: string
}

export interface HermesApplyPayload {
  profile?: string
  baseUrl: string
  apiKey?: string | null
  model?: string
  selections?: HermesSelection[]
  applyToAll?: boolean
}

export interface HermesApplyResult {
  profile: string
  status: 'updated' | 'skipped' | 'failed'
  reason?: string
}

export interface HermesApplyResponse {
  success: boolean
  bulk?: boolean
  results?: HermesApplyResult[]
  updated?: number
  skipped?: number
  message?: string
  error?: string
  profile?: { name: string; dir: string; isDefault: boolean }
  configPath?: string
}

export interface HermesResetResponse {
  success: boolean
  profile?: string
  removed?: { model: boolean; delegation: boolean; auxiliary: string[] }
  kept?: string[]
  message?: string
  error?: string
}

export interface HeadroomStatusResponse {
  installed?: boolean
  running?: boolean
  python?: string | null
  localUrl?: boolean
  canStart?: boolean
  managedPid?: number | null
  path?: string | null
  version?: string | null
  extras?: { code?: boolean; ml?: boolean }
  url?: string
  error?: string
}

export interface HeadroomExtrasResponse {
  version?: string | null
  extras?: { code?: boolean; ml?: boolean }
  available?: string[]
  log?: string
  error?: string
}

export interface ProxyPool {
  id: string
  name: string
  type: 'http' | 'socks5' | 'vercel' | 'cloudflare' | 'deno' | 'netlify' | string
  proxyUrl?: string
  urls?: string[]
  noProxy?: string
  strictProxy?: boolean
  isActive: boolean
  testStatus?: 'passed' | 'failed' | 'unknown' | string
  latency?: number
  lastTestedAt?: string | null
  boundConnectionCount?: number
  /** Who pins the pool: connections (name + provider) and provider strategies. */
  usedBy?: {
    connections?: Array<{ id: string; name?: string; provider?: string }>
    providers?: string[]
  }
  createdAt?: string
  updatedAt?: string
  [key: string]: unknown
}

/** Payload accepted by POST /api/connections (upstream POST /api/providers). */
export interface CreateConnectionPayload {
  id?: string
  provider: string
  authType: string
  name?: string
  displayName?: string
  apiKey?: string
  data?: string
  priority?: number
  testStatus?: 'active' | 'unknown' | string
  proxyPoolId?: string | null
  defaultModel?: string
  providerSpecificData?: Record<string, unknown>
}

/** Result of POST /api/providers/validate. supported=false means this backend
 * has no probe for the provider, so the UI must not claim the key is invalid. */
export interface ValidateProviderResult {
  supported: boolean
  valid: boolean
  error?: string
}

export interface ProviderNode {
  id: string
  type: string
  name: string
  prefix?: string
  apiType?: string
  baseUrl?: string
  /**
   * The custom tail of the provider id, without the "openai-compatible-chat-"
   * literal in front of it. Empty for a node created before the field existed.
   */
  urlSuffix?: string
  /** True when the id tail is the random fallback rather than a chosen value. */
  urlSuffixGenerated?: boolean
  createdAt?: string
  updatedAt?: string
  /**
   * The node's capacity policy plus what it has spent against it. Filled by the
   * list endpoint, so the dashboard never has to make a second call to discover
   * what a node is currently allowed.
   */
  limits?: ProviderNodeLimits
}

/**
 * ProviderNodeLimits mirrors the Go side (ProviderNodeLimitsResponse). Live
 * figures (`rpmUsedWindow`, `activeConcurrency`) come from the gateway's own
 * limiter and read 0 when nothing has been metered yet.
 */
export interface ProviderNodeLimits {
  rpm: number
  tpm: number
  concurrency: number
  tokenQuota: number
  queueTimeoutMs: number
  quotaResetId: number
  contractExpiresAt?: string
  usedTokens: number
  expired: boolean
  rpmUsedWindow: number
  activeConcurrency: number
}

/**
 * ProviderNodeLimitsPatch is the write side. Every field is optional and an
 * omitted field keeps its stored value — sending `0` is what clears one, and the
 * distinction is the whole reason this is a separate call from updateProviderNode.
 */
export interface ProviderNodeLimitsPatch {
  rpm?: number
  tpm?: number
  concurrency?: number
  tokenQuota?: number
  queueTimeoutMs?: number
  /** RFC3339 or a date (YYYY-MM-DD); "" clears the expiry. */
  contractExpiresAt?: string
}

/**
 * CustomModelBatchEntry is one line of a bulk save. Capabilities travel per entry
 * even though the dashboard sends them uniformly for the whole paste (D10): the
 * endpoint stays general, and a caller that already holds per-entry values is not
 * forced to collapse them into one set.
 */
export interface CustomModelBatchEntry {
  id: string
  name?: string
  type?: string
  vision?: boolean
  reasoning?: boolean
  jailbreak?: boolean
  contextWindow?: number
  maxOutput?: number
  /** '' auto · 'openai' reasoning_effort · 'none' no thinking levels. */
  thinkingFormat?: '' | 'openai' | 'none'
}

export interface SystemVersionInfo {
  currentVersion: string
  latestVersion?: string
  hasUpdate?: boolean
  downloadUrl?: string
  releaseNotes?: string
  goVersion?: string
  os?: string
  arch?: string
  checkedAt?: string
}

/**
 * GET /api/update/check — the dashboard banner's answer (merged version.json
 * contract; see docs/updater-contract.md). Remote text is rendered as escaped
 * text only, and releaseUrl is linked only when releaseUrlTrust() says so.
 */
export interface UpdateCheckResponse {
  currentVersion: string
  latestVersion?: string
  hasUpdate?: boolean
  downloadUrl?: string
  releaseNotes?: string
  sha256?: string
  minVersion?: string
  releaseUrl?: string
  publishedAt?: string
  source?: string
  checkedAt?: string
  /** Distribution channel of the running build: binary | npm | dev. */
  channel?: 'binary' | 'npm' | 'dev'
  /** True when the answer came from the engine cache (no fetch this request). */
  cacheHit?: boolean
  inFlight?: boolean
  checkEnabled?: boolean
  stale?: boolean
}
export interface FreebuffInitiateResponse {
  loginUrl: string
  authCode: string
  fingerprintId: string
  fingerprintHash: string
  expiresAt: string
}

export interface FreebuffPollResponse {
  status: 'authorized' | 'pending' | 'expired'
  connectionId?: string
  user?: {
    id?: string
    name?: string
    email?: string
  }
}

export interface ConnectionQuotaInfo {
  used?: number
  total?: number
  resetAt?: string
  remainingPercentage?: number
  remaining?: number
  unlimited?: boolean
  displayName?: string
  name?: string
  modelKey?: string
}

export interface ConnectionUsageResponse {
  plan?: string
  quotas?: Record<string, ConnectionQuotaInfo> | ConnectionQuotaInfo[]
  error?: string
  /** Operator-facing message the usage endpoint may carry alongside an error. */
  message?: string
}

// Usage dashboard (Details section): heatmap cells, lifetime cards, node health.
export interface UsageDailyPoint {
  date: string
  requests: number
  tokens: number
  cost: number
}
export interface UsageTopModel {
  model: string
  provider?: string
  tokens: number
}
export interface UsageLifetime {
  totalRequests: number
  totalTokens: number
  peakTokens: number
  peakDate: string
  currentStreak: number
  longestStreak: number
  topModel: UsageTopModel | null
  cacheHitRate: number | null
  successRate: number | null
}
export interface UsageNodeHealth {
  name?: string
  model?: string
  provider: string
  requests: number
  errors: number
  successRate: number
  avgLatencyMs: number | null
  avgTtftMs: number | null
  avgSpeed: number | null
  hasPerfData: boolean
  score: number | null
  promptTokens: number
  completionTokens: number
  cost: number
  lastUsed: string
}
export interface UsageDashboardResponse {
  daily: UsageDailyPoint[]
  nodes: UsageNodeHealth[]
  models: UsageNodeHealth[]
  lifetime: UsageLifetime | null
}

// Codex reset credits. `selectionToken` is the field the dashboard selects
// with; `code` carries the typed refusal the server raised (e.g. no_credit vs
// nothing_to_reset) so the modal can say which happened.
export interface CodexResetCredit {
  selectionToken: string
  resetType?: string
  status?: string
  grantedAt?: string
  expiresAt?: string
  title?: string
  description?: string
}

export interface CodexResetCreditListResponse {
  credits: CodexResetCredit[]
  availableCount: number
  error?: string
  code?: string
}

export interface CodexResetCreditConsumeResponse {
  outcome: 'reset' | 'alreadyRedeemed' | 'error'
  selectionToken?: string
  idempotencyKey?: string
  error?: string
  code?: string
}

// GLM Reset Cards (Z.ai international). Mirrors the Go GLMResetCard and
// GLMResetCardsResponse types.
export interface GLMResetCard {
  recordId: string
  type: 'FIVE_HOUR' | 'WEEK'
  expiresAt: string // RFC3339 UTC
}

export interface GLMResetCardsResponse {
  availableCount: number
  cards: GLMResetCard[]
  error?: string
}

export interface GLMResetCardRedeemResponse {
  reset: boolean
  alreadyUsed?: boolean
  uncertain?: boolean
  code: string
  message: string
  recordId: string
  type: string
  requestId: string
  error?: string
}

export interface FreebuffSessionSwitchResponse {
  status: 'active'
  currentModel: string
  instanceId?: string
  expiresAt?: string
  /** False when the session was already on the requested model. */
  switched: boolean
  /** Freebucks the server credited back for the released session. */
  freebucksRefund?: number
}

export interface FreebuffSessionStatusResponse {
  // 'queued' is emitted by the freebuff session backend while a slot is being
  // provisioned (internal/handlers/oauth/freebuff_session.go); the banner and
  // the provider detail view branch on it.
  status: 'active' | 'queued' | 'none' | 'unauthorized' | 'banned' | 'country_blocked'
  /** Account this report describes — set so the UI can name it. */
  connectionId?: string
  connectionName?: string
  currentModel?: string
  instanceId?: string
  expiresAt?: string
  accessTier?: string
  countryCode?: string
  /** Present when the server refuses this region, even on an active session. */
  countryBlockReason?: string
  /** Sessions the account has left today, for the model in currentModel. */
  rateLimit?: {
    model?: string
    limit?: number
    recentCount?: number
    poolLabel?: string
    resetAt?: string
    resetTimeZone?: string
  }
  freebucks?: {
    balance?: number
    daily?: {
      limit?: number
      spent?: number
      remaining?: number
      resetAt?: string
      resetTimeZone?: string
    }
    wallet?: {
      balance?: number
      monthlyBonus?: number
    }
    planId?: string | null
    prices?: Record<string, number>
    [key: string]: unknown
  }
}
export interface RequireLoginResponse {
  requireLogin: boolean
  tunnelDashboardAccess?: boolean
  tunnelUrl?: string
  tailscaleUrl?: string
  hasPassword?: boolean
  authMode?: string
  authenticated?: boolean
}

export interface LoginResponse {
  success: boolean
  mustChangePassword?: boolean
  totpRequired?: boolean
  error?: string
  retryAfter?: number
  resetHint?: string
  remainingBeforeLock?: number
}

async function postLogin(
  path: string,
  body: { password: string; newPassword?: string; code?: string },
): Promise<LoginResponse> {
  const res = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (res.ok) {
    const data = await res.json()
    // The server sets the httpOnly auth_token cookie; this flag only drives
    // the client-side gate (isAuthenticated) since JS cannot read it.
    sessionStorage.setItem('9routerx_auth', 'true')
    localStorage.setItem('9routerx_auth', 'true')
    return {
      success: true,
      mustChangePassword: !!data.mustChangePassword,
      totpRequired: data.totpRequired === true,
    }
  }
  let errText = 'Invalid password'
  let retryAfter: number | undefined
  let resetHint: string | undefined
  let remainingBeforeLock: number | undefined
  let mustChangePassword = false
  try {
    const errJson = await res.json()
    errText = formatApiError(errJson, errText)
    if (typeof errJson.retryAfter === 'number') retryAfter = errJson.retryAfter
    else if (typeof errJson.retryAfter === 'string') retryAfter = Number(errJson.retryAfter) || undefined
    if (typeof errJson.resetHint === 'string') resetHint = errJson.resetHint
    if (typeof errJson.remainingBeforeLock === 'number') remainingBeforeLock = errJson.remainingBeforeLock
    if (errJson.mustChangePassword === true) mustChangePassword = true
  } catch {
    // The error body is not guaranteed to be JSON (proxy error pages,
    // empty bodies); errText already carries the raw text for those.
  }
  const err = new Error(errText) as Error &
    Pick<LoginResponse, 'retryAfter' | 'resetHint' | 'remainingBeforeLock' | 'mustChangePassword' | 'totpRequired'>
  err.retryAfter = retryAfter
  err.resetHint = resetHint
  err.remainingBeforeLock = remainingBeforeLock
  err.mustChangePassword = mustChangePassword
  err.totpRequired = false
  throw err
}

export interface SemanticCacheStats {
  memoryEntries: number
  dbEntries: number
  hits: number
  misses: number
  hitRate: string
  tokensSaved: number
}

export interface PromptCacheProviderStats {
  requests: number
  totalRequests?: number
  cachedRequests?: number
  inputTokens: number
  cachedTokens: number
  cacheCreationTokens: number
}

export interface PromptCacheMetrics {
  totalRequests: number
  requestsWithCacheControl: number
  totalInputTokens: number
  totalCachedTokens: number
  totalCacheCreationTokens: number
  tokensSaved: number
  estimatedCostSaved: number
  byProvider: Record<string, PromptCacheProviderStats>
  byModel?: Record<string, PromptCacheProviderStats>
  lastUpdated: string
  /** The window these numbers describe, echoed from the request. */
  period?: string
  /** Distinct providers/models left out of the breakdowns by the server cap. */
  truncatedProviders?: number
  truncatedModels?: number
}

export interface CacheTrendPoint {
  timestamp: string
  requests: number
  cachedRequests: number
  inputTokens: number
  cachedTokens: number
  cacheCreationTokens: number
}

export interface CacheStatsResponse {
  semanticCache: SemanticCacheStats
  promptCache: PromptCacheMetrics | null
  trend: CacheTrendPoint[]
  idempotency: {
    activeKeys: number
    windowMs: number
  }
  config?: {
    semanticCacheEnabled: boolean
  }
}

export interface CacheEntryMeta {
  id: string
  signature: string
  model: string
  hit_count: number
  tokens_saved: number
  created_at: string
  expires_at: string
}

export interface CacheEntriesResponse {
  entries: CacheEntryMeta[]
  pagination: {
    page: number
    limit: number
    total: number
    totalPages: number
  }
}

export interface CompressionModeStats {
  count: number
  tokensSaved: number
  avgSavingsPct: number
  skipped?: number
}

export interface CompressionProviderStats {
  count: number
  tokensSaved: number
}

export interface CompressionModelStats {
  count: number
  tokensSaved: number
  avgSavingsPct: number
}

export interface CompressionHourBucket {
  hour: string
  count: number
  tokensSaved: number
}

export interface CompressionRealUsage {
  requestsWithReceipts: number
  promptTokens: number
  completionTokens: number
  totalTokens: number
  cacheReadTokens: number
  cacheWriteTokens: number
  estimatedUsdSaved: number
  bySource?: Record<string, number>
}

export interface CompressionTopSaver {
  requestId: string
  timestamp: string
  provider: string
  model: string
  mode: string
  originalTokens: number
  compressedTokens: number
  tokensSaved: number
  savingsPct: number
  durationMs: number
  estimatedUsd: number
}

export interface CompressionAnalyticsSummary {
  totalRequests: number
  totalTokensSaved: number
  avgSavingsPct: number
  avgDurationMs: number
  byMode: Record<string, CompressionModeStats>
  byProvider: Record<string, CompressionProviderStats>
  byModel?: Record<string, CompressionModelStats>
  /** The window these numbers describe, echoed from the request. */
  period?: string
  /** Hourly series over `period`. */
  trend: CompressionHourBucket[]
  /** Distinct providers/models left out of the breakdowns by the server cap. */
  truncatedProviders?: number
  truncatedModels?: number
  totalSkipped?: number
  bySkipReason?: Record<string, number>
  validationFallbacks: number
  realUsage: CompressionRealUsage
  roiTokensPerMs?: number
  topSavers?: CompressionTopSaver[]
}
/** Jailbreak: the default injected document (upstream decolua/9router parity). */
export interface JailbreakDoc {
  prompt: string
  geminiSafety: boolean
  source?: string
  /** Instruction-file convention: AGENTS, SOUL, PERSONA, LOAD, … */
  kind?: string
  id?: string
  name?: string
  /** Models matching one of these rules resolve to this preset. */
  keywords?: JailbreakKeyword[]
  /** Models matching one of these rules never get this preset. */
  excludes?: JailbreakKeyword[]
  /** Operator arrangement position in the preset list. */
  order?: number
  /** RFC3339 UTC stamp the store filled on first write. */
  createdAt?: string
  /** RFC3339 UTC stamp of the last write. */
  updatedAt?: string
}

/**
 * One model filter rule, shared by the include and exclude lists.
 * `mode` is `word` (default, whole token), `partial` (substring) or `regex`.
 */
export interface JailbreakKeyword {
  text: string
  mode?: string
}

/** One model's binding: whether injection is armed and which preset it uses. */
export interface JailbreakModelConfig {
  enabled: boolean
  presetId: string
}

/** The global exclude list: models matching these rules are never injected. */
export interface JailbreakExcludes {
  excludes: JailbreakKeyword[]
}

/** One preset a GitHub import wrote. */
export interface JailbreakImportEntry {
  id: string
  name: string
  path: string
  /** Instruction-file convention: AGENTS, SOUL, PERSONA, LOAD, … */
  kind?: string
  keywords: string[]
}

/** One file a GitHub import skipped, with the reason. */
export interface JailbreakImportRefusal {
  path: string
  reason: string
}

/** The result of importing a prompt collection from GitHub. */
export interface JailbreakImportResult {
  ok: boolean
  source: string
  imported: JailbreakImportEntry[]
  refused: JailbreakImportRefusal[]
}

/** Why one model id resolved (or did not resolve) to a preset. */
export interface JailbreakMatch {
  injected: boolean
  /** global-exclude | exact-binding | keyword | preset-exclude | no-match */
  reason: string
  presetId?: string
  presetName?: string
  keyword?: string
  matchedId?: string
  detail?: string
}

export function isAuthenticated(): boolean {
  if (typeof window === 'undefined') return false
  if (sessionStorage.getItem('9routerx_auth') === 'true' || localStorage.getItem('9routerx_auth') === 'true') {
    return true
  }
  if (typeof document !== 'undefined' && document.cookie.includes('auth_token=')) {
    return true
  }
  return false
}

// Dashboard requests authenticate with the HttpOnly session cookie, a
// dashboard access token, or the local CLI token. The engine API key is kept
// for /v1 clients and media runners only: sending it on /api calls makes the
// dashboard middleware refuse management routes (and can lock the UI out of
// an open install after the first key is created).
export function isUsableAPIKey(value: string): boolean {
  return /^[!-~]+$/.test(value.trim()) && value.trim().length > 0
}

export function getStoredAPIKey(): string {
  if (typeof localStorage === 'undefined') return ''
  const value = (localStorage.getItem('9routerx_key') || '').trim()
  return isUsableAPIKey(value) ? value : ''
}

export function getAuthHeaders(): Record<string, string> {
  return { 'Content-Type': 'application/json' }
}

export function formatApiError(value: unknown, fallback = 'Unknown error'): string {
  return readApiError(value, fallback, new WeakSet())
}

function readApiError(value: unknown, fallback: string, seen: WeakSet<object>): string {
  if (typeof value === 'string' && value.trim()) return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  if (!value || typeof value !== 'object' || seen.has(value)) return fallback
  seen.add(value)
  const record = value as Record<string, unknown>
  const entries = Array.isArray(value)
    ? value
    : [record.message, record.error, record.msg, record.detail, record.details, record.errors, record.code]
  for (const entry of entries) {
    const message = readApiError(entry, '', seen)
    if (message) return message
  }
  try {
    return JSON.stringify(value) || fallback
  } catch {
    return fallback
  }
}

export async function responseErrorMessage(
  response: Response,
  fallback = `Request failed with status ${response.status}`,
): Promise<string> {
  let text = ''
  try {
    text = await response.text()
  } catch {
    return fallback
  }
  if (!text.trim()) return fallback
  try {
    return formatApiError(JSON.parse(text), fallback)
  } catch {
    return text
  }
}
export type UnauthorizedListener = () => void
const unauthorizedListeners: Set<UnauthorizedListener> = new Set()

export function onUnauthorized(listener: UnauthorizedListener): () => void {
  unauthorizedListeners.add(listener)
  return () => {
    unauthorizedListeners.delete(listener)
  }
}

let unauthorizedTimer: number | null = null

export function handleUnauthorized(path?: string) {
  // Do not redirect for public auth endpoints, for the storage stats probe, or
  // if already on the login page. The stats probe is read-only and always
  // admin-gated on the server, so on an install whose dashboard is open without
  // a session it answers 401 while every other call succeeds — bouncing the
  // operator to the login screen and clearing the stored key there was wrong;
  // the storage card reports the 401 and offers a retry instead. A genuinely
  // expired session still logs out through any other request.
  if (
    path === '/api/auth/login' ||
    path === '/api/auth/status' ||
    path === '/api/settings/require-login' ||
    path === '/api/changelog' ||
    path === '/api/settings/database/stats'
  ) {
    return
  }

  if (typeof window !== 'undefined' && window.location.pathname === '/login') {
    return
  }

  // Clear stale local auth session tokens and invalid stored keys
  if (typeof sessionStorage !== 'undefined') {
    sessionStorage.removeItem('9routerx_auth')
  }
  if (typeof localStorage !== 'undefined') {
    localStorage.removeItem('9routerx_auth')
    localStorage.removeItem('9routerx_key')
  }

  // Debounce multiple concurrent 401 responses
  if (unauthorizedTimer !== null) return
  unauthorizedTimer = setTimeout(() => {
    unauthorizedTimer = null
    if (unauthorizedListeners.size > 0) {
      for (const listener of unauthorizedListeners) {
        try {
          listener()
        } catch (e) {
          console.error('Error in onUnauthorized listener:', e)
        }
      }
    } else if (typeof window !== 'undefined' && window.location.pathname !== '/login') {
      window.history.replaceState({ tab: 'login' }, '', '/login')
    }
  }, 50)
}

/**
 * A non-2xx API response. `status` rides along with the message because a
 * caller branching on 404 (a vanished resource) cannot recover the code from
 * the text — the message is written for humans and can change.
 */
export class ApiError extends Error {
  readonly status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = { ...getAuthHeaders() }
  // A FormData body must carry its own boundary. Forcing application/json here
  // makes the server fail to parse the upload, so the header is dropped for
  // exactly that case.
  if (options.body instanceof FormData) delete headers['Content-Type']
  Object.assign(headers, (options.headers as Record<string, string>) || {})
  const res = await fetch(path, { ...options, headers })
  if (res.status === 401) {
    handleUnauthorized(path)
  }
  if (!res.ok) throw new ApiError(await responseErrorMessage(res), res.status)
  return res.json()
}

export function normalizeLastError(err: unknown): string | null {
  if (err == null) return null
  if (typeof err === 'string') return err
  return formatApiError(err)
}

// Probe endpoints can report a provider failure inside an HTTP 200 response.
function normalizeProbeError<T extends { error?: string }>(result: T): T {
  if (result?.error && typeof result.error !== 'string') result.error = formatApiError(result.error)
  return result
}

function numberField(source: Record<string, unknown>, key: string): number | null {
  const value = source[key]
  return typeof value === 'number' ? value : null
}

function stringField(source: Record<string, unknown>, key: string): string | null {
  const value = source[key]
  return typeof value === 'string' ? value : null
}

export function normalizeConnection(c: ProviderConnection): ProviderConnection {
  let parsed: Record<string, unknown> = {}
  if (typeof c.data === 'string' && c.data) {
    try {
      parsed = JSON.parse(c.data)
    } catch {
      // data is best-effort JSON; an unparseable blob degrades to the wire
      // fields below instead of dropping the connection from the list.
    }
  }
  const wire = c as unknown as Record<string, unknown>
  const wireSpecific =
    c.providerSpecificData && typeof c.providerSpecificData === 'object'
      ? (c.providerSpecificData as Record<string, unknown>)
      : undefined
  const parsedSpecific =
    parsed.providerSpecificData && typeof parsed.providerSpecificData === 'object'
      ? (parsed.providerSpecificData as Record<string, unknown>)
      : Object.keys(parsed).length > 0
        ? parsed
        : undefined

  const specific = {
    ...(parsedSpecific || {}),
    ...(wireSpecific || {}),
  }
  return {
    ...parsed,
    ...c,
    providerSpecificData: specific,
    lastError: normalizeLastError(c.lastError) || normalizeLastError(parsed.lastError) || null,
    errorCode: numberField(parsed, 'errorCode') ?? numberField(wire, 'errorCode'),
    rateLimitedUntil: stringField(parsed, 'rateLimitedUntil') ?? stringField(wire, 'rateLimitedUntil'),
    testStatus: stringField(wire, 'testStatus') || stringField(parsed, 'testStatus'),
    expiresAt: stringField(parsed, 'expiresAt'),
    lastErrorModel: stringField(parsed, 'lastErrorModel') ?? stringField(wire, 'lastErrorModel'),
    lastErrorSource: stringField(parsed, 'lastErrorSource') ?? stringField(wire, 'lastErrorSource'),
  } as ProviderConnection
}

// Connections API
export interface FreeMilkAuthorization {
  url: string
  codeVerifier: string
  state: string
  deviceId: string
}

export const api = {
  // Connections
  getConnections: async () => {
    const conns = await request<ProviderConnection[]>('/api/connections')
    return conns.map(normalizeConnection)
  },
  createConnection: (payload: CreateConnectionPayload) =>
    request<{ success: boolean; id: string }>('/api/connections', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  /** Probe a raw API key against the provider (upstream POST /api/providers/validate). */
  validateProvider: async (payload: {
    provider: string
    apiKey?: string
    providerSpecificData?: Record<string, unknown>
  }): Promise<ValidateProviderResult> => {
    try {
      const res = await request<{ valid?: boolean; supported?: boolean; error?: unknown }>(
        '/api/providers/validate',
        { method: 'POST', body: JSON.stringify(payload) }
      )
      return {
        supported: res.supported !== false,
        valid: res.valid === true,
        error: normalizeLastError(res.error) || undefined,
      }
    } catch {
      // 400 "Provider validation not supported" and transport errors both land here.
      return { supported: false, valid: false }
    }
  },
  /**
   * Open a throwaway browser and sign in to Gemini Web, so the session is
   * captured without a browser that keeps running and rotating the same
   * cookies. Answers with the cookie header to paste.
   */
  geminiWebBrowserLogin: async (): Promise<{ cookie: string }> =>
    request<{ cookie: string }>('/api/providers/gemini-web/browser-login', { method: 'POST' }),
  /** FASE 10.7 TLS stealth banner state: flag, active browser profile, legal notice. */
  getTlsStealthStatus: async () =>
    request<{ enabled: boolean; activeProfile: string; alertLoopRunning: boolean; legalNotice: string }>(
      '/api/tls-stealth/status'
    ),
  /**
   * Open a throwaway browser and sign in to DeepSeek Web, so the credential is
   * captured without a browser that keeps running and rotating the same
   * session.
   *
   * Answers with both halves of the credential: the userToken the API
   * authenticates with, and the site's own cookies the WAF reads.
   */
  deepSeekWebBrowserLogin: async (): Promise<{ userToken: string; cookie: string }> =>
    request<{ userToken: string; cookie: string }>('/api/providers/deepseek-web/browser-login', {
      method: 'POST',
    }),
  /**
   * Read the DeepSeek credential out of a browser that is already signed in,
   * and answer with both halves of it: the userToken the API authenticates
   * with, and the site's own cookies the WAF reads.
   *
   * The warning says what to do about a browser that is still running.
   */
  deepSeekWebImportChrome: async (profile?: string): Promise<{ userToken: string; cookie: string; warning: string }> =>
    request<{ userToken: string; cookie: string; warning: string }>('/api/providers/deepseek-web/import-chrome', {
      method: 'POST',
      body: JSON.stringify({ profile: profile ?? '' }),
    }),
  /**
   * Renew one DeepSeek Web connection's credential.
   *
   * A browser opens and waits for the sign-in, so this call takes as long as
   * the operator takes to sign in. The credential that comes back is written
   * to the row, so there is nothing to paste.
   */
  renewDeepSeekCredential: async (id: string): Promise<{ renewed: boolean }> =>
    request<{ renewed: boolean }>(`/api/connections/${id}/renew-deepseek`, { method: 'POST' }),
  /**
   * Read a session out of a browser that is already signed in, and answer with
   * the cookie header to paste. The warning says what to do about a browser
   * that is still running.
   */
  geminiWebImportChrome: async (profile?: string): Promise<{ cookie: string; warning: string }> =>
    request<{ cookie: string; warning: string }>('/api/providers/gemini-web/import-chrome', {
      method: 'POST',
      body: JSON.stringify({ profile: profile ?? '' }),
    }),
  updateConnection: (
    id: string,
    payload:
      | Partial<ProviderConnection>
      | {
          isActive?: boolean | number
          assignedModel?: string | null
          providerSpecificData?: { assignedModel?: string | null; [key: string]: unknown }
          [key: string]: unknown
        }
  ) => {
    const body: Record<string, unknown> = { ...payload }
    if ('isActive' in body && typeof body.isActive === 'number') {
      body.isActive = body.isActive === 1
    }
    return request<{ success: boolean }>(`/api/connections/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    })
  },
  // reorderConnection moves a connection one slot up or down inside its
  // provider pool. The swap plus the 1..N renumbering happens server-side in a
  // single SQLite transaction, so the pool can never end up with two rows
  // sharing a priority. Reordering client-side with two PUTs could not: a
  // partial failure left a tied pair that no later click could undo.
  reorderConnection: (id: string, direction: 'up' | 'down') =>
    request<{ status: string; id: string; connections: ProviderConnection[] }>(
      `/api/connections/${encodeURIComponent(id)}/reorder`,
      {
        method: 'POST',
        body: JSON.stringify({ direction }),
      }
    ),
  deleteConnection: (id: string) =>
    request<{ success: boolean }>(`/api/connections/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  testConnection: (id: string) =>
    request<{ valid: boolean; error?: string }>(`/api/providers/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    }).then(normalizeProbeError),

  // Provider Nodes (Custom Endpoints)
  getProviderNodes: async () => {
    const res = await request<{ nodes: ProviderNode[] }>('/api/provider-nodes')
    return res.nodes || []
  },
  createProviderNode: async (payload: {
    name: string
    prefix: string
    apiType?: string
    baseUrl?: string
    type?: string
    /** Replaces the random uuid in the provider id. Omit to keep it generated. */
    urlSuffix?: string
  }) => {
    const res = await request<{ node: ProviderNode }>('/api/provider-nodes', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
    return res.node
  },
  validateProviderNode: (payload: { baseUrl: string; apiKey: string; type?: string; modelId?: string }) =>
    request<{ valid: boolean; error?: string; method?: string; dimensions?: number }>(
      '/api/provider-nodes/validate',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  /**
   * Update a node. Sending a different `urlSuffix` renames the provider id and
   * carries the node's connections, models and history with it, so the returned
   * node carries the new id and the caller must navigate to it.
   */
  updateProviderNode: (
    id: string,
    payload: { name: string; prefix: string; apiType?: string; baseUrl: string; urlSuffix?: string }
  ) =>
    request<{ node: ProviderNode }>(`/api/provider-nodes/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteProviderNode: (id: string) =>
    request<{ success: boolean }>(`/api/provider-nodes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  /**
   * Save one node's capacity limits. Separate from updateProviderNode because
   * that call requires name and prefix on every request: routing a limits edit
   * through it would mean an empty field in the UI becomes a 400 for the whole
   * save, and a limits save should never be able to rename a node.
   */
  setProviderNodeLimits: (id: string, patch: ProviderNodeLimitsPatch) =>
    request<{ status: string; id: string; limits: ProviderNodeLimits }>(
      `/api/provider-nodes/${encodeURIComponent(id)}/limits`,
      {
        method: 'PUT',
        body: JSON.stringify(patch),
      }
    ),
  /** Move a node's quota mark to the end of its history. History is kept. */
  resetProviderNodeQuota: (id: string) =>
    request<{ status: string; id: string; quotaResetId: number; limits: ProviderNodeLimits }>(
      `/api/provider-nodes/${encodeURIComponent(id)}/quota/reset`,
      { method: 'POST' }
    ),
  /** List models from a connection's upstream (compatible nodes; upstream GET /api/providers/[id]/models). */
  getConnectionModels: (connectionId: string) =>
    request<{ provider: string; connectionId: string; models: Array<{ id?: string; upstreamModelId?: string; name?: string; model?: string } | string> }>(
      `/api/providers/${encodeURIComponent(connectionId)}/models`,
    ),

  // Combos
  getCombos: async () => {
    const res = await request<any>('/api/combos')
    return Array.isArray(res) ? res : (res.combos || [])
  },
  createCombo: (payload: { id?: string; name: string; kind?: string; models: string | string[]; strategy?: string; matchRules?: SmartRule[]; budgetLimitUsd?: number; budgetPeriod?: string }) =>
    request<{ success: boolean; id: string }>('/api/combos', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateCombo: (id: string, payload: Partial<Combo> | any) =>
    request<{ success: boolean; updatedAt?: string }>(`/api/combos/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteCombo: (id: string) =>
    request<{ success: boolean }>(`/api/combos/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  /**
   * (Re)build the strongest-first combo from the chat models this gateway can
   * actually reach, ranked by the model intelligence table. Upserts one row
   * (`auto-intelligence`) and saves it on the `intelligence` strategy.
   */
  buildAutoIntelligenceCombo: (limit?: number) =>
    request<{ status: string; id: string; name: string; models: string[]; count: number }>(
      `/api/combos/auto-intelligence${limit ? `?limit=${encodeURIComponent(String(limit))}` : ''}`,
      { method: 'POST' }
    ),
  /** Dry-run a rule list: what it would add, remove and own. Writes nothing. */
  previewComboRules: (id: string, matchRules: SmartRule[]) =>
    request<ComboRulesPreview>(`/api/combos/${encodeURIComponent(id)}/smart/preview`, {
      method: 'POST',
      body: JSON.stringify({ matchRules }),
    }),
  /** Materialise the previewed rules into the combo's membership (merge). */
  loadComboRules: (id: string, matchRules: SmartRule[]) =>
    request<{
      combo: string
      added: string[]
      removed: string[]
      models: string[]
      changed: boolean
    }>(`/api/combos/${encodeURIComponent(id)}/smart/load`, {
      method: 'POST',
      body: JSON.stringify({ matchRules }),
    }),
  /** Apply every combo's rules now, or just the named one. */
  reconcileCombos: (id?: string) =>
    request<{ status: string; reconciled: number; added: string[]; removed: string[] }>(
      id ? `/api/combos/reconcile?id=${encodeURIComponent(id)}` : '/api/combos/reconcile',
      { method: 'POST' },
    ),
  /** Everything the combo editor's sort dropdown knows about each model. */
  getModelMeta: () =>
    request<{
      meta: Record<
        string,
        {
          provider: string
          model: string
          ttftMs: number
          totalMs: number
          samples: number
          contextWindow: number
          kind: string
          vision: boolean
          reasoning: boolean
          audioInput: boolean
        }
      >
    }>('/api/models/meta'),

  // API Keys
  // Combo generation actions: rebuild the free-tier combo, build per-family
  // combos, and import the Cursor/Claude preset combos. These endpoints
  // existed with no UI before.
  autoFreeCombo: () =>
    request<{ status: string; id: string; models: string[] }>('/api/combos/auto-free', { method: 'POST' }),
  autoFamilyCombos: () =>
    request<{ status: string; created: string[]; count: number }>('/api/combos/auto-family', { method: 'POST' }),
  getComboPresets: (source: string) =>
    request<{
      source: string
      items: { name: string; models: string[]; exists: boolean }[]
      toCreate: number
      toSkip: number
    }>(`/api/combos/presets?source=${encodeURIComponent(source)}`),
  createComboPresets: (source: string) =>
    request<{
      source: string
      created: string[]
      skipped: string[]
      createdCount: number
      skippedCount: number
    }>('/api/combos/presets', { method: 'POST', body: JSON.stringify({ source }) }),
  // Apply one plan to many API keys in a single transaction.
  applyPlanToKeys: (planId: string, keyIds: string[]) =>
    request<{ applied: number; planId: string }>(
      `/api/plans/${encodeURIComponent(planId)}/apply-keys`,
      { method: 'POST', body: JSON.stringify({ keyIds }) }
    ),
  // models.dev model-catalog sync: status + manual trigger.
  getCatalogSyncStatus: () =>
    request<{
      running: boolean
      lastSync: string
      lastError: string
      etag: string
      modelCount: number
      url: string
      intervalMs: number
    }>('/api/models/catalog-sync'),
  triggerCatalogSync: () =>
    request<{ success: boolean; result?: { syncedAt?: string; modelCount?: number } }>(
      '/api/models/catalog-sync',
      { method: 'POST' }
    ),
  // Pi CLI settings writer (writes the 9router provider block into models.json).
  getPiSettings: () =>
    request<{
      installed: boolean
      config: unknown
      has9Router?: boolean
      configPath?: string
      message?: string
    }>('/api/cli-tools/pi-settings'),
  savePiSettings: (payload: { baseUrl: string; apiKey?: string; model?: string }) =>
    request<{ success: boolean; message?: string; configPath?: string }>('/api/cli-tools/pi-settings', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  resetPiSettings: () =>
    request<{ success: boolean; message?: string }>('/api/cli-tools/pi-settings', { method: 'DELETE' }),
  getApiKeys: () => request<APIKey[]>('/api/keys'),
  createApiKey: (payload: { name?: string; machineId?: string; key?: string }) =>
    request<{ success: boolean; id: string; key: string; revealable: boolean }>('/api/keys', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteApiKey: (id: string) =>
    request<{ success: boolean }>(`/api/keys/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  toggleApiKey: (id: string) =>
    request<{ success: boolean; isActive: boolean }>(`/api/keys/${encodeURIComponent(id)}/toggle`, {
      method: 'PUT',
    }),

  /** Mints a replacement secret, keeping the row's id, policy and history. */
  rotateApiKey: (id: string) =>
    request<{ status: string; id: string; key: string; revealable: boolean }>(`/api/keys/${encodeURIComponent(id)}/rotate`, {
      method: 'POST',
    }),
  /**
   * Clears a key's spent token budget (#365). The server stamps the usage mark
   * the budget is measured from, so the key starts over while its history stays
   * intact, and the response carries the spend it now has (0).
   */
  resetApiKeyQuota: (id: string) =>
    request<{ status: string; id: string; usedTokens: number; tokenQuota: number; quotaResetId: number }>(
      `/api/keys/${encodeURIComponent(id)}/reset-quota`,
      { method: 'POST' },
    ),
  setApiKeyActive: (id: string, isActive: boolean) =>
    request<{ status: string; id: string; isActive: boolean }>(
      `/api/keys/${encodeURIComponent(id)}/toggle`,
      { method: 'PUT', body: JSON.stringify({ isActive }) },
    ),

  // F-1/F-14 per-key governance. Omitted fields are left unchanged server-side,
  // so a partial update never resets a limit the operator did not touch.
  updateApiKeyPolicy: (id: string, policy: APIKeyPolicy) =>
    request<{ status: string; id: string }>(`/api/keys/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(policy),
    }),
  getApiKeyModels: (id: string) =>
    request<{ id: string; models: string[] }>(`/api/keys/${encodeURIComponent(id)}/models`),
  setApiKeyModels: (id: string, models: string[]) =>
    request<{ id: string; models: string[] }>(`/api/keys/${encodeURIComponent(id)}/models`, {
      method: 'PUT',
      body: JSON.stringify({ models }),
    }),

  // FASE 10.3 model visibility: the per-key hide list. A hidden model is
  // dropped from the key's /v1/models and dispatching it answers 404, so the
  // client cannot tell it from one that does not exist.
  getApiKeyHiddenModels: (id: string) =>
    request<{ id: string; patterns: string[] }>(`/api/keys/${encodeURIComponent(id)}/hidden-models`),
  setApiKeyHiddenModels: (id: string, patterns: string[]) =>
    request<{ status: string; id: string; patterns: string[] }>(
      `/api/keys/${encodeURIComponent(id)}/hidden-models`,
      { method: 'PUT', body: JSON.stringify({ patterns }) },
    ),

  // FASE 10.1 free-tier live tracking: each tracked provider's budget and this
  // period's spend, joined by the SPA onto its curated catalog rows.
  getFreeTierLive: () => request<FreeTierLiveResponse>('/api/free-tier/live'),

  // Free-tier resilience suite: per-provider health (success rate, latency
  // p95, recent 429/403, cooldown state) and the operator cooldown reset.
  getFreeProvidersHealth: () => request<FreeProvidersHealthResponse>('/api/providers/health'),
  resetFreeProvidersHealth: () => request<{ cleared: string[]; clearedNow: number }>('/api/providers/health/reset', { method: 'POST' }),

  // FASE 10.0 web-executor session pool: per-provider status, the settings
  // switch, and a manual health pass. A failed session is a 200 with ok=false —
  // the endpoint worked, the session did not.
  getWebExec: () => request<WebExecStatusResponse>('/api/webexec'),
  toggleWebExec: (provider: string, enabled: boolean) =>
    request<WebExecStatus>(`/api/webexec/${encodeURIComponent(provider)}/toggle`, {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),
  testWebExec: (provider: string) =>
    request<WebExecCheckResult>(`/api/webexec/${encodeURIComponent(provider)}/test`, {
      method: 'POST',
    }),

  // Agent memory over the stored web sessions: the vault's metadata listing,
  // the distilled memories, and the explicit distill run. Nothing distills
  // without the POST.
  getSessions: () => request<{ sessions: StoredSession[] }>('/api/sessions'),
  getSessionMemories: () => request<{ memories: AgentMemory[] }>('/api/sessions/memories'),
  distillSessions: () => request<DistillResult>('/api/sessions/distill', { method: 'POST' }),

  // FASE 10.4 webhook fan-out targets: CRUD plus a synchronous test ping. The
  // ping answers 200 with ok=false when the destination itself refused, so the
  // error text is operator feedback rather than a thrown fetch.
  getWebhookTargets: () => request<WebhookTarget[]>('/api/webhooks'),
  createWebhookTarget: (body: WebhookTargetInput) =>
    request<WebhookTarget>('/api/webhooks', { method: 'POST', body: JSON.stringify(body) }),
  updateWebhookTarget: (id: string, body: Partial<WebhookTargetInput>) =>
    request<WebhookTarget>(`/api/webhooks/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  deleteWebhookTarget: (id: string) =>
    request<{ status: string; id: string }>(`/api/webhooks/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  testWebhookTarget: (id: string) =>
    request<{ ok: boolean; error?: string }>(`/api/webhooks/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    }),

  // F-3 plan templates: the reusable policy a key inherits from.
  getPlans: () => request<{ plans: Plan[] }>('/api/plans'),
  getPlan: (id: string) => request<Plan>(`/api/plans/${encodeURIComponent(id)}`),
  createPlan: (plan: PlanInput) =>
    request<Plan>('/api/plans', { method: 'POST', body: JSON.stringify(plan) }),
  updatePlan: (id: string, plan: PlanInput) =>
    request<Plan>(`/api/plans/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(plan),
    }),
  deletePlan: (id: string) =>
    request<{ status: string; id: string }>(`/api/plans/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  getPlanKeys: (id: string) =>
    request<{ id: string; keys: number }>(`/api/plans/${encodeURIComponent(id)}/keys`),

  // F-5 credential vault
  getVaultStatus: () => request<VaultStatus>('/api/vault/status'),
  rotateVault: (masterKey: string) =>
    request<{ status: string; rewrapped: number; failures: string[]; keyActive?: boolean; previousRetired?: boolean }>('/api/vault/rotate', {
      method: 'POST',
      body: JSON.stringify({ masterKey }),
    }),

  // F-4 guardrails
  // No scopeId lists the whole scope (including subject-scoped policies); an
  // explicit value — even an empty one — resolves one exact scope tuple.
  getGuardrailPolicies: (scope: string, scopeId?: string) =>
    request<GuardrailPolicy[]>(
      `/api/guardrails/policies?scope=${encodeURIComponent(scope)}` +
        (scopeId === undefined ? '' : `&scopeId=${encodeURIComponent(scopeId)}`)
    ),
  createGuardrailPolicy: (payload: {
    name: string
    scope: string
    scopeId?: string
    enabled?: boolean
    config: string
  }) =>
    request<GuardrailPolicy>('/api/guardrails/policies', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateGuardrailPolicy: (
    id: string,
    payload: {
      name: string
      scope: string
      scopeId?: string
      enabled?: boolean
      config: string
    }
  ) =>
    request<GuardrailPolicy>(`/api/guardrails/policies/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteGuardrailPolicy: (id: string) =>
    request<{ status: string; id: string }>(
      `/api/guardrails/policies/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    ),
  getGuardrailLogs: (limit = 100) =>
    request<GuardrailLog[]>(`/api/guardrails/logs?limit=${encodeURIComponent(String(limit))}`),
  getMetrics: () => request<string>('/api/metrics'),

  // Models — upstream parity: GET /api/models/custom -> { models: [...] },
  // GET /api/models/disabled -> { disabled: {...} } (full map) or { ids: [...] } (per-provider).
  getCustomModels: () => request<{ models: Array<{ id: string; name?: string; providerAlias?: string; type?: string; kind?: string }> }>('/api/models/custom'),
  /**
   * Per-model capabilities and thinking levels for one provider. The dashboard
   * bundles the model *catalog* but capabilities are server-side state (provider
   * registry + capability tables + synced catalog), so they are resolved by the
   * Go backend — the same split upstream keeps (useModelCaps over /api/models).
   */
  getModelCaps: (provider: string) =>
    request<{ provider: string; caps: Record<string, ModelCaps> }>(
      `/api/models/caps?provider=${encodeURIComponent(provider)}`
    ),
  getDisabledModels: () => request<Record<string, unknown>>('/api/models/disabled'),
  saveCustomModel: (key: string, value: unknown) =>
    request<{ success: boolean }>('/api/models/custom', {
      method: 'POST',
      body: JSON.stringify({ key, value }),
    }),
  /**
   * Save a whole pasted list of model ids in one request (D9). The response names
   * every id it stored and every id it did not, so a partial save is visible
   * instead of implied by a count that never came back.
   */
  saveCustomModelsBulk: (payload: {
    providerAlias: string
    type?: string
    models: CustomModelBatchEntry[]
  }) =>
    request<{ status: string; added: string[]; skipped: Array<{ id: string; reason: string; code: string }> }>(
      '/api/models/custom',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  deleteCustomModel: (key: string) =>
    request<{ success: boolean }>(`/api/models/custom/${encodeURIComponent(key)}`, {
      method: 'DELETE',
    }),
  /**
   * Removes every model one provider node carries (imported custom models plus
   * the aliases pointing at them) in a single request — the undo for
   * "Import from /models", which writes hundreds of rows. Catalog models that
   * ship with the build are not stored per node and are left alone.
   */
  deleteProviderModels: (provider: string) =>
    request<{ status: string; provider: string; removedModels: string[]; removedAliases: string[]; count: number }>(
      `/api/providers/${encodeURIComponent(provider)}/models`,
      { method: 'DELETE' }
    ),
  saveDisabledModels: (provider: string, modelIds: string[]) =>
    request<{ success: boolean }>(`/api/models/disabled/${encodeURIComponent(provider)}`, {
      method: 'PUT',
      body: JSON.stringify(modelIds),
    }),
  /**
   * Folds a list of dead model ids into the provider's disabled list.
   *
   * The merge happens server-side on purpose: the dashboard already holds the
   * verdicts from its own probes, and sending only the failures avoids a
   * read-modify-write from the browser — which is how two open tabs disable
   * each other's models.
   */
  autoDisableModels: (provider: string, models: string[], dryRun = false) =>
    request<{
      provider: string
      disabled: string[]
      alreadyDisabled: string[]
      total: number
      dryRun: boolean
    }>('/api/models/auto-disable', {
      method: 'POST',
      body: JSON.stringify({ provider, models, dryRun }),
    }),
  /** Reads the model-health configuration, the failure counters and the audit log. */
  getModelHealth: () =>
    request<{
      config: {
        enabled: boolean
        intervalMin: number
        threshold: number
        scope: 'history' | 'failed'
        autoEnable: boolean
      }
      audit: Array<{
        provider: string
        model: string
        action: 'disabled' | 'enabled'
        reason?: string
        actor: 'scheduler' | 'operator'
        at: string
      }>
      failures: Record<
        string,
        {
          count: number
          lastError?: string
          lastFailedAt?: string
          disabledByScheduler?: boolean
          resetAt?: string
        }
      >
    }>('/api/models/health'),
  /**
   * Writes the model-health configuration. The server merges the payload into
   * the stored value, so a field this client does not send is carried over
   * rather than reset.
   */
  saveModelHealth: (config: {
    enabled?: boolean
    intervalMin?: number
    threshold?: number
    scope?: 'history' | 'failed'
    autoEnable?: boolean
  }) =>
    request<{
      status: string
      config: {
        enabled: boolean
        intervalMin: number
        threshold: number
        scope: 'history' | 'failed'
        autoEnable: boolean
      }
    }>('/api/models/health', {
      method: 'PUT',
      body: JSON.stringify(config),
    }),
  /** Upstream GET /api/models/alias — full alias map (compatible pages merge custom + legacy rows). */
  getModelAliases: () => request<{ aliases: Record<string, string> }>('/api/models/alias'),
  /**
   * How many models the gateway can call right now (connection-scoped catalog).
   *
   * Dashboard-scoped: the engine route (GET /api/models?connected=1) demands an
   * API key, and its 401 against a session cookie is treated as an expired
   * session, bouncing the operator to login.
   */
  getAvailableModels: () =>
    request<{ count: number; connections: number; mode: string }>('/api/models/available'),
  /** Upstream PUT /api/models/alias {model, alias}. */
  setModelAlias: (model: string, alias: string) =>
    request<{ success: boolean }>('/api/models/alias', {
      method: 'PUT',
      body: JSON.stringify({ model, alias }),
    }),
  /** Upstream DELETE /api/models/alias?alias=. */
  deleteModelAlias: (alias: string) =>
    request<{ success: boolean }>(`/api/models/alias?alias=${encodeURIComponent(alias)}`, {
      method: 'DELETE',
    }),
  /**
   * Models the gateway has confirmed dead upstream, keyed "<provider>/<model>".
   *
   * A client that never sends gateway traffic has no 410s of its own to learn
   * from, so this endpoint is how its model list finds out a model is gone.
   */
  getModelDeprecations: (provider?: string) =>
    request<{ provider: string; deprecations: ModelDeprecationMap }>(
      `/api/models/deprecations${provider ? `?provider=${encodeURIComponent(provider)}` : ''}`,
    ),
  /**
   * Re-reads every connection's upstream catalogue and clears the badge of any
   * model the provider still publishes. Omitting the provider syncs them all.
   */
  syncProviderModels: (provider?: string) =>
    request<{ success: boolean; provider: string; synced: number; failed: number; skipped?: number; skippedProviders?: string[]; revived: number; added?: number; lastError?: string; message?: string }>(
      `/api/models/sync${provider ? `?provider=${encodeURIComponent(provider)}` : ''}`,
      { method: 'POST' },
    ),
  /**
   * Pings one model the way the page lists it. `kind` picks the endpoint the
   * probe travels on (upstream /api/models/test `kind`): a System One model
   * answers on /v1/systemone, and a chat probe on it returns 500. Omit `kind`
   * for a plain LLM model.
   */
  testModel: (model: string, kind?: string, signal?: AbortSignal) =>
    request<{ ok: boolean; skipped?: boolean; error?: string; note?: string; latencyMs?: number; status?: number; blocked?: boolean; resetAt?: string; connectionId?: string; locked?: boolean; lockedUntil?: string }>('/api/models/test', {
      method: 'POST',
      signal,
      body: JSON.stringify({ model, kind }),
    }).then(normalizeProbeError),

  // Settings
  getSettings: () => request<Settings>('/api/settings'),
  setFreeMilkEnabled: (enabled: boolean) =>
    request<{ enabled: boolean }>('/api/settings/freemilk-toggle', {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),
  getRoutingExplain: () => request<{ entries: Array<{ timestamp: string; provider: string; model: string; connectionId?: string; statusCode?: number; reason: string; outcome: string; latencyMs?: number }> }>('/api/routing-explain?limit=20'),
  updateSettings: (settings: Partial<Settings> | Record<string, unknown>) =>
    request<{ success: boolean }>('/api/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    }),
  patchSettings: (settings: Partial<Settings> | Record<string, unknown>) =>
    request<Settings>('/api/settings', {
      method: 'PATCH',
      body: JSON.stringify(settings),
    }),
  /**
   * Reads live USD rates for the requested codes and overlays them on the
   * stored table. `codes` is the catalog the dashboard offers
   * (web/src/lib/currency.ts), `ratesStored` counts the rates the provider
   * answered with, and `ratesMissing` names the requested codes it did not
   * publish, whose manual rates were kept.
   */
  refreshCurrencyRates: (payload: { code: string; showBoth: boolean; codes: string[] }) =>
    request<{ displayCurrency: unknown; source: string; ratesStored: number; ratesMissing: string[] }>(
      '/api/settings/currency/refresh',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
  getDatabaseStats: () => request<DatabaseStats>('/api/settings/database/stats'),
  // N18b arena: run one prompt against several combo members side by side.
  runArena: (payload: { prompt: string; members: string[]; maxTokens?: number }) =>
    request<{ results: { member: string; model?: string; content?: string; latencyMs?: number; tokens?: number; error?: string; skipped?: string }[]; ranAt: string }>(
      '/api/arena/run',
      { method: 'POST', body: JSON.stringify(payload) }
    ),

  // Generic web-login (B): every provider with a WebLoginConfig. The
  // throwaway-browser run answers cookie + tokens; the import reads a
  // browser the operator is already signed in to.
  providerWebBrowserLogin: (id: string) =>
    request<{ provider: string; cookie: string; tokens: Record<string, string>; userAgent: string }>(
      `/api/providers/${encodeURIComponent(id)}/browser-login`,
      { method: 'POST' }
    ),
  providerWebImportChrome: (id: string, profile?: string) =>
    request<{ provider: string; cookie: string; tokens: Record<string, string>; warning?: string }>(
      `/api/providers/${encodeURIComponent(id)}/import-chrome`,
      { method: 'POST', body: JSON.stringify({ profile: profile ?? '' }) }
    ),

  // C: the operator deleting a persistent browser profile.
  providerResetProfile: (id: string) =>
    request<{ provider: string; status: string }>(
      `/api/providers/${encodeURIComponent(id)}/reset-profile`,
      { method: 'POST' }
    ),

  // N13 onboarding + doctor: the first-run tour reads this and the health
  // check surfaces it on demand.
  getOnboardingStatus: () =>
    request<{ hasConnection: boolean; activeConns: number; hasKey: boolean; activeKeys: number; loginRequired: boolean; dismissed: boolean; complete: boolean }>('/api/onboarding/status'),
  completeOnboarding: () => request<{ status: string }>('/api/onboarding/complete', { method: 'POST' }),
  getDoctor: () =>
    request<{ status: string; checkedAt: string; checks: { name: string; status: string; detail?: string; fixHint?: string }[] }>('/api/doctor'),

  // Dashboard access tokens (N5 RBAC). The mint response carries the
  // plaintext exactly once; the list never includes it.
  listDashboardTokens: () => request<{ tokens: DashboardToken[] }>('/api/dashboard-tokens'),
  mintDashboardToken: (payload: { name: string; scope: string }) =>
    request<{ id: string; name: string; scope: string; token: string; header: string }>('/api/dashboard-tokens', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  revokeDashboardToken: (id: string) =>
    request<{ status: string; id: string }>(`/api/dashboard-tokens/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  pruneDatabase: () =>
    request<{ success: boolean; pruned: number }>('/api/settings/database/prune', {
      method: 'POST',
    }),
  pruneUsageHistory: (params?: { days?: number; before?: string; dryRun?: boolean }) => {
    const query = new URLSearchParams()
    if (params?.dryRun) query.set('dryRun', '1')
    if (typeof params?.days === 'number') query.set('days', String(params.days))
    if (params?.before) query.set('before', params.before)
    const qs = query.toString()
    return request<PruneUsageResult>(`/api/settings/database/prune-usage${qs ? `?${qs}` : ''}`, {
      method: 'POST',
      body: params?.days || params?.before ? JSON.stringify({ days: params.days, before: params.before }) : undefined,
    })
  },
  vacuumDatabase: () =>
    request<{ success: boolean; databaseSizeBytes: number; reclaimableBytes: number }>(
      '/api/settings/database/vacuum',
      { method: 'POST' }
    ),
  testRtk: (data: { text: string; config?: Record<string, unknown> }) =>
    request<{
      originalTokens: number
      compressedTokens: number
      savedTokens: number
      savedPct: number
      text: string
      detectedCategory: string
      techniquesUsed: string[]
    }>('/api/tokensaver/rtk/test', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  getRTKFilters: () =>
    request<{
      filters: Array<{
        id: string
        label: string
        category: string
        description: string
        priority: number
        enabled: boolean
      }>
    }>('/api/tokensaver/rtk/filters'),
  testCaveman: (data: { text: string; level?: string; language?: string; mode?: string; preserveKeywords?: string }) =>
    request<{
      text: string
      originalTokens: number
      compressedTokens: number
      savedPct: number
    }>('/api/tokensaver/caveman/test', {
      method: 'POST',
      body: JSON.stringify(data),
    }),
  /**
   * Per-provider outbound header overrides. `builtinHeaders` is what the
   * registry already sends, so the UI shows the real baseline instead of an
   * operator guessing; `blockedHeaders` is the set an override may never
   * carry (auth, framing, destination).
   */
  getProviderOverrides: (providerId: string) =>
    request<ProviderOverridesResponse>(`/api/providers/${encodeURIComponent(providerId)}/overrides`),
  saveProviderOverrides: (
    providerId: string,
    payload: { headers?: Record<string, string>; seatBudgetMs?: number }
  ) =>
    request<{ provider: string; headers: Record<string, string>; seatBudgetMs?: number }>(
      `/api/providers/${encodeURIComponent(providerId)}/overrides`,
      { method: 'PUT', body: JSON.stringify(payload) },
    ),
  // OAuth Flows
  initiateFreebuff: () => request<FreebuffInitiateResponse>('/api/oauth/freebuff/initiate', { method: 'POST' }),
  pollFreebuff: (fingerprintId: string, fingerprintHash: string, expiresAt?: number | string) =>
    request<FreebuffPollResponse>('/api/oauth/freebuff/poll', {
      method: 'POST',
      body: JSON.stringify({ fingerprintId, fingerprintHash, expiresAt }),
    }),
  getFreebuffSessionStatus: (connectionId?: string) =>
    request<FreebuffSessionStatusResponse>(
      `/api/oauth/freebuff/session${connectionId ? `?connectionId=${encodeURIComponent(connectionId)}` : ''}`
    ),
  switchFreebuffSession: (model: string, connectionId?: string) =>
    request<FreebuffSessionSwitchResponse>('/api/oauth/freebuff/session/switch', {
      method: 'POST',
      body: JSON.stringify({ connectionId, model }),
    }),
  getAntigravityAuthorizeUrl: (redirectUri: string) =>
    request<{ url: string; redirectUrl: string; authUrl: string; state: string; redirectUri: string }>(
      `/api/oauth/antigravity/authorize?redirect_uri=${encodeURIComponent(redirectUri)}`,
    ),
  antigravityExchange: (code: string, redirectUri: string, state?: string) =>
    request<{ success: boolean; error?: string }>('/api/oauth/antigravity/exchange', {
      method: 'POST',
      body: JSON.stringify({ code, redirectUri, state }),
    }),
  getClineAuthorizeUrl: (provider: string, redirectUri?: string) =>
    request<{ url: string; authUrl: string; state: string; codeVerifier: string; codeChallenge: string; redirectUri: string }>(
      `/api/oauth/cline/authorize?provider=${encodeURIComponent(provider)}${redirectUri ? `&redirect_uri=${encodeURIComponent(redirectUri)}` : ''}`
    ),
  clineExchange: (provider: string, code: string, codeVerifier: string, redirectUri?: string, name?: string) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/cline/exchange', {
      method: 'POST',
      body: JSON.stringify({ provider, code, codeVerifier, redirectUri, name }),
    }),
  importOAuthToken: (provider: string, accessToken: string, refreshToken?: string, name?: string) =>
    request<{ id: string; connection: string; error?: string }>(`/api/oauth/${encodeURIComponent(provider)}/import`, {
      method: 'POST',
      body: JSON.stringify({ accessToken, refreshToken, name }),
    }),
  pkceAuthorize: (provider: string, opts?: { redirectUri?: string; baseUrl?: string; clientId?: string }) => {
    const q = new URLSearchParams({ provider })
    if (opts?.redirectUri) q.set('redirect_uri', opts.redirectUri)
    if (opts?.baseUrl) q.set('baseUrl', opts.baseUrl)
    if (opts?.clientId) q.set('clientId', opts.clientId)
    return request<{ url: string; authUrl: string; state: string; codeVerifier: string; codeChallenge: string; redirectUri: string }>(
      `/api/oauth/pkce/authorize?${q.toString()}`
    )
  },
  pkceExchange: (payload: { provider: string; code: string; codeVerifier: string; redirectUri?: string; state?: string; baseUrl?: string; clientId?: string; clientSecret?: string; name?: string }) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/pkce/exchange', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  // Codex's OAuth client has exactly one registered loopback redirect URI, so
  // the callback lands on a fixed-port listener the server owns rather than on
  // the dashboard's /callback page. start-proxy binds it, the login completes
  // server-side, and poll-status reports the outcome.
  codexStartProxy: (params: { appPort: string; state: string; codeVerifier: string; redirectUri: string; name?: string }) => {
    const q = new URLSearchParams({
      app_port: params.appPort,
      state: params.state,
      code_verifier: params.codeVerifier,
      redirect_uri: params.redirectUri,
    })
    if (params.name) q.set('name', params.name)
    return request<{ success: boolean; serverSide?: boolean; port?: number; reason?: string }>(
      `/api/oauth/codex/start-proxy?${q.toString()}`
    )
  },
  codexPollStatus: (state: string) =>
    request<{ status: string; connectionId?: string; email?: string; error?: string }>(
      `/api/oauth/codex/poll-status?state=${encodeURIComponent(state)}`
    ),
  codexStopProxy: () => request<{ success: boolean }>('/api/oauth/codex/stop-proxy'),
  jetbrainsStartProxy: (params: { appPort: string; state: string; codeVerifier: string; redirectUri: string; name?: string }) => {
    const q = new URLSearchParams({
      app_port: params.appPort,
      state: params.state,
      code_verifier: params.codeVerifier,
      redirect_uri: params.redirectUri,
    })
    if (params.name) q.set('name', params.name)
    return request<{ success: boolean; serverSide?: boolean; port?: number; reason?: string }>(
      `/api/oauth/jetbrains/start-proxy?${q.toString()}`
    )
  },
  jetbrainsPollStatus: (state: string) =>
    request<{ status: string; connectionId?: string; email?: string; error?: string }>(
      `/api/oauth/jetbrains/poll-status?state=${encodeURIComponent(state)}`
    ),
  jetbrainsStopProxy: (state?: string) =>
    request<{ success: boolean }>(`/api/oauth/jetbrains/stop-proxy${state ? `?state=${encodeURIComponent(state)}` : ''}`),
  openferenceStartProxy: (params: { appPort: string; state: string; codeVerifier: string; redirectUri: string }) => {
    const q = new URLSearchParams({ app_port: params.appPort, state: params.state, code_verifier: params.codeVerifier, redirect_uri: params.redirectUri })
    return request<{ success: boolean; reason?: string }>(`/api/oauth/openference/start-proxy?${q.toString()}`)
  },
  openferencePollStatus: (state: string) =>
    request<{ status: string; connectionId?: string; error?: string }>(`/api/oauth/openference/poll-status?state=${encodeURIComponent(state)}`),
  openferenceStopProxy: () => request<{ success: boolean }>('/api/oauth/openference/stop-proxy'),
  devinAuthorize: () => request<{ url: string; state: string; codeVerifier: string; redirectUri: string }>('/api/oauth/devin-desktop/authorize'),
  devinImport: (token: string, name?: string) => request<{ status: string; connectionId: string }>('/api/oauth/devin-desktop/import', { method: 'POST', body: JSON.stringify({ token, name }) }),
  devinExchange: (code: string, state: string, codeVerifier: string) => request<{ status: string; connectionId: string }>('/api/oauth/devin-desktop/exchange', { method: 'POST', body: JSON.stringify({ code, state, codeVerifier }) }),
  devinStartProxy: (params: { appPort: string; state: string; codeVerifier: string; redirectUri: string }) => {
    const q = new URLSearchParams({ app_port: params.appPort, state: params.state, code_verifier: params.codeVerifier, redirect_uri: params.redirectUri })
    return request<{ success: boolean; reason?: string }>(`/api/oauth/devin-desktop/start-proxy?${q.toString()}`)
  },
  devinPollStatus: (state: string) => request<{ status: string; error?: string }>(`/api/oauth/devin-desktop/poll-status?state=${encodeURIComponent(state)}`),
  devinStopProxy: (state: string) => request<{ success: boolean }>(`/api/oauth/devin-desktop/stop-proxy?state=${encodeURIComponent(state)}`),
  authcodeAuthorize: (provider: string, redirectUri?: string) => {
    const q = new URLSearchParams({ provider })
    if (redirectUri) q.set('redirect_uri', redirectUri)
    return request<{ url: string; authUrl: string; state: string; redirectUri: string }>(
      `/api/oauth/authcode/authorize?${q.toString()}`
    )
  },
  authcodeExchange: (payload: { provider: string; code: string; redirectUri?: string; state?: string; name?: string }) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/authcode/exchange', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  autoclawCaptchaConfig: () =>
    request<{ enabled: boolean; region?: string; prefix?: string; sceneId?: string }>(
      '/api/oauth/autoclaw/captcha-config'
    ),
  autoclawAuthorize: (redirectUri?: string, captchaProof?: string) => {
    const q = new URLSearchParams()
    if (redirectUri) q.set('redirect_uri', redirectUri)
    if (captchaProof) q.set('captcha_proof', captchaProof)
    return request<{ url: string; authUrl: string; state: string; redirectUri: string; deviceId: string }>(
      `/api/oauth/autoclaw/authorize?${q.toString()}`
    )
  },
  autoclawExchange: (payload: { code: string; state?: string; redirectUri?: string; deviceId?: string; name?: string }) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/autoclaw/exchange', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  freeMilkAuthorize: () => request<FreeMilkAuthorization>('/api/oauth/freemilk/authorize'),
  freeMilkExchange: ({ state, codeVerifier, deviceId }: FreeMilkAuthorization, callbackUrl: string, name?: string) =>
    request<{ status: 'authorized'; connectionId: string }>('/api/oauth/freemilk/exchange', {
      method: 'POST',
      body: JSON.stringify({ callbackUrl, state, codeVerifier, deviceId, name }),
    }),
  customAuthorize: (provider: 'trae' | 'windsurf' | 'zed', redirectUri?: string) =>
    request<{ url: string; authUrl: string; state?: string; codeVerifier?: string; redirectUri?: string; loginTraceId?: string; systemId?: string }>(
      `/api/oauth/${provider}/authorize${redirectUri ? `?redirect_uri=${encodeURIComponent(redirectUri)}` : ''}`
    ),
  customExchange: (provider: 'trae' | 'windsurf' | 'zed', payload: { code: string; state?: string; codeVerifier?: string; systemId?: string; name?: string }) =>
    request<{ status: string; connectionId: string; error?: string }>(`/api/oauth/${provider}/exchange`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deviceStart: (provider: string, opts?: { region?: string; startUrl?: string; authMethod?: string; gheUrl?: string }) =>
    request<{ device_code: string; user_code: string; verification_uri: string; verification_uri_complete: string; expires_in: number; interval: number; session: Record<string, unknown> }>(
      '/api/oauth/device/start',
      { method: 'POST', body: JSON.stringify({ provider, ...opts }) }
    ),
  devicePoll: (provider: string, deviceCode: string, session?: Record<string, unknown>) =>
    request<{ status: string; connectionId?: string; error?: string; interval?: number }>('/api/oauth/device/poll', {
      method: 'POST',
      body: JSON.stringify({ provider, device_code: deviceCode, session }),
    }),
  kiroImport: (refreshToken: string) =>
    request<{ success: boolean; id?: string; error?: string }>('/api/oauth/kiro/import', {
      method: 'POST',
      body: JSON.stringify({ refreshToken }),
    }),
  kiroImportCliProxy: (jsonPayload: string) =>
    request<{ success: boolean; id?: string; error?: string }>('/api/oauth/kiro/import-cli-proxy', {
      method: 'POST',
      body: JSON.stringify({ json: jsonPayload }),
    }),
  kiroAutoImport: () =>
    request<{ found: boolean; refreshToken?: string; error?: string }>('/api/oauth/kiro/auto-import'),
  kiroApiKey: (apiKey: string, region?: string) =>
    request<{ success: boolean; id?: string; error?: string }>('/api/oauth/kiro/api-key', {
      method: 'POST',
      body: JSON.stringify({ apiKey, region }),
    }),
  kiroSocialAuthorize: (provider: 'google' | 'github') =>
    request<{ authUrl: string; url: string; state: string }>(`/api/oauth/kiro/social-authorize?provider=${provider}`),
  kiroSocialExchange: (code: string) =>
    request<{ success: boolean; id?: string; error?: string }>('/api/oauth/kiro/social-exchange', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  cursorImport: (accessToken: string, machineId: string) =>
    request<{ success: boolean; id: string; error?: string }>('/api/oauth/cursor/import', {
      method: 'POST',
      body: JSON.stringify({ accessToken, machineId }),
    }),
  cursorAutoImport: () => request<{ success: boolean; id: string; error?: string }>('/api/oauth/cursor/auto-import'),
  kimchiAuthorize: (redirectUri?: string) => request<{ url: string; authUrl: string; state: string }>(`/api/oauth/kimchi/authorize${redirectUri ? `?redirect_uri=${encodeURIComponent(redirectUri)}` : ''}`),
  kimchiExchange: (code: string) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/kimchi/exchange', {
      method: 'POST',
      body: JSON.stringify({ code }),
    }),
  gitlabPAT: (token: string, baseUrl?: string) =>
    request<{ success: boolean; error?: string }>('/api/oauth/gitlab/pat', {
      method: 'POST',
      body: JSON.stringify({ token, baseUrl }),
    }),
  iflowCookie: (cookie: string) =>
    request<{ success: boolean; error?: string }>('/api/oauth/iflow/cookie', {
      method: 'POST',
      body: JSON.stringify({ cookie }),
    }),
  mimoAuthorize: (redirectUri?: string) => {
    const q = redirectUri ? `?redirect_uri=${encodeURIComponent(redirectUri)}` : ''
    return request<{ url: string; authUrl: string; codeVerifier: string }>(`/api/oauth/xiaomi-mimo/authorize${q}`)
  },
  mimoExchange: (code: string, codeVerifier: string) =>
    request<{ status: string; connectionId: string; error?: string }>('/api/oauth/xiaomi-mimo/exchange', {
      method: 'POST',
      body: JSON.stringify({ code, codeVerifier }),
    }),
  getSystemVersion: () => request<SystemVersionInfo>('/api/version'),
  checkUpdate: () => request<SystemVersionInfo>('/api/version/check'),
  /** Update-banner check: cached server-side, cheap to call once per session. */
  getUpdateCheck: () => request<UpdateCheckResponse>('/api/update/check'),
  triggerUpdate: () =>
    request<{ status: string; message?: string; version?: string }>('/api/version/update', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  shutdownServer: () =>
    request<{ success?: boolean; status?: string; message?: string }>('/api/version/shutdown', {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  getChangelog: async (): Promise<string> => {
    // Source 1/3: the local gateway, then two upstream mirrors. A failure at
    // any stage falls through to the next source; only the last one throws.
    try {
      const res = await fetch('/api/changelog', { headers: getAuthHeaders() })
      if (res.ok) {
        const text = await res.text()
        if (text && text.trim().length > 0) return text
      }
    } catch {}
    try {
      const res = await fetch('https://raw.githubusercontent.com/yanstd888/9routerx/main/CHANGELOG.md')
      if (res.ok) {
        const text = await res.text()
        if (text && text.trim().length > 0) return text
      }
    } catch {}
    const res = await fetch('https://raw.githubusercontent.com/decolua/9router/refs/heads/master/CHANGELOG.md')
    if (!res.ok) throw new Error(`HTTP ${res.status}`)
    return await res.text()
  },

  // Usage & Telemetry
  /**
   * Usage aggregates for a window. `views` names the breakdowns to build:
   * `none` is totals only (plus byProvider, which the totals are summed from),
   * and omitting it returns every breakdown — the shape this call always had.
   */
  getUsageStats: (period = 'today', views?: string) =>
    request<any>(
      `/api/usage/stats?period=${encodeURIComponent(period)}${views ? `&views=${encodeURIComponent(views)}` : ''}`
    ),
  /** One chart point: bucket label (HH:MM or MMM D), totals, and the per-model-family token split. */
  getUsageChart: (period = '7d') =>
    request<{ label: string; tokens: number; cost: number; byModel: Record<string, number> }[]>(
      `/api/usage/chart?period=${encodeURIComponent(period)}`
    ),
  /** Details-section dashboard payload: heatmap days, lifetime cards, node health. */
  getUsageDashboard: () => request<UsageDashboardResponse>('/api/usage/dashboard'),
  /** Paged request rows; period windows the server query (?period=<preset|n>d|n>h). */
  getRequestDetails: (limit = 50, offset = 0, period = '') =>
    request<any>(
      `/api/usage/request-details?limit=${limit}&offset=${offset}${period ? `&period=${encodeURIComponent(period)}` : ''}`
    ),
  /** Full stored payload for one request; the list omits request/response bodies. */
  getRequestDetail: (id: string) => request<any>(`/api/usage/request-details/${encodeURIComponent(id)}`),
  resetHealth: (provider: string, model?: string) =>
    request<{ status: string }>(`/admin/health/reset?provider=${encodeURIComponent(provider)}${model ? `&model=${encodeURIComponent(model)}` : ''}`, {
      method: 'POST',
    }),
  getProvidersClient: async (): Promise<{ connections: ProviderConnection[] }> => {
    try {
      const res = await request<{ connections: ProviderConnection[] }>('/api/providers/client')
      if (res && res.connections) {
        return { ...res, connections: res.connections.map(normalizeConnection) }
      }
    } catch {
      // Aggregate endpoint unavailable — fall through to the plain
      // connections list below rather than failing the caller.
    }
    const conns = await api.getConnections().catch(() => [])
    return { connections: conns }
  },
  // Paginated provider fetch with filters (mirrors Next.js /api/providers/client).
  // The Go backend currently returns the full list; pagination is applied client-side.
  getProvidersClientPage: async (
    query: string,
  ): Promise<{
    connections: ProviderConnection[]
    providerOptions?: string[]
    pagination?: { page: number; pageSize: number; total: number; totalPages: number }
    totals?: { eligibleConnections: number; providerFilteredConnections: number }
  }> => {
    try {
      const res = await request<{
        connections: ProviderConnection[]
        providerOptions?: string[]
        pagination?: { page: number; pageSize: number; total: number; totalPages: number }
        totals?: { eligibleConnections: number; providerFilteredConnections: number }
      }>(`/api/providers/client${query ? `?${query}` : ''}`)
      if (res && res.connections) {
        return { ...res, connections: res.connections.map(normalizeConnection) }
      }
    } catch {}
    const fallback = await api.getProvidersClient()
    return { connections: fallback.connections }
  },
  // The quota tracker cancels a superseded pass with `signal`: the reading it
  // would receive belongs to a page the user has already navigated away from.
  getConnectionUsage: async (
    connectionId: string,
    force = false,
    signal?: AbortSignal,
  ): Promise<ConnectionUsageResponse> => {
    return request<ConnectionUsageResponse>(
      `/api/usage/${encodeURIComponent(connectionId)}${force ? '?force=1' : ''}`,
      { signal },
    )
  },
  // Codex reset credits. The list is fetched when the user opens the chooser
  // rather than with the quota poll, so the button stays cheap until it is used.
  listCodexResetCredits: (connectionId: string) =>
    request<CodexResetCreditListResponse>(
      `/api/usage/${encodeURIComponent(connectionId)}/reset-credits`
    ),
  consumeCodexResetCredit: (connectionId: string, selectionToken: string, idempotencyKey?: string) =>
    request<CodexResetCreditConsumeResponse>(
      `/api/usage/${encodeURIComponent(connectionId)}/reset-credits/consume`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ selectionToken, idempotencyKey }),
      }
    ),
  // GLM Reset Cards (Z.ai international). Only for provider == "glm".
  getGlmResetCards: (connectionId: string) =>
    request<GLMResetCardsResponse>(
      `/api/usage/${encodeURIComponent(connectionId)}/glm-reset-cards`
    ),
  redeemGlmResetCard: (connectionId: string, payload: { recordId: string; type: 'FIVE_HOUR' | 'WEEK' }) =>
    request<GLMResetCardRedeemResponse>(
      `/api/usage/${encodeURIComponent(connectionId)}/glm-reset-cards`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  // Tunnel & Tailscale
  getTunnelStatus: () =>
    request<TunnelStatusResponse>('/api/tunnel/status').catch(() => ({
      tunnel: { enabled: false, running: false, tunnelUrl: '', publicUrl: '' },
      tailscale: { enabled: false, running: false, tunnelUrl: '', loggedIn: false },
    })),
  enableTunnel: (payload?: {
    mode?: string
    shortId?: string
    customDomain?: string
    token?: string
    cfApiToken?: string
    cfAccountId?: string
    cfZone?: string
    workerUrl?: string
  }) =>
    request<{
      success?: boolean
      tunnelUrl?: string
      publicUrl?: string
      error?: string
      mode?: string
      shortId?: string
      customDomain?: string
      token?: string
      cfApiToken?: string
    }>('/api/tunnel/enable', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),
  disableTunnel: () =>
    request<{ success?: boolean; error?: string }>('/api/tunnel/disable', {
      method: 'POST',
    }),
  repairTunnelOrigin: () =>
    request<{ success?: boolean; hostname?: string; port?: number; error?: string }>('/api/tunnel/repair-origin', {
      method: 'POST',
    }),
  checkTailscale: () =>
    request<{ installed?: boolean; loggedIn?: boolean; tunnelUrl?: string }>('/api/tunnel/tailscale-check').catch(() => ({
      installed: false,
      loggedIn: false,
    })),
  // Installs the Tailscale CLI in place. The route streams newline-delimited
  // JSON progress, so this reads the response body rather than awaiting a
  // single JSON parse — the point is the progress the operator sees.
  installTailscale: (onProgress?: (step: string) => void) =>
    (async () => {
      const res = await fetch('/api/tunnel/tailscale-install', {
        method: 'POST',
        headers: getAuthHeaders(),
        credentials: 'same-origin'
      })
      if (!res.ok) {
        const text = await res.text().catch(() => '')
        throw new Error(text || `install failed with ${res.status}`)
      }
      const reader = res.body?.getReader()
      if (!reader) throw new Error('no progress stream')
      const decoder = new TextDecoder()
      let buffer = ''
      let last: { step?: string; message?: string; output?: string } = {}
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() ?? ''
        for (const line of lines) {
          if (!line.trim()) continue
          try {
            last = JSON.parse(line) as { step?: string; message?: string; output?: string }
          } catch {
            continue
          }
          onProgress?.(last.message ?? last.step ?? '')
        }
      }
      if (last.step === 'error') {
        throw new Error(last.message ?? 'install failed')
      }
      return last
    })(),
  enableTailscale: (payload?: { authKey?: string; authMode?: string }) =>
    request<{
      success?: boolean
      tunnelUrl?: string
      needsLogin?: boolean
      authUrl?: string
      funnelNotEnabled?: boolean
      error?: string
      repairTunnelOrigin?: boolean
    }>('/api/tunnel/tailscale-enable', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),
  disableTailscale: () =>
    request<{ success?: boolean; error?: string }>('/api/tunnel/tailscale-disable', {
      method: 'POST',
    }),

  // Headroom
  getHeadroomStatus: () =>
    request<HeadroomStatusResponse>('/api/headroom/status'),
  getHeadroomExtras: (log = false) =>
    request<HeadroomExtrasResponse>(`/api/headroom/extras${log ? '?log=1' : ''}`),
  startHeadroom: () =>
    request<{ success?: boolean; pid?: number; error?: string }>('/api/headroom/start', {
      method: 'POST',
    }),
  stopHeadroom: () =>
    request<{ success?: boolean; error?: string }>('/api/headroom/stop', {
      method: 'POST',
    }),
  restartHeadroom: () =>
    request<{ success?: boolean; pid?: number; error?: string }>('/api/headroom/restart', {
      method: 'POST',
    }),
  installHeadroomExtras: (extras: string[]) =>
    request<HeadroomExtrasResponse>('/api/headroom/extras', {
      method: 'POST',
      body: JSON.stringify({ extras }),
    }),
  uninstallHeadroomExtras: (extras: string[]) =>
    request<HeadroomExtrasResponse>('/api/headroom/extras', {
      method: 'DELETE',
      body: JSON.stringify({ extras }),
    }),
  // Proxy Pools
  // No .catch(() => []) here: swallowing the failure made the page render the
  // "No proxy pool entries yet" empty state for a load error, so an operator
  // could believe their pools were gone. The view owns the error + retry.
  getProxyPools: (includeUsage = true) =>
    request<{ proxyPools: ProxyPool[] }>(`/api/proxy-pools${includeUsage ? '?includeUsage=true' : ''}`)
      .then((res) => res.proxyPools || []),
  createProxyPool: (payload: Partial<ProxyPool>) =>
    request<ProxyPool>('/api/proxy-pools', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateProxyPool: (id: string, payload: Partial<ProxyPool>) =>
    request<{ success: boolean }>(`/api/proxy-pools/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  deleteProxyPool: (id: string) =>
    request<{ success: boolean }>(`/api/proxy-pools/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  testProxyPool: (id: string) =>
    request<{
      success: boolean
      status?: string
      latency?: number
      error?: string
      alive?: number
      total?: number
    }>(
      `/api/proxy-pools/${encodeURIComponent(id)}/test`,
      { method: 'POST' }
    ),
  // N14 harvest: bulk ingest + probe, keeping the alive entries.
  harvestProxyPool: (id: string, payload: { proxies: string[]; probe?: boolean; dropDead?: boolean }) =>
    request<{ added: number; alive: number; dropped: number; poolSize: number; results: { url: string; status: string }[] }>(
      `/api/proxy-pools/${encodeURIComponent(id)}/harvest`,
      { method: 'POST', body: JSON.stringify(payload) }
    ),
  deployVercelRelay: (payload: { vercelToken: string; projectName?: string }) =>
    request<{ success?: boolean; proxyUrl?: string; deployUrl?: string; error?: string }>('/api/proxy-pools/vercel-deploy', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deployCloudflareRelay: (payload: { accountId: string; apiToken: string; projectName?: string }) =>
    request<{ success?: boolean; proxyUrl?: string; deployUrl?: string; error?: string }>('/api/proxy-pools/cloudflare-deploy', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deployDenoRelay: (payload: { denoToken: string; orgDomain: string; projectName?: string }) =>
    request<{ success?: boolean; proxyUrl?: string; deployUrl?: string; error?: string }>('/api/proxy-pools/deno-deploy', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deployNetlifyRelay: (payload: { netlifyToken: string; projectName?: string }) =>
    request<{ success?: boolean; proxyUrl?: string; deployUrl?: string; error?: string }>('/api/proxy-pools/netlify-deploy', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // CLI Tools status
  getCliToolsStatuses: () =>
    request<Record<string, { installed?: boolean; version?: string | null; has9Router?: boolean } | null>>(
      '/api/cli-tools/all-statuses'
    ).catch(() => ({})),

  // Hermes per-profile configuration.
  // Hermes is usually absent, so the profile list degrades to an empty list
  // exactly like the status map above — the card hides its profile picker then.
  getHermesProfiles: () =>
    request<HermesProfilesResponse>('/api/cli-tools/hermes-profiles').catch(() => ({ profiles: [] })),
  getHermesSettings: (profile?: string) =>
    request<HermesSettingsResponse>(
      `/api/cli-tools/hermes-settings${profile ? `?profile=${encodeURIComponent(profile)}` : ''}`
    ),
  // `applyToAll` carries the endpoint to every 9router-wired profile; the
  // client splits it out because the two shapes share one endpoint.
  applyHermesSettings: (payload: HermesApplyPayload) =>
    request<HermesApplyResponse>('/api/cli-tools/hermes-settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  applyHermesToAll: (payload: HermesApplyPayload) =>
    request<HermesApplyResponse>('/api/cli-tools/hermes-settings', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ ...payload, applyToAll: true }),
    }),
  resetHermesSettings: (profile?: string) =>
    request<HermesResetResponse>('/api/cli-tools/hermes-settings', {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(profile ? { profile } : {}),
    }),
  // Auth
  checkRequireLogin: async (): Promise<RequireLoginResponse> => {
    // Probe 1/2: tunnel-aware endpoint first, then the plain auth status; if
    // both fail the safest assumption is an unlocked local dashboard.
    try {
      const res = await fetch('/api/settings/require-login')
      if (res.ok) {
        const data = await res.json()
        return {
          requireLogin: !!data.requireLogin,
          tunnelDashboardAccess: !!data.tunnelDashboardAccess,
          tunnelUrl: data.tunnelUrl,
          tailscaleUrl: data.tailscaleUrl,
          authenticated: !!data.authenticated,
        }
      }
    } catch {}
    try {
      const res = await fetch('/api/auth/status')
      if (res.ok) {
        const data = await res.json()
        return {
          requireLogin: !!data.requireLogin,
          hasPassword: !!data.hasPassword,
          authMode: data.authMode,
          authenticated: !!data.authenticated,
        }
      }
    } catch {}
    return { requireLogin: false }
  },
  login: async (password: string, newPassword?: string): Promise<LoginResponse> =>
    postLogin('/api/auth/login', { password, ...(newPassword ? { newPassword } : {}) }),
  loginTotp: async (password: string, code: string, newPassword?: string): Promise<LoginResponse> =>
    postLogin('/api/auth/login/totp', {
      password,
      code,
      ...(newPassword ? { newPassword } : {}),
    }),
    // Cache Analytics
    /**
     * `period` bounds the totals, the breakdowns and the hourly trend together.
     * It was `trendHours` before, which bounded only the trend — the cards above
     * the chart were always all-time, whatever the chart was showing.
     */
    getCacheStats: (period = '24h') =>
      request<CacheStatsResponse>(`/api/cache?period=${encodeURIComponent(period)}`),
    deleteCache: (params?: { model?: string; signature?: string; staleMs?: number }) => {
      const sp = new URLSearchParams()
      if (params?.model) sp.set('model', params.model)
      if (params?.signature) sp.set('signature', params.signature)
      if (params?.staleMs) sp.set('staleMs', String(params.staleMs))
      const qs = sp.toString()
      return request<{ success: boolean; count?: number }>(`/api/cache${qs ? `?${qs}` : ''}`, {
        method: 'DELETE',
      })
    },
    getCacheEntries: (params?: {
      page?: number
      limit?: number
      search?: string
      model?: string
      sortBy?: string
      sortOrder?: string
    }) => {
      const sp = new URLSearchParams()
      if (params?.page) sp.set('page', String(params.page))
      if (params?.limit) sp.set('limit', String(params.limit))
      if (params?.search) sp.set('search', params.search)
      if (params?.model) sp.set('model', params.model)
      if (params?.sortBy) sp.set('sortBy', params.sortBy)
      if (params?.sortOrder) sp.set('sortOrder', params.sortOrder)
      const qs = sp.toString()
      return request<CacheEntriesResponse>(`/api/cache/entries${qs ? `?${qs}` : ''}`)
    },
    deleteCacheEntry: (id: string) =>
      request<{ success: boolean }>(`/api/cache/entries?id=${encodeURIComponent(id)}`, {
        method: 'DELETE',
      }),
    // Compression Analytics
    getCompressionAnalytics: (period = '24h') =>
      request<CompressionAnalyticsSummary>(
        `/api/analytics/compression?period=${encodeURIComponent(period)}`
      ),
  logout: async () => {
    try {
      await fetch('/api/auth/logout', { method: 'POST' })
    } catch {
      // Server-side revocation is best-effort: if it cannot be reached the
      // local session must still be cleared and the user signed out.
    }
    sessionStorage.removeItem('9routerx_auth')
    localStorage.removeItem('9routerx_auth')
  },
  // Jailbreak
  getJailbreak: () => request<JailbreakDoc>('/api/jailbreak'),
  saveJailbreak: (doc: {
    prompt: string
    geminiSafety: boolean
    source?: string
    keywords?: JailbreakKeyword[]
    excludes?: JailbreakKeyword[]
  }) =>
    request<{ success: boolean }>('/api/jailbreak', {
      method: 'PUT',
      body: JSON.stringify(doc),
    }),
  listJailbreakPresets: () => request<JailbreakDoc[]>('/api/jailbreak/presets'),
  saveJailbreakPreset: (preset: {
    id?: string
    name: string
    prompt: string
    geminiSafety: boolean
    source?: string
    kind?: string
    keywords?: JailbreakKeyword[]
    excludes?: JailbreakKeyword[]
    order?: number
  }) =>
    request<{ success: boolean }>('/api/jailbreak/presets', {
      method: 'PUT',
      body: JSON.stringify(preset),
    }),
  deleteJailbreakPreset: (id: string) =>
    request<{ success: boolean }>(`/api/jailbreak/presets/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  listJailbreakModels: () => request<Record<string, JailbreakModelConfig>>('/api/jailbreak/models'),
  setJailbreakModel: (id: string, presetId: string, enabled: boolean) =>
    request<{ success: boolean }>('/api/jailbreak/models', {
      method: 'PUT',
      body: JSON.stringify({ id, presetId, enabled }),
    }),
  deleteJailbreakModel: (id: string) =>
    request<{ ok: boolean; id: string }>('/api/jailbreak/models', {
      method: 'DELETE',
      body: JSON.stringify({ id }),
    }),
  getJailbreakExcludes: () => request<JailbreakExcludes>('/api/jailbreak/excludes'),
  saveJailbreakExcludes: (excludes: JailbreakKeyword[]) =>
    request<JailbreakExcludes>('/api/jailbreak/excludes', {
      method: 'PUT',
      body: JSON.stringify({ excludes }),
    }),
  importJailbreak: (target: string, name?: string) =>
    request<JailbreakImportResult>('/api/jailbreak/import', {
      method: 'POST',
      body: JSON.stringify({ target, name: name || undefined }),
    }),
  uploadJailbreakPreset: (file: File) => {
    const form = new FormData()
    form.append('file', file)
    return request<{ ok: boolean; preset: JailbreakImportEntry }>(
      '/api/jailbreak/presets/upload',
      { method: 'POST', body: form },
    )
  },
  previewJailbreak: (id: string, messages: { role: string; content: string }[]) =>
    request<{
      injected: boolean
      reason: string
      presetId?: string
      presetName?: string
      prompt?: string
      messages: { role: string; content: string }[]
    }>('/api/jailbreak/preview', {
      method: 'POST',
      body: JSON.stringify({ id, messages }),
    }),
  reorderJailbreakPresets: (order: string[]) =>
    request<{ ok: boolean }>('/api/jailbreak/presets/order', {
      method: 'PUT',
      body: JSON.stringify({ order }),
    }),
  getJailbreakModelCatalog: () =>
    request<{ models: string[] }>('/api/jailbreak/models/catalog'),
  getJailbreakUsage: () =>
    request<{ usage: Record<string, number> }>('/api/jailbreak/usage'),
  explainJailbreak: (id: string) =>
    request<JailbreakMatch>('/api/jailbreak/resolve', {
      method: 'POST',
      body: JSON.stringify({ id }),
    }),
  duplicateJailbreakPreset: (id: string, newId?: string) =>
    request<{ ok: boolean; preset: JailbreakDoc }>(`/api/jailbreak/presets/${encodeURIComponent(id)}/duplicate`, {
      method: 'POST',
      body: JSON.stringify({ id: newId || '' }),
    }),
  exportProviderKeys: (providerId: string) =>
    request<{ connections: Array<{ id: string; name: string; authType: string; key: string }> }>(
      `/api/providers/${encodeURIComponent(providerId)}/export-keys`,
    ),
  testComboModels: async (id: string, opts?: { models?: string[]; kind?: string }) => {
    const result = await request<{
      comboId: string
      summary: { total: number; alive: number; dead: number; skipped?: number }
      results: Array<ComboModelTestResult & { model: string }>
    }>(`/api/combos/${encodeURIComponent(id)}/test-models`, {
      method: 'POST',
      body: JSON.stringify(opts || {}),
    })
    result.results?.forEach(normalizeProbeError)
    return result
  },

  // Notifications (Bell feed)
  getNotifications: (limit?: number) =>
    request<{ notifications: NotificationItem[]; unread: number }>(
      limit ? `/api/notifications?limit=${limit}` : '/api/notifications'
    ),
  getUnreadNotificationCount: () =>
    request<{ unread: number }>('/api/notifications/unread-count'),
  postNotifications: (body: { action: 'read' | 'ack' | 'clear'; id?: string; dedupeKey?: string; all?: boolean }) =>
    request<{ ok: boolean; unread: number }>('/api/notifications', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  ackNotifications: (body: { id?: string; dedupeKey?: string; all?: boolean }) =>
    request<{ ok: boolean; unread: number }>('/api/notifications/ack', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  scanNotifications: () =>
    request<{ created: string[]; at: string }>('/api/notifications/scan', {
      method: 'POST',
    }),

  // Security Log
  getSecurityLogs: (limit?: number, severity?: string) => {
    const params = new URLSearchParams()
    if (limit) params.set('limit', String(limit))
    if (severity) params.set('severity', severity)
    const qs = params.toString()
    return request<{ events: SecurityLogEntry[]; total: number; summary: SecurityLogSummary }>(
      qs ? `/api/security-log?${qs}` : '/api/security-log'
    )
  },
  clearSecurityLogs: () =>
    request<{ cleared: boolean }>('/api/security-log', {
      method: 'DELETE',
    }),

  // Teams (tenant cost centers)
  listTeams: (status?: string) =>
    request<{ teams: Team[] }>(status ? `/api/teams?status=${encodeURIComponent(status)}` : '/api/teams'),
  createTeam: (body: TeamWrite) =>
    request<Team>('/api/teams', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateTeam: (id: string, body: TeamWrite) =>
    request<Team>(`/api/teams/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  archiveTeam: (id: string) =>
    request<{ ok: boolean; archived: string }>(`/api/teams/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  teamUsage: (id: string, window?: { startDate?: string; endDate?: string }) => {
    const params = new URLSearchParams()
    if (window?.startDate) params.set('startDate', window.startDate)
    if (window?.endDate) params.set('endDate', window.endDate)
    const qs = params.toString()
    return request<TeamUsageReport>(`/api/teams/${encodeURIComponent(id)}/usage${qs ? `?${qs}` : ''}`)
  },
  setApiKeyBillingTeam: (keyId: string, teamId: string) =>
    request<{ ok: boolean; keyId: string; teamId: string }>(
      `/api/keys/${encodeURIComponent(keyId)}/billing-team`,
      {
        method: 'PUT',
        body: JSON.stringify({ teamId }),
      },
    ),
}
