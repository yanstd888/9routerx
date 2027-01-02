// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package models

// Meta represents a key-value meta record.
type Meta struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Setting represents a single settings record.
type Setting struct {
	ID   int    `json:"id"`
	Data string `json:"data"` // JSON string representation of the settings data
}

// ProviderConnection represents an upstream provider connection.
type ProviderConnection struct {
	ID       string  `json:"id"`
	Provider string  `json:"provider"`
	AuthType string  `json:"authType"`
	Name     *string `json:"name,omitempty"`
	Email    *string `json:"email,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	IsActive int     `json:"isActive"` // 0 or 1
	Data     string  `json:"data"`     // JSON string representing additional provider config
	// LastUsedAt / ConsecutiveUseCount back persistent round-robin. Upstream
	// keeps no in-memory rotation index: it sorts candidates by lastUsedAt and
	// writes the winner's stamp back (src/sse/services/auth.js:154-189), so the
	// rotation survives a restart and behaves the same in every process.
	LastUsedAt          *string `json:"lastUsedAt,omitempty"`
	ConsecutiveUseCount *int    `json:"consecutiveUseCount,omitempty"`
	RotationStamped     bool    `json:"-"` // This selection already advanced the persisted count.
	DisabledReason      string  `json:"disabledReason,omitempty"`
	DisabledAt          string  `json:"disabledAt,omitempty"`
	CreatedAt           string  `json:"createdAt"`
	UpdatedAt           string  `json:"updatedAt"`
}

// ProviderNode represents a deployment node / executor config.
type ProviderNode struct {
	ID        string  `json:"id"`
	Type      *string `json:"type,omitempty"`
	Name      *string `json:"name,omitempty"`
	Data      string  `json:"data"` // JSON string representing node details
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

// ProxyPool represents a pool of proxies.
type ProxyPool struct {
	ID         string  `json:"id"`
	IsActive   int     `json:"isActive"` // 0 or 1
	TestStatus *string `json:"testStatus,omitempty"`
	Data       string  `json:"data"` // JSON string representing proxy credentials and checks
	CreatedAt  string  `json:"createdAt"`
	UpdatedAt  string  `json:"updatedAt"`
}

// APIKey represents a client-facing authorization key.
type APIKey struct {
	ID        string  `json:"id"`
	Key       string  `json:"key"`
	Name      *string `json:"name,omitempty"`
	MachineID *string `json:"machineId,omitempty"`
	IsActive  int     `json:"isActive"` // 0 or 1
	CreatedAt string  `json:"createdAt"`
	// F-1 Rate Limiting
	RateLimitRPM         *int `json:"rateLimitRpm,omitempty"`
	RateLimitTPM         *int `json:"rateLimitTpm,omitempty"`
	RateLimitConcurrency *int `json:"rateLimitConcurrency,omitempty"`
	// F-1b Budget & queue. TokenQuota caps the key's cumulative
	// prompt+completion tokens across its lifetime (0 = unlimited).
	// QueueTimeoutMs is how long a request waits for a free concurrency slot
	// before it is refused; 0 falls back to the server default.
	TokenQuota     *int `json:"tokenQuota,omitempty"`
	QueueTimeoutMs *int `json:"queueTimeoutMs,omitempty"`
	// F-6 Argon2id hashing
	KeyHash    *string `json:"keyHash,omitempty"`
	LookupHash *string `json:"lookupHash,omitempty"`
	KeyDisplay *string `json:"keyDisplay,omitempty"`
	// F-14 Time-limit + resale metadata
	ExpiresAt  *string `json:"expiresAt,omitempty"`
	LastUsedAt *string `json:"lastUsedAt,omitempty"`
	UsedCount  *int    `json:"usedCount,omitempty"`
	Metadata   *string `json:"metadata,omitempty"`
	// F-3 Plans: id of the reusable policy template this key inherits from.
	// Empty means no plan; plan values are defaults the key can override.
	PlanID *string `json:"planId,omitempty"`
	// F-2 Budget: per-period spend ceiling. LimitMicros is USD micros and
	// LimitTokens is prompt+completion tokens, both measured over BudgetPeriod
	// (daily|weekly|monthly|total). AlertPct is the spend percentage at which
	// a warning header is raised and HardCutoff refuses with 402 once the
	// period budget is spent. 0/"" means "not set", which leaves the plan's
	// value in charge.
	LimitMicros  int64  `json:"limitMicros,omitempty"`
	LimitTokens  int64  `json:"limitTokens,omitempty"`
	BudgetPeriod string `json:"budgetPeriod,omitempty"`
	AlertPct     int    `json:"alertPct,omitempty"`
	HardCutoff   bool   `json:"hardCutoff,omitempty"`
	// serenhope per-key governance columns (port(serenhope), apiKeysRepo.js).
	// DailyCostLimit is a USD-per-UTC-day ceiling on the key's spend; CostSpent
	// accumulates the realized cost under CostDay, the UTC date the spend
	// belongs to (a stale CostDay reads as zero spend — the reset is lazy).
	// IPWhitelist is a JSON array of IP/CIDR strings that may use the key
	// (empty allows every address), SystemPrompt is injected per request on
	// the client's wire format, and Permissions is a JSON object naming the
	// endpoint families the key may call. RequestLimit caps requests per
	// RequestResetInterval minutes with UsedRequests/RequestResetAt tracking
	// the counter and its window; a zero interval means the cap is lifetime.
	DailyCostLimit       float64 `json:"dailyCostLimit,omitempty"`
	CostSpent            float64 `json:"costSpent,omitempty"`
	CostDay              string  `json:"costDay,omitempty"`
	IPWhitelist          string  `json:"ipWhitelist,omitempty"`
	SystemPrompt         string  `json:"systemPrompt,omitempty"`
	Permissions          string  `json:"permissions,omitempty"`
	RequestLimit         int64   `json:"requestLimit,omitempty"`
	UsedRequests         int64   `json:"usedRequests,omitempty"`
	RequestResetInterval int     `json:"requestResetInterval,omitempty"`
	RequestResetAt       string  `json:"requestResetAt,omitempty"`
}

// Combo represents a multi-model routing combinated alias.
type Combo struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Kind      *string `json:"kind,omitempty"`
	Models    string  `json:"models"`   // JSON string representing model selection details
	Strategy  string  `json:"strategy"` // routing strategy: "fallback", "round-robin", "capacity", "fusion"
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
	// MatchRules is the raw JSON of the combo's smart rules. Empty means the
	// combo has none, which is every combo written before the feature.
	MatchRules string `json:"matchRules,omitempty"`
	// AutoMembers is derived, never stored: the models the rules currently
	// own. The dashboard badges them so an operator can tell a managed member
	// from one they pinned by hand.
	AutoMembers []string `json:"autoMembers,omitempty"`
	// Families is derived, never stored (N9): the distinct model families in
	// ladder order. CrossFamily flags a ladder that mixes them — fallbacks
	// that cross a family behave differently (tokenizer, prompt cache,
	// capability set), and the editor surfaces that before it bites.
	Families    []string `json:"families,omitempty"`
	CrossFamily bool     `json:"crossFamily,omitempty"`
	// BudgetLimitMicros is the combo's spend ceiling for one budget period,
	// in USD micros; zero means unbounded, which is every combo written
	// before the feature. BudgetPeriod names the window (budget package
	// periods) and only matters while the ceiling is armed.
	BudgetLimitMicros int64  `json:"budgetLimitMicros,omitempty"`
	BudgetPeriod      string `json:"budgetPeriod,omitempty"`
	// MemberHealth is derived, never stored: per-member last known state
	// so a dead/cooldown member is visible before traffic falls through.
	MemberHealth []ComboMemberHealth `json:"memberHealth,omitempty"`
}

// ComboMemberHealth is one combo member's derived health snapshot.
type ComboMemberHealth struct {
	Member    string `json:"member"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Status    string `json:"status"` // ok | cooldown | error | disabled | no-connection | nested-combo | unknown
	LastError string `json:"lastError,omitempty"`
	LastAt    string `json:"lastAt,omitempty"`
	Until     string `json:"until,omitempty"`
}

// DashboardToken is one operator-minted dashboard access token (N5 RBAC).
// The hashes never leave the database: ListDashboardTokens projects the
// public fields only, and the plaintext is shown exactly once, at mint time.
type DashboardToken struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	RevokedAt  string `json:"revokedAt,omitempty"`
}

// KV represents a scoped key-value store entry.
type KV struct {
	Scope string `json:"scope"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// UsageHistory represents logged usage metrics for a request.
type UsageHistory struct {
	ID               int64   `json:"id"`
	Timestamp        string  `json:"timestamp"`
	Provider         *string `json:"provider,omitempty"`
	Model            *string `json:"model,omitempty"`
	ConnectionID     *string `json:"connectionId,omitempty"`
	APIKey           *string `json:"apiKey,omitempty"`
	Endpoint         *string `json:"endpoint,omitempty"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	Cost             float64 `json:"cost"`
	Status           *string `json:"status,omitempty"`
	Tokens           *string `json:"tokens,omitempty"` // JSON metadata on pricing / raw details
	Meta             *string `json:"meta,omitempty"`   // Extra metadata JSON
}

// UsageDaily represents aggregated usage per day.
type UsageDaily struct {
	DateKey string `json:"dateKey"`
	Data    string `json:"data"` // JSON string representing daily stats details
}

// RequestDetail represents the cached payload/response logs of requests.
type RequestDetail struct {
	ID           string  `json:"id"`
	Timestamp    string  `json:"timestamp"`
	Provider     *string `json:"provider,omitempty"`
	Model        *string `json:"model,omitempty"`
	ConnectionID *string `json:"connectionId,omitempty"`
	Status       *string `json:"status,omitempty"`
	Data         string  `json:"data"` // JSON representation of request/response payload
}
