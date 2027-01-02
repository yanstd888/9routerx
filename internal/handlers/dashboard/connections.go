// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/updater"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/samber/lo"
)

// HandleGetConnections handles GET /api/connections.
// Returns a JSON list of all connections with secrets stripped: connection
// `data` blobs carry apiKey/accessToken/refreshToken/authToken, and this
// endpoint is reachable with a low-privilege client API key — full rows must
// never leave the server (same sanitizer as the paged providers endpoint).
func (h *DashboardHandler) HandleGetConnections(w http.ResponseWriter, r *http.Request) {
	conns, err := h.Repo.ListProviderConnections(r.Context(), nil, false)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sanitized := make([]map[string]any, 0, len(conns))
	for _, c := range conns {
		if c == nil {
			continue
		}
		sanitized = append(sanitized, sanitizeProviderConnection(c))
	}
	handlerutil.WriteJSON(w, http.StatusOK, sanitized)
}

// HandleGetProvidersClient handles GET /api/providers and GET /api/providers/client.
// Mirrors upstream 9router providers/client route: usage-eligible connections
// only, with provider/accountStatus filters, priority|provider sort, and
// page/pageSize pagination plus providerOptions and totals.
func (h *DashboardHandler) HandleGetProvidersClient(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	providerFilter := q.Get("provider")
	if providerFilter == "" {
		providerFilter = "all"
	}
	accountStatus := q.Get("accountStatus")
	if accountStatus == "" {
		accountStatus = "all"
	}
	sortMode := q.Get("sort")
	if sortMode == "" {
		sortMode = "priority"
	}
	page := parsePositiveIntQuery(q.Get("page"), 1)
	pageSize := parsePositiveIntQuery(q.Get("pageSize"), defaultProvidersPageSize)
	if pageSize > maxProvidersPageSize {
		pageSize = maxProvidersPageSize
	}

	// Restrict the read before opening vault slots. Options and totals still
	// need every usage-supported provider, even on a filtered page.
	conns, err := h.Repo.ListProviderConnections(r.Context(), usageSupportedProviders, false)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	eligible := make([]*models.ProviderConnection, 0, len(conns))
	for _, c := range conns {
		if c != nil && isUsageEligibleConnection(c) {
			eligible = append(eligible, c)
		}
	}
	providerOptions := uniqueSortedProviders(eligible)
	providerFiltered := make([]*models.ProviderConnection, 0, len(eligible))
	for _, c := range eligible {
		if providerFilter == "all" || c.Provider == providerFilter {
			providerFiltered = append(providerFiltered, c)
		}
	}
	accountFiltered := make([]*models.ProviderConnection, 0, len(providerFiltered))
	for _, c := range providerFiltered {
		// "active" means the account can serve a request, not that the toggle
		// is on. A credit-exhausted connection with isActive=1 is not active,
		// so filtering on the toggle alone hides the accounts the operator
		// most needs to see.
		active := providers.IsEffectivelyActive(c.IsActive, "", providers.HasActiveCooldown(c.Data))
		if accountStatus == "active" && !active {
			continue
		}
		if accountStatus == "inactive" && active {
			continue
		}
		accountFiltered = append(accountFiltered, c)
	}
	sortProviderConnections(accountFiltered, sortMode)

	total := len(accountFiltered)
	totalPages := 1
	if total > 0 {
		totalPages = (total + pageSize - 1) / pageSize
	}
	currentPage := page
	if currentPage > totalPages {
		currentPage = totalPages
	}
	start := (currentPage - 1) * pageSize
	end := start + pageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	pageConns := accountFiltered[start:end]
	sanitized := make([]map[string]any, 0, len(pageConns))
	for _, c := range pageConns {
		sanitized = append(sanitized, sanitizeProviderConnection(c))
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"connections":     sanitized,
		"providerOptions": providerOptions,
		"pagination": map[string]any{
			"page": currentPage, "pageSize": pageSize, "total": total, "totalPages": totalPages,
		},
		"totals": map[string]any{
			"eligibleConnections": len(eligible), "providerFilteredConnections": len(providerFiltered),
		},
	})
}

const (
	defaultProvidersPageSize = 20
	maxProvidersPageSize     = 500
)

// usageSupportedProviders mirrors upstream USAGE_SUPPORTED_PROVIDERS
// (registry features.usage).
var usageSupportedProviders = []string{
	"antigravity", "claude", "codebuddy-cn", "codebuddy-intl", "codex",
	"commandcode", "deepseek", "gemini-cli", "gemini-web", "github", "glm", "glm-cn",
	"grok-cli", "groq", "jetbrains", "kimi", "kiro", "minimax", "minimax-cn", "minimax-code",
	"minimax-code-global", "ollama",
	"opencode-go", "opencode-zen", "qoder", "qoder-cn", "qoder-team", "trae",
	"vercel-ai-gateway", "xiaomi-mimo", "zed",
	"zcode",
}

// usageApikeyProviders mirrors upstream USAGE_APIKEY_PROVIDERS
// (registry features.usageApikey).
var usageApikeyProviders = []string{
	"codebuddy-cn", "codebuddy-intl", "commandcode", "deepseek", "gemini-web", "glm",
	"glm-cn", "groq", "kimi", "kiro", "minimax", "minimax-cn", "ollama",
	"opencode-go", "opencode-zen", "qoder", "qoder-cn", "qoder-team", "vercel-ai-gateway",
	"xiaomi-mimo",
}

func strSliceContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func isUsageEligibleConnection(c *models.ProviderConnection) bool {
	if !strSliceContains(usageSupportedProviders, c.Provider) {
		return false
	}
	return c.AuthType == "oauth" || strSliceContains(usageApikeyProviders, c.Provider)
}

func uniqueSortedProviders(conns []*models.ProviderConnection) []string {
	set := map[string]struct{}{}
	for _, c := range conns {
		set[c.Provider] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func sortProviderConnections(conns []*models.ProviderConnection, sortMode string) {
	order := map[string]int{}
	for i, p := range usageSupportedProviders {
		order[p] = i
	}
	priorityOf := func(c *models.ProviderConnection) int {
		if c.Priority != nil {
			return *c.Priority
		}
		return 0
	}
	sort.SliceStable(conns, func(i, j int) bool {
		a, b := conns[i], conns[j]

		// 1. Always group by Provider first so accounts of the same provider stay contiguous
		if a.Provider != b.Provider {
			oa, oka := order[a.Provider]
			if !oka {
				oa = len(order)
			}
			ob, okb := order[b.Provider]
			if !okb {
				ob = len(order)
			}
			if oa != ob {
				return oa < ob
			}
			return a.Provider < b.Provider
		}

		// 2. Within the same provider, sort by priority
		if pa, pb := priorityOf(a), priorityOf(b); pa != pb {
			return pa < pb
		}

		// 3. Tie-breaker by name ascending
		nameA := ""
		if a.Name != nil {
			nameA = *a.Name
		}
		nameB := ""
		if b.Name != nil {
			nameB = *b.Name
		}
		return nameA < nameB
	})
}

func parsePositiveIntQuery(v string, fallback int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return n
	}
	return fallback
}

var longTokenPattern = regexp.MustCompile(`[A-Za-z0-9_-]{32,}`)

// maskConnectionName mirrors upstream maskName: long token-like names are truncated.
func maskConnectionName(name string) string {
	if handlerutil.RuneCount(name) > 16 && longTokenPattern.MatchString(name) {
		return handlerutil.RunePrefix(name, 8) + "***"
	}
	return name
}

// maskConnectionSecret renders a stored credential as a non-reversible hint for
// the edit-connection form (issue #154): enough to confirm *which* key is on
// file, never enough to replay it. Same shape as maskClientKey, which the
// dashboard already uses for client API keys.
//
// The mask keeps the credential's exact length. Collapsing the middle to a
// single ellipsis told the reader two things it had no business knowing: that
// the secret was longer than twelve characters, and roughly how much longer. A
// mask whose length tracks the thing it hides is not a mask — it is a length
// oracle.
func maskConnectionSecret(secret string) string {
	n := handlerutil.RuneCount(secret)
	if n <= 12 {
		return "***"
	}
	const prefix = 6
	const suffix = 4
	return handlerutil.RunePrefix(secret, prefix) +
		strings.Repeat("•", n-prefix-suffix) +
		handlerutil.RuneSuffix(secret, suffix)
}

// connectionSecretHint returns the credential a connection actually
// authenticates with, in the precedence the runtime uses: the OAuth access
// token first (falling back to the mirrored apiKey), then the plain apiKey.
func connectionSecretHint(data map[string]any) string {
	for _, field := range []string{"accessToken", "apiKey"} {
		if v, ok := data[field].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// maskURLUserInfo replaces embedded user:password with a marker, keeping the
// scheme, host and port the dashboard renders. The read scope is refused
// secret material, and a proxy URL's userinfo is exactly that.
func maskURLUserInfo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return stripUserInfo(raw)
	}
	if u.User == nil {
		return raw
	}
	u.User = url.User("***")
	return u.String()
}

// stripUserInfo drops the userinfo section of a URL the parser rejected.
// url.Parse returns a nil URL on malformed input, so the raw value is all
// there is; cut everything between the scheme separator and the last '@'
// before the first '/', '?' or '#'. A value with no scheme separator but an
// '@' collapses to a constant marker, since its userinfo cannot be located.
func stripUserInfo(raw string) string {
	sep := strings.Index(raw, "://")
	if sep < 0 {
		if strings.Contains(raw, "@") {
			return "***"
		}
		return raw
	}
	rest := raw[sep+3:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return raw
	}
	return raw[:sep+3] + authority[at+1:] + rest[end:]
}

// sanitizeProviderConnection mirrors upstream sanitize(): only safe fields,
// secrets in data JSON never leave the server.
func sanitizeProviderConnection(c *models.ProviderConnection) map[string]any {
	safe := map[string]any{
		"id": c.ID, "provider": c.Provider, "authType": c.AuthType,
		"isActive": c.IsActive, "createdAt": c.CreatedAt, "updatedAt": c.UpdatedAt,
	}
	if c.Name != nil {
		safe["name"] = maskConnectionName(*c.Name)
	}
	if c.Email != nil {
		safe["email"] = *c.Email
	}
	if c.Priority != nil {
		safe["priority"] = *c.Priority
	}
	if strings.TrimSpace(c.Data) == "" {
		return safe
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(c.Data), &data); err != nil || data == nil {
		return safe
	}

	// Issue #154: the edit-connection form needs to show which credential is on
	// file so a blank field can mean "keep the current one". accessToken wins
	// where present, because that is the credential an OAuth connection
	// actually sends and usage_credentials.go falls back only the other way.
	// Only the mask leaves the server — the raw secret stays dropped.
	if secret := connectionSecretHint(data); secret != "" {
		safe["apiKeyMasked"] = maskConnectionSecret(secret)
	}
	for _, f := range []string{
		"displayName", "defaultModel", "testStatus", "lastError", "lastErrorAt",
		"errorCode", "expiresAt", "lastUsedAt", "consecutiveUseCount",
		"globalPriority", "plan", "message",
		// Operational (non-secret) state the dashboard renders: cooldown
		// badges (⏱), quota/rate-limit panels, model assignment. Secret
		// keys (apiKey/accessToken/refreshToken/authToken/...) stay dropped.
		"backoffLevel", "rateLimitedUntil", "rateLimit", "rateLimitsByModel",
		"freebuffModel", "assignedModel", "freebucks", "scheduleWeight",
	} {
		if v, ok := data[f]; ok && v != nil {
			if f == "lastError" {
				if m, isMap := v.(map[string]any); isMap {
					if msg := providerErrorMessage(m); msg != "" {
						safe[f] = msg
					} else if b, err := json.Marshal(m); err == nil {
						safe[f] = string(b)
					} else {
						safe[f] = fmt.Sprintf("%v", v)
					}
					if mdl, ok := m["model"].(string); ok && mdl != "" {
						safe["lastErrorModel"] = mdl
					}
					if src, ok := m["source"].(string); ok && src != "" {
						safe["lastErrorSource"] = src
					}
				} else if s, isStr := v.(string); isStr {
					safe[f] = s
				} else {
					safe[f] = fmt.Sprintf("%v", v)
				}
			} else {
				safe[f] = v
			}
		}
	}
	for k, v := range data {
		if strings.HasPrefix(k, "modelLock_") && v != nil {
			safe[k] = v
		}
	}
	if psd, ok := data["providerSpecificData"].(map[string]any); ok {
		out := map[string]any{}
		for _, f := range []string{
			"baseUrl", "azureEndpoint", "deployment", "apiVersion", "accountId",
			"region", "projectId", "resourceUrl", "proxyPoolId",
			"connectionProxyEnabled", "connectionProxyUrl", "connectionNoProxy",
			"githubLogin", "githubName", "githubEmail", "githubUserId", "gheUrl",
			"username", "firstName", "lastName", "authMethod", "authKind",
			"profileArn", "accessKeyId", "profile",
		} {
			if v, ok := psd[f]; ok && v != nil {
				// Any of these can carry a URL with userinfo (baseUrl,
				// azureEndpoint, resourceUrl, gheUrl, connectionProxyUrl, ...).
				// Mask every string instead of keeping a field list that the
				// next URL field would silently fall out of.
				if s, isStr := v.(string); isStr {
					out[f] = maskURLUserInfo(s)
				} else {
					out[f] = v
				}
			}
		}
		if len(out) > 0 {
			safe["providerSpecificData"] = out
		}
	}
	// The add-key modal stores the binding at the top level. Mirror the
	// resolver's precedence in the nested field the dashboard reads.
	if poolID, _ := data["proxyPoolId"].(string); poolID != "" && poolID != "__none__" {
		mergeMapField(safe, "providerSpecificData", map[string]any{"proxyPoolId": poolID})
	}
	// Effective status: the toggle being on is not evidence the account
	// works. Derived from testStatus + live cooldown + stored lastError with
	// the same vocabulary the request path uses, so the dashboard stops
	// counting a credit-exhausted account as connected.
	lastError, _ := safe["lastError"].(string)
	effective := providers.EffectiveStatusWithError(c.IsActive, fmt.Sprintf("%v", safe["testStatus"]), providers.HasActiveCooldown(c.Data), lastError)
	safe["effectiveStatus"] = effective
	safe["isEffectivelyActive"] = providers.IsEffectivelyActiveWithError(c.IsActive, fmt.Sprintf("%v", safe["testStatus"]), providers.HasActiveCooldown(c.Data), lastError)
	safe["statusVariant"] = providers.StatusVariant(c.IsActive, effective)
	return safe
}

// createConnectionRequest is the POST /api/connections body. Beyond the legacy
// id/provider/authType/name/apiKey/data fields it accepts what the dashboard
// add-key modal sends, mirroring upstream POST /api/providers: priority,
// providerSpecificData, testStatus and proxyPoolId.
type createConnectionRequest struct {
	ID                   string         `json:"id"`
	Provider             string         `json:"provider"`
	AuthType             string         `json:"authType"`
	Name                 string         `json:"name"`
	DisplayName          string         `json:"displayName"`
	APIKey               string         `json:"apiKey"`
	TestStatus           string         `json:"testStatus"`
	ProxyPoolID          string         `json:"proxyPoolId"`
	Priority             *int           `json:"priority"`
	DefaultModel         string         `json:"defaultModel"`
	ProviderSpecificData map[string]any `json:"providerSpecificData"`
	Data                 any            `json:"data"`
	// AllowOverwrite (or its legacy `overwrite` spelling) states that a
	// name collision is intended. A request carrying an id is already an
	// explicit edit and never needs the flag.
	AllowOverwrite bool `json:"allowOverwrite"`
	Overwrite      bool `json:"overwrite"`
	// Replace states that a duplicate-account collision is intended: the
	// existing connection is refreshed in place instead of a second row being
	// inserted for the same account.
	Replace bool `json:"replace"`
}

// normalizeProxyPoolIDs validates an ordered multi-pool binding:
// providerSpecificData.proxyPoolIds is an array of existing pool ids, at most
// 16 after deduplication. Order is preserved (it is the rotation order), empty
// and "__none__" entries are dropped, and an empty result is a valid unbind.
func (h *DashboardHandler) normalizeProxyPoolIDs(raw any) ([]string, error) {
	var entries []string
	switch v := raw.(type) {
	case nil:
		return nil, nil
	case []string:
		entries = v
	case []any:
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("proxyPoolIds must be an array of strings")
			}
			entries = append(entries, s)
		}
	default:
		return nil, fmt.Errorf("proxyPoolIds must be an array of strings")
	}
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, id := range entries {
		id = strings.TrimSpace(id)
		if id == "" || id == "__none__" || seen[id] {
			continue
		}
		if id == db.ProxyPoolAllSentinel {
			// Resolved against the live active set at request time; storing the
			// snapshot would go stale as pools are added or disabled.
			return []string{db.ProxyPoolAllSentinel}, nil
		}
		seen[id] = true
		if len(out) >= 16 {
			return nil, fmt.Errorf("proxyPoolIds exceeds 16 entries")
		}
		pool, err := h.Repo.GetProxyPool(id)
		if err != nil || pool == nil {
			return nil, fmt.Errorf("proxy pool not found: %s", id)
		}
		out = append(out, id)
	}
	return out, nil
}

// validateConnectionBaseURL applies the probe path's SSRF rule to the
// baseUrl(s) about to be stored on a connection: cloud metadata is always
// refused, and private or loopback targets only under the operator's existing
// opt-ins (or a dashboard request from the same machine). Keeping this helper
// next to the probe check means create, update and probe share one rule.
func validateConnectionBaseURL(r *http.Request, data string) error {
	if strings.TrimSpace(data) == "" {
		return nil
	}
	var payload map[string]any
	if json.Unmarshal([]byte(data), &payload) != nil {
		// A legacy opaque data string is stored verbatim; it has no
		// parseable baseUrl for the resolver to use.
		return nil
	}
	var baseURLs []string
	collect := func(v any) {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			baseURLs = append(baseURLs, strings.TrimSpace(s))
		}
	}
	collect(payload["baseUrl"])
	if psd, ok := payload["providerSpecificData"].(map[string]any); ok {
		collect(psd["baseUrl"])
	}
	for _, baseURL := range baseURLs {
		if handlerutil.IsCloudMetadataURL(r.Context(), baseURL) {
			return errors.New("base URL is not allowed")
		}
		if !probeAllowLocal(r) {
			if err := handlerutil.AssertPublicURL(baseURL); err != nil {
				return errors.New("base URL is not allowed")
			}
		}
	}
	return nil
}

// isCompatibleNodeProviderID reports whether providerID names a custom
// provider node rather than a registry provider.
func isCompatibleNodeProviderID(providerID string) bool {
	return strings.HasPrefix(providerID, "openai-compatible-") ||
		strings.HasPrefix(providerID, "anthropic-compatible-") ||
		strings.HasPrefix(providerID, "custom-embedding-")
}

// mergeConnectionPayload returns the MutateConnectionData callback used when a
// create overwrites an existing row: the stored payload is replaced by the
// incoming one, except that a proxy-pool binding the caller did not mention is
// kept. The login modal never carries proxyPoolId, so a plain overwrite unbound
// the operator's pool after every re-login; an explicit unbind goes through the
// edit path. The callback can run again after a SQLITE_BUSY retry, so it
// rebuilds its map from scratch instead of editing the previous attempt's.
func mergeConnectionPayload(dataStr string, hasProxyPoolField bool) func(map[string]any) error {
	return func(fields map[string]any) error {
		next := make(map[string]any)
		if err := json.Unmarshal([]byte(dataStr), &next); err != nil {
			return fmt.Errorf("decode connection data: %w", err)
		}
		if _, inData := next["proxyPoolId"]; !hasProxyPoolField && !inData {
			if prevPool, _ := fields["proxyPoolId"].(string); strings.TrimSpace(prevPool) != "" {
				next["proxyPoolId"] = prevPool
				if prevPSD, ok := fields["providerSpecificData"].(map[string]any); ok {
					if prevPSDPool, _ := prevPSD["proxyPoolId"].(string); strings.TrimSpace(prevPSDPool) != "" {
						mergeMapField(next, "providerSpecificData", map[string]any{"proxyPoolId": prevPSDPool})
					}
				}
			}
		}
		clear(fields)
		for key, value := range next {
			fields[key] = value
		}
		return nil
	}
}

// HandleCreateConnection handles POST /api/connections.
// Builds the connection data payload (apiKey + providerSpecificData +
// testStatus + proxyPoolId) and inserts the row with an explicit priority.
func (h *DashboardHandler) HandleCreateConnection(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var req createConnectionRequest
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	}
	// A create body that carries proxyPoolId at all — even as null or "" — is
	// an explicit statement about the binding, so the overwrite path must not
	// second-guess it. Its absence is what a re-login sends.
	rawCreate := map[string]any{}
	if len(body) > 0 {
		_ = json.Unmarshal(body, &rawCreate)
	}
	_, hasProxyPoolField := rawCreate["proxyPoolId"]

	if req.Provider == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing provider")
		return
	}
	// An id in the body means the caller is editing a known connection; its
	// absence is what makes this a create, and a create must not quietly
	// replace an existing one.
	explicitID := req.ID != ""
	if !explicitID {
		req.ID = uuid.New().String()
	}
	if req.AuthType == "" {
		req.AuthType = "apikey"
	}
	name := req.Name
	if name == "" {
		name = req.DisplayName
	}

	dataMap, rawData := decodeConnectionData(req.Data)
	if dataMap == nil {
		dataMap = make(map[string]any)
	}

	apiKey := req.APIKey
	if apiKey == "" {
		if k, ok := dataMap["apiKey"].(string); ok {
			apiKey = k
		}
	}
	if apiKey != "" {
		dataMap["apiKey"] = apiKey
	}
	if len(req.ProviderSpecificData) > 0 {
		if rawIDs, present := req.ProviderSpecificData["proxyPoolIds"]; present {
			ids, verr := h.normalizeProxyPoolIDs(rawIDs)
			if verr != nil {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, verr.Error())
				return
			}
			if len(ids) == 0 {
				delete(req.ProviderSpecificData, "proxyPoolIds")
			} else {
				req.ProviderSpecificData["proxyPoolIds"] = ids
			}
		}
		dataMap["providerSpecificData"] = req.ProviderSpecificData
	}
	if req.TestStatus != "" {
		dataMap["testStatus"] = req.TestStatus
	}
	if req.ProxyPoolID != "" {
		dataMap["proxyPoolId"] = req.ProxyPoolID
	}
	// Upstream POST /api/providers stores the compatible node's default model
	// alongside the key (AddApiKeyModal sends defaultModel for compatible nodes).
	if req.DefaultModel != "" {
		dataMap["defaultModel"] = req.DefaultModel
	}

	// Upstream POST /api/providers rebuilds providerSpecificData from the node
	// row for compatible providers: the node owns the public prefix, endpoint
	// and name. If a connection is stored without them, /v1/models falls back
	// to the internal "openai-compatible-chat-<uuid>" id, which is not a model
	// alias any client can use. Keep unrelated keys the modal sent (for example
	// assignedModel) while replacing the node-owned ones.
	if isCompatibleNodeProviderID(req.Provider) {
		node, nodeData, err := h.Repo.GetProviderNodeByID(req.Provider)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if node == nil {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "Provider node not found")
			return
		}
		if nodeData == nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Provider node data is invalid")
			return
		}
		psd, _ := dataMap["providerSpecificData"].(map[string]any)
		if psd == nil {
			psd = make(map[string]any)
		}
		psd["prefix"] = nodeData.Prefix
		nodeType := ""
		if node.Type != nil {
			nodeType = *node.Type
		}
		if nodeType == "openai-compatible" {
			psd["apiType"] = nodeData.APIType
		} else {
			delete(psd, "apiType")
		}
		psd["baseUrl"] = nodeData.BaseURL
		if node.Name != nil {
			psd["nodeName"] = *node.Name
		}
		dataMap["providerSpecificData"] = psd
	}

	dataStr := rawData
	if len(dataMap) > 0 {
		encoded, err := json.Marshal(dataMap)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, "failed to encode connection data")
			return
		}
		dataStr = string(encoded)
	}

	if err := validateConnectionBaseURL(r, dataStr); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// A create that reuses a name that is already in use used to replace the
	// stored key without a word: a script naming rows "Key 1", "Key 2", … kept
	// the existing pool entries and handed back a success. A caller that means
	// "change the key behind this name" passes an id or an explicit overwrite;
	// everyone else gets a typed 409 naming the row that would have been
	// replaced. #4311
	if !explicitID && req.AuthType == "apikey" && name != "" {
		existing, err := h.Repo.GetProviderConnectionByName(req.Provider, req.AuthType, name)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if existing != nil {
			if !req.AllowOverwrite && !req.Overwrite {
				handlerutil.WriteJSON(w, http.StatusConflict, map[string]any{
					"error": "A connection named \"" + name + "\" already exists for provider \"" +
						req.Provider + "\". Pass allowOverwrite: true to replace it.",
					"code":         "PROVIDER_NAME_CONFLICT",
					"existingId":   existing.ID,
					"existingName": existing.Name,
				})
				return
			}
			// Overwriting rewrites the row in place, keeping its id and its
			// place in the rotation; adding a second row with the same name would
			// leave the account picker with two candidates it cannot tell apart.
			// The merge runs against the row as stored inside one transaction:
			// the pool binding read from a snapshot taken earlier could
			// otherwise carry a stale payload over a concurrent token refresh.
			if rawData != "" {
				connName := ""
				if existing.Name != nil {
					connName = *existing.Name
				}
				err = h.Repo.ReplaceProviderConnectionPayload(existing.ID, connName, rawData)
			} else {
				err = h.Repo.MutateConnectionData(existing.ID, mergeConnectionPayload(dataStr, hasProxyPoolField))
			}
			if err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
				"status":   "ok",
				"id":       existing.ID,
				"replaced": existing.ID,
			})
			return
		}
	}

	// Re-running an OAuth flow for an account that is already connected used to
	// insert a second row. That is not cosmetic: the account fallback logic
	// walks connections in order and locks the failing one per model, so a
	// duplicate makes the router "fall back" to the same account's quota and
	// lock it twice.
	//
	// The default is to refuse with a 409 naming the row that already holds
	// this account, so the UI can offer "update that account instead" rather
	// than dead-ending. `replace: true` refreshes the existing connection in
	// place, keeping its id and priority and clearing the model locks that
	// described the old token.
	if !explicitID {
		if dup, dupData := h.findDuplicateConnection(req.Provider, dataMap); dup != nil {
			if !req.Replace {
				handlerutil.WriteJSON(w, http.StatusConflict, map[string]any{
					"error": "This account is already connected.",
					"code":  "duplicate",
					"duplicate": map[string]any{
						"existingId":   dup.ID,
						"existingName": connectionDisplayName(dup),
						"identityKind": IdentityOf(req.Provider, dupData).Kind,
					},
				})
				return
			}
			// Replace in place: the old failure state described the old token,
			// so keeping it would leave a healthy account cooling down.
			if err := h.Repo.ClearConnectionModelLocks(r.Context(), dup.ID); err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if rawData != "" {
				connName := ""
				if dup.Name != nil {
					connName = *dup.Name
				}
				err = h.Repo.ReplaceProviderConnectionPayload(dup.ID, connName, rawData)
			} else {
				err = h.Repo.MutateConnectionData(dup.ID, mergeConnectionPayload(dataStr, hasProxyPoolField))
			}
			if err != nil {
				handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
				"status":     "ok",
				"id":         dup.ID,
				"replaced":   true,
				"connection": sanitizeProviderConnection(dup),
			})
			return
		}
	}

	// Write-ahead audit: the create is trailed before it happens. The data
	// blob holds the credential, so the entry carries identity fields only.
	h.recordAudit(r, AuditActionCreateConnection, req.ID, nil, map[string]any{
		"id": req.ID, "provider": req.Provider, "name": name, "authType": req.AuthType,
	})
	if err := h.Repo.CreateProviderConnectionFull(req.ID, req.Provider, req.AuthType, name, req.Priority, dataStr); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"id":     req.ID,
	})
}

// decodeConnectionData normalises the legacy `data` field into a mutable map
// plus the raw string form for payloads that are not a JSON object (those are
// stored verbatim, as before).
func decodeConnectionData(data any) (map[string]any, string) {
	switch d := data.(type) {
	case nil:
		return nil, ""
	case string:
		var m map[string]any
		if err := json.Unmarshal([]byte(d), &m); err == nil {
			return m, ""
		}
		return nil, d
	case map[string]any:
		return d, ""
	default:
		encoded, err := json.Marshal(d)
		if err != nil {
			return nil, ""
		}
		var m map[string]any
		if err := json.Unmarshal(encoded, &m); err == nil {
			return m, ""
		}
		return nil, string(encoded)
	}
}

// HandleUpdateConnection handles PUT /api/connections/{id}.
// Parses name, priority, isActive, data and calls UpdateProviderConnection or SetConnectionStatus.
func (h *DashboardHandler) HandleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing connection id")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	defer func() { _ = r.Body.Close() }()

	var rawBody map[string]any
	if err := json.Unmarshal(body, &rawBody); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	existing, err := h.Repo.GetProviderConnectionByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "connection not found")
		return
	}

	_, hasName := rawBody["name"]
	_, hasPriority := rawBody["priority"]
	_, hasData := rawBody["data"]
	_, hasPSD := rawBody["providerSpecificData"]
	_, hasAssignedModel := rawBody["assignedModel"]
	_, hasProxyPool := rawBody["proxyPoolId"]
	// Issue #154: rotating the credential from the edit modal. Blank (or
	// whitespace-only) means "keep the stored key" — the modal shows it as a
	// mask and sends nothing when the user did not type one.
	newAPIKey := ""
	if s, ok := rawBody["apiKey"].(string); ok {
		newAPIKey = strings.TrimSpace(s)
	}
	hasAPIKey := newAPIKey != ""
	a, hasIsActive := rawBody["isActive"].(bool)

	// Weighted credential scheduling (B8): an integer weight stored in the
	// connection data blob (0 excludes the connection from rotation, absent =
	// egalitarian weight 1). null or "" clears the weight; a negative or
	// fractional value is refused instead of silently truncated.
	var scheduleWeight *int
	hasScheduleWeight := false
	if sw, present := rawBody["scheduleWeight"]; present {
		hasScheduleWeight = true
		switch v := sw.(type) {
		case nil:
		case string:
			if strings.TrimSpace(v) != "" {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "scheduleWeight must be a non-negative integer or null")
				return
			}
		case float64:
			if v < 0 || v != math.Trunc(v) {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "scheduleWeight must be a non-negative integer or null")
				return
			}
			w := int(v)
			scheduleWeight = &w
		default:
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "scheduleWeight must be a non-negative integer or null")
			return
		}
	}

	// Upstream normalizeProxyPoolUpdate: null/""/"__none__" unbinds, anything
	// else must reference an existing pool.
	proxyPoolID := ""
	unbindProxyPool := false
	if hasProxyPool {
		switch v := rawBody["proxyPoolId"].(type) {
		case nil:
			unbindProxyPool = true
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed == "" || trimmed == "__none__" {
				unbindProxyPool = true
			} else {
				proxyPoolID = trimmed
			}
		default:
			unbindProxyPool = true
		}
		if proxyPoolID != "" {
			pool, perr := h.Repo.GetProxyPool(proxyPoolID)
			if perr != nil || pool == nil {
				handlerutil.WriteJSONError(w, http.StatusBadRequest, "Proxy pool not found")
				return
			}
		}
	}

	// Fast path: if only updating active status
	if hasIsActive && !hasName && !hasPriority && !hasData && !hasPSD && !hasAssignedModel && !hasProxyPool && !hasAPIKey && !hasScheduleWeight {
		// Write-ahead audit with the state the toggle came from.
		h.recordAudit(r, AuditActionUpdateConnection, id,
			connectionAuditState(existing), map[string]any{"isActive": a})
		if err := h.Repo.SetConnectionStatus(id, a); err != nil {
			handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id, "isActive": a})
		return
	}

	name := ""
	if n, ok := rawBody["name"].(string); ok && n != "" {
		name = n
	} else if existing.Name != nil {
		name = *existing.Name
	}
	// A NULL priority must stay NULL. Defaulting it to 0 would sort this row
	// ahead of every other account (0 beats every positive rank) and silently
	// promote it to the top of the rotation on any unrelated edit — rename,
	// proxy assignment, model assignment.
	priority := existing.Priority
	if p, ok := rawBody["priority"].(float64); ok {
		priority = lo.ToPtr(int(p))
	}
	isActive := existing.IsActive == 1
	if hasIsActive {
		isActive = a
	}

	dataStr := existing.Data
	// dataOpaque marks a submitted `data` payload that is not a JSON object.
	// Like create, the update stores such a legacy payload verbatim, so the
	// dataMap re-encode below must not overwrite it.
	dataOpaque := false
	if hasData || hasPSD || hasAssignedModel || hasProxyPool || hasAPIKey || hasScheduleWeight {
		dataMap := make(map[string]any)
		if existing.Data != "" {
			_ = json.Unmarshal([]byte(existing.Data), &dataMap)
		}

		if hasData && rawBody["data"] != nil {
			switch d := rawBody["data"].(type) {
			case string:
				var m map[string]any
				if err := json.Unmarshal([]byte(d), &m); err == nil {
					for k, v := range m {
						if k == "providerSpecificData" {
							if psd, ok := v.(map[string]any); ok {
								mergeMapField(dataMap, "providerSpecificData", psd)
								continue
							}
						}
						dataMap[k] = v
					}
				} else {
					dataStr = d
					dataOpaque = true
				}
			case map[string]any:
				for k, v := range d {
					if k == "providerSpecificData" {
						if psd, ok := v.(map[string]any); ok {
							mergeMapField(dataMap, "providerSpecificData", psd)
							continue
						}
					}
					dataMap[k] = v
				}
			}
		}

		// Issue #154: credential rotation. Only the key itself is replaced —
		// testStatus/lastError stay whatever the last probe decided. The modal
		// clears them explicitly once it has validated the new key against the
		// provider, which is the only evidence that justifies marking the row
		// active again (upstream EditConnectionModal sends testStatus).
		if hasAPIKey {
			dataMap["apiKey"] = newAPIKey
		}

		if hasPSD {
			if psd, ok := rawBody["providerSpecificData"].(map[string]any); ok {
				if rawIDs, present := psd["proxyPoolIds"]; present {
					ids, verr := h.normalizeProxyPoolIDs(rawIDs)
					if verr != nil {
						handlerutil.WriteJSONError(w, http.StatusBadRequest, verr.Error())
						return
					}
					if len(ids) == 0 {
						delete(psd, "proxyPoolIds")
					} else {
						psd["proxyPoolIds"] = ids
					}
				}
				mergeMapField(dataMap, "providerSpecificData", psd)
			}
		}

		if hasAssignedModel {
			if am, ok := rawBody["assignedModel"].(string); ok {
				dataMap["assignedModel"] = am
			} else if rawBody["assignedModel"] == nil {
				delete(dataMap, "assignedModel")
			}
		}

		if hasScheduleWeight {
			if scheduleWeight == nil {
				delete(dataMap, "scheduleWeight")
			} else {
				dataMap["scheduleWeight"] = *scheduleWeight
			}
		}

		if hasProxyPool {
			// Write both locations: upstream keeps the binding in
			// providerSpecificData.proxyPoolId, while this backend's chat
			// resolver reads the top-level proxyPoolId.
			if unbindProxyPool {
				delete(dataMap, "proxyPoolId")
				if psd, ok := dataMap["providerSpecificData"].(map[string]any); ok {
					delete(psd, "proxyPoolId")
				}
			} else {
				dataMap["proxyPoolId"] = proxyPoolID
				mergeMapField(dataMap, "providerSpecificData", map[string]any{"proxyPoolId": proxyPoolID})
			}
		}

		if !dataOpaque {
			if b, err := json.Marshal(dataMap); err == nil {
				dataStr = string(b)
			}
		}
	}

	if err := validateConnectionBaseURL(r, dataStr); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Write-ahead audit: before carries the stored row's identity, after names
	// the fields the request asked to change — values are not logged, because
	// the data field of a connection is a credential carrier.
	h.recordAudit(r, AuditActionUpdateConnection, id, connectionAuditState(existing),
		map[string]any{"fields": sortedMapKeys(rawBody)})

	if err := h.Repo.UpdateProviderConnection(id, name, priority, isActive, dataStr); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
}

// sortedMapKeys returns the sorted key names of a JSON payload map, the shape
// the update audit entries record instead of the values.
func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// HandleReorderConnection handles POST /api/connections/{id}/reorder.
// Body: {"direction": "up"|"down"}.
//
// The whole swap plus the 1..N renumbering happens in one SQLite transaction,
// so the pool can never end up with two rows sharing a priority. See
// Repo.ReorderProviderConnections for why the previous two-PUT client swap was
// not safe.
func (h *DashboardHandler) HandleReorderConnection(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing connection id")
		return
	}

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	var body struct {
		Direction string `json:"direction"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	direction := 0
	switch strings.ToLower(strings.TrimSpace(body.Direction)) {
	case "up":
		direction = -1
	case "down":
		direction = 1
	default:
		handlerutil.WriteJSONError(w, http.StatusBadRequest, `direction must be "up" or "down"`)
		return
	}

	conn, err := h.Repo.GetProviderConnectionByID(id)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if conn == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "connection not found")
		return
	}

	if err := h.Repo.ReorderProviderConnections(conn.Provider, id, direction); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	conns, err := h.Repo.GetProviderConnections(conn.Provider, false)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Same sanitized shape as every other connection read: Data carries
	// apiKey/accessToken/refreshToken and must not leave the server here.
	safe := make([]map[string]any, 0, len(conns))
	for _, c := range conns {
		if c == nil {
			continue
		}
		safe = append(safe, sanitizeProviderConnection(c))
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id, "connections": safe})
}

func mergeMapField(target map[string]any, key string, source map[string]any) {
	existing, _ := target[key].(map[string]any)
	if existing == nil {
		existing = make(map[string]any)
	}
	for k, v := range source {
		existing[k] = v
	}
	target[key] = existing
}

// HandleExportProviderKeys handles GET /api/providers/{id}/export-keys.
// Returns all stored connections for a given provider with unmasked raw credentials.
// Matches upstream decolua/9router#4889 exportProviderKeys contract.
//
// The response is raw secret material, so the caller must be a dashboard
// session or the local CLI token — the same rule HandleGetApiKeys applies to
// its reveal field. A request that arrived with only an engine client API key
// (which the dashboard gate admits) is refused: one leaked client key must not
// be able to dump every provider credential.
func (h *DashboardHandler) HandleExportProviderKeys(w http.ResponseWriter, r *http.Request) {
	protectKeyReveal(w)
	if !middleware.CallerIsDashboardPrivileged(h.Repo, r) {
		handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: dashboard session or CLI token required")
		return
	}
	providerID := getURLParam(r, "id")
	if providerID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Provider ID required")
		return
	}

	conns, err := h.Repo.GetProviderConnections(providerID, false)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	type exportedKey struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		AuthType string `json:"authType"`
		Key      string `json:"key"`
	}

	exported := make([]exportedKey, 0, len(conns))
	for _, c := range conns {
		if c == nil {
			continue
		}
		var data map[string]any
		if c.Data != "" {
			_ = json.Unmarshal([]byte(c.Data), &data)
		}
		key := ""
		if data != nil {
			if k, ok := data["apiKey"].(string); ok && k != "" {
				key = k
			} else if tok, ok := data["accessToken"].(string); ok && tok != "" {
				key = tok
			}
		}

		name := ""
		if c.Name != nil && *c.Name != "" {
			name = *c.Name
		} else if c.Email != nil && *c.Email != "" {
			name = *c.Email
		} else {
			name = c.ID
		}

		if key != "" {
			logKeyReveal(r, "provider_connection", c.ID)
		}
		exported = append(exported, exportedKey{
			ID:       c.ID,
			Name:     name,
			AuthType: c.AuthType,
			Key:      key,
		})
	}

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"connections": exported,
	})
}

// HandleDeleteConnection handles DELETE /api/connections/{id}.
// Calls DeleteProviderConnection.
func (h *DashboardHandler) HandleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing connection id")
		return
	}

	// Best-effort read so the audit entry can say what was deleted; a failed
	// read does not block the delete.
	existing, _ := h.Repo.GetProviderConnectionByID(id)
	h.recordAudit(r, AuditActionDeleteConnection, id, connectionAuditState(existing), nil)

	if err := h.Repo.DeleteProviderConnection(id); err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Drop the per-connection in-memory caches so a new connection reusing this
	// id cannot inherit a stale quota reading, strike block, or "no project"
	// verdict (BP-2, BP-3).
	chat.ClearAntigravityQuotaCacheFor(id)
	chat.EvictProjectNoCache(id)

	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "id": id})
}

// HandleGetConnectionModels handles GET /api/providers/{id}/models.
// Mirrors upstream src/app/api/providers/[id]/models/route.js for
// OpenAI/Anthropic-compatible connections: the id is a connection id whose
// provider must be an openai-compatible-*/anthropic-compatible-* node. The
// node baseUrl is probed for GET /models (upstream parity: OpenAI uses
// Bearer, Anthropic strips a /messages suffix and sends x-api-key +
// anthropic-version plus Bearer). Other providers answer 400.
func (h *DashboardHandler) HandleGetConnectionModels(w http.ResponseWriter, r *http.Request) {
	id := getURLParam(r, "id")
	if id == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "missing connection id")
		return
	}
	h.writeConnectionModels(w, r, id)
}

// writeConnectionModels is HandleGetConnectionModels with the connection id
// already resolved. The split exists because model sync (POST
// /api/models/sync) needs the same discovery for a connection it selected
// itself, and a second copy of this provider-by-provider chain would be free
// to drift from the one the dashboard imports models with (#179).
func (h *DashboardHandler) writeConnectionModels(w http.ResponseWriter, r *http.Request, id string) {
	conn, err := h.Repo.GetProviderConnectionByID(id)
	if err != nil || conn == nil {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "connection not found")
		return
	}
	if conn.Provider == "devin-desktop" {
		h.writeDevinConnectionModels(w, r, conn)
		return
	}
	if conn.Provider == "nous" {
		h.writeNousModels(w, r, conn)
		return
	}
	var connData struct {
		APIKey               string         `json:"apiKey"`
		AccessToken          string         `json:"accessToken"`
		RefreshToken         string         `json:"refreshToken"`
		ProviderSpecificData map[string]any `json:"providerSpecificData"`
	}
	if conn.Data != "" {
		_ = json.Unmarshal([]byte(conn.Data), &connData)
	}
	// The Zed catalogue branch reads the same fields through a named type.
	zedData := &zedConnectionData{
		APIKey:               connData.APIKey,
		AccessToken:          connData.AccessToken,
		ProviderSpecificData: connData.ProviderSpecificData,
	}

	type modelItem struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		Capabilities map[string]bool `json:"capabilities,omitempty"`
	}

	if conn.Provider == "antigravity" {
		token := connData.AccessToken
		if token == "" {
			token = connData.APIKey
		}
		if token == "" {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "no valid token found")
			return
		}
		projectID := "antigravity"
		if connData.ProviderSpecificData != nil {
			if p, ok := connData.ProviderSpecificData["projectId"].(string); ok && p != "" {
				projectID = p
			}
		}
		reqPayload, _ := json.Marshal(map[string]any{"project": projectID})
		headers := map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + token,
			"User-Agent":    providers.AntigravityCLIUserAgent,
		}
		status, body, err := validateProbeDo(r.Context(), http.MethodPost, "https://daily-cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels", headers, reqPayload)
		if err != nil {
			statusCode, _, errMsg := ClassifyUpstreamNetworkError(err)
			handlerutil.WriteJSONError(w, statusCode, "failed to fetch antigravity models: "+errMsg)
			return
		}
		if status != http.StatusOK {
			writeCatalogError(w, status, body, token)
			return
		}
		var agResp struct {
			Models map[string]struct {
				DisplayName      string `json:"displayName"`
				SupportsImages   bool   `json:"supportsImages"`
				SupportsThinking bool   `json:"supportsThinking"`
				IsInternal       bool   `json:"isInternal"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &agResp); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "invalid JSON from antigravity models")
			return
		}
		var modelsList []modelItem
		for k, m := range agResp.Models {
			// One filter for the picker and the quota panel: the old inline
			// check (IsInternal || chat_/tab_ prefix) let through image, TTS
			// and retired surfaces the backend still advertises, so the
			// picker offered models that answer 400/404.
			if !providers.IsDiscoverableAntigravityModel(k) {
				continue
			}
			displayName := m.DisplayName
			if displayName == "" {
				displayName = k
			}
			modelsList = append(modelsList, modelItem{
				ID:   k,
				Name: displayName,
				Capabilities: map[string]bool{
					"vision":    m.SupportsImages,
					"reasoning": m.SupportsThinking,
				},
			})
		}
		sort.Slice(modelsList, func(i, j int) bool {
			return modelsList[i].ID < modelsList[j].ID
		})
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       modelsList,
		})
		return
	}

	if conn.Provider == "gemini-cli" {
		token := connData.AccessToken
		if token == "" {
			token = connData.APIKey
		}
		if token == "" {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "no valid token found")
			return
		}
		projectID := ""
		if connData.ProviderSpecificData != nil {
			if p, ok := connData.ProviderSpecificData["projectId"].(string); ok && p != "" {
				projectID = p
			}
		}
		reqPayload, _ := json.Marshal(map[string]any{"project": projectID})
		headers := map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer " + token,
		}
		status, body, err := validateProbeDo(r.Context(), http.MethodPost, "https://cloudcode-pa.googleapis.com/v1internal:fetchAvailableModels", headers, reqPayload)
		if err != nil {
			statusCode, _, errMsg := ClassifyUpstreamNetworkError(err)
			handlerutil.WriteJSONError(w, statusCode, "failed to fetch gemini-cli models: "+errMsg)
			return
		}
		if status != http.StatusOK {
			writeCatalogError(w, status, body, token)
			return
		}
		var resp struct {
			Models map[string]struct {
				DisplayName      string `json:"displayName"`
				SupportsImages   bool   `json:"supportsImages"`
				SupportsThinking bool   `json:"supportsThinking"`
				IsInternal       bool   `json:"isInternal"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "invalid JSON from gemini-cli models")
			return
		}
		var modelsList []modelItem
		for k, m := range resp.Models {
			if m.IsInternal || strings.HasPrefix(k, "chat_") || strings.HasPrefix(k, "tab_") {
				continue
			}
			displayName := m.DisplayName
			if displayName == "" {
				displayName = k
			}
			modelsList = append(modelsList, modelItem{
				ID:   k,
				Name: displayName,
				Capabilities: map[string]bool{
					"vision":    m.SupportsImages,
					"reasoning": m.SupportsThinking,
				},
			})
		}
		sort.Slice(modelsList, func(i, j int) bool {
			return modelsList[i].ID < modelsList[j].ID
		})
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       modelsList,
		})
		return
	}

	// Cline / ClinePass. The full catalogue is published at /api/v1/models; the
	// subscription namespace lives only on the recommended feed, so the two are
	// resolved separately and kept disjoint — advertising a cline-pass/* id on the
	// free connection gets a 403 ENTITLEMENT_ERROR. Both take the 9Router identity
	// headers plus the WorkOS bearer for OAuth connections.
	if isClineFamily(conn.Provider) {
		token := connData.AccessToken
		if token == "" {
			token = connData.APIKey
		}
		if token == "" {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "no valid token found")
			return
		}
		// OAuth connections present the 9Router identity plus the WorkOS bearer
		// (upstream buildModelListHeaders); API-key connections send only
		// Accept + Authorization.
		var headers map[string]string
		if connData.AccessToken != "" {
			headers = providers.ClineIdentityHeaders(updater.CurrentVersion, map[string]string{"Accept": "application/json"})
		} else {
			headers = map[string]string{"Accept": "application/json"}
		}
		headers["Authorization"] = "Bearer " + clineAuthHeader(token)
		isPass := isClinePassProvider(conn.Provider)
		url := clineModelsURL
		if isPass {
			url = clineRecommendedModelsURL
		}
		status, body, err := validateProbeDo(r.Context(), http.MethodGet, url, headers, nil)
		if err != nil {
			statusCode, _, errMsg := ClassifyUpstreamNetworkError(err)
			handlerutil.WriteJSONError(w, statusCode, "failed to fetch cline models: "+errMsg)
			return
		}
		if status != http.StatusOK {
			writeCatalogError(w, status, body, token)
			return
		}
		var models []any
		if isPass {
			// The subscription namespace is only published on the recommended feed,
			// under its own key. Reading Data/Models here would find nothing.
			var rec struct {
				ClinePass []any `json:"clinePass"`
			}
			_ = json.Unmarshal(body, &rec)
			models = rec.ClinePass
		} else {
			var cat struct {
				Data   []any `json:"data"`
				Models []any `json:"models"`
			}
			_ = json.Unmarshal(body, &cat)
			models = cat.Data
			if len(models) == 0 {
				models = cat.Models
			}
			models = filterClineNamespace(models, false)
		}
		if !isPass {
			// The free tier is published on a separate feed: the catalogue carries no
			// cline-free/* ids at all. The feed is additive and a dead feed must never
			// take the catalogue down with it, so ids already present win.
			models = mergeClineFreeTier(models, clineFreeTierModels(r.Context()))
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       models,
		})
		return
	}

	// GitHub Copilot's catalogue is entitlement-shaped: each entry carries a
	// capabilities block and a policy block, and the account's rights are
	// expressed through them rather than through the id. Filtering on the id
	// alone advertises models the account is not entitled to, which then fail
	// upstream with 400.
	if conn.Provider == "ghe-copilot" {
		h.handleGHEModels(w, r, conn.ID, conn.Data)
		return
	}
	if isGitHubProvider(conn.Provider) {
		copilotModels, err := fetchCopilotCatalogModels(r.Context(), conn.Data)
		if err != nil {
			status := http.StatusBadGateway
			var usErr *upstreamStatusError
			if errors.As(err, &usErr) && usErr.Status != 0 {
				status = usErr.Status
			}
			handlerutil.WriteJSONError(w, catalogErrorStatus(status), "failed to fetch Copilot models: "+err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       copilotModels,
		})
		return
	}
	// CodeBuddy (both variants) and WorkBuddy expose no /models route at all —
	// probed live, every candidate path answers 404 — so the generic branch
	// reported "does not support models listing" and the dashboard's fetch
	// button was dead. The catalogue lives in the Go registry
	// (providers.ProviderModels), which is the same list the chat router serves,
	// so Import offers exactly what a request can reach.
	//
	// WorkBuddy is a separate service with its own smaller catalogue and must not
	// inherit the CodeBuddy list: ids CodeBuddy still serves are rejected by
	// WorkBuddy, and importing them seeds models that fail on first use. Its
	// roster comes from its own /v3/config endpoint, handled below.
	if isCodebuddyFamily(conn.Provider) {
		ids := codebuddyCatalogModels(conn.Provider)
		items := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			items = append(items, map[string]any{"id": id, "name": id})
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       items,
			"warning":      "CodeBuddy exposes no /models endpoint — using the built-in catalogue.",
		})
		return
	}
	// WorkBuddy serves its catalogue on an authenticated GET /v3/config, not a
	// /models route. The generic branch built its URL by appending /models to
	// the chat BaseURL and got a 404, which is why Sync Models returned nothing
	// for a WorkBuddy connection. Upstream's own client profile is sent so the
	// endpoint answers with the roster rather than models:null.
	if isWorkbuddyFamily(conn.Provider) {
		items, werr := fetchWorkbuddyModels(r.Context(), conn.Provider, conn.Data)
		if werr != nil {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "WorkBuddy catalogue unavailable: "+werr.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       items,
		})
		return
	}
	// Cline / ClinePass are handled above: the earlier branch returns on every
	// path (missing token, transport error, non-200, success), so a second
	// branch here was unreachable.
	// Qoder's catalogue lives behind a COSY-signed gateway endpoint rather than
	// a plain /models URL, so it needs its own branch.
	if conn.Provider == "qoder" || conn.Provider == "qoder-cn" || conn.Provider == "qoder-team" {
		token := connData.APIKey
		if token == "" {
			token = connData.AccessToken
		}
		qoderModels, err := fetchQoderCatalogModels(r.Context(), conn.Provider, token, connData.ProviderSpecificData)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to fetch Qoder models: "+err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       qoderModels,
		})
		return
	}

	// Zed's catalogue is behind a two-layer auth: the account token is traded
	// for a short-lived LLM token first, so it needs its own branch rather
	// than the plain bearer /models fetch.
	if conn.Provider == "zed" {
		zedModels, err := fetchZedCatalogModels(r.Context(), conn, zedData)
		if err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "failed to fetch Zed models: "+err.Error())
			return
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       zedModels,
		})
		return
	}

	// OpenAI-compatible aggregators with a live /v1/models catalogue. The
	// connection's key is the only credential these need.
	if listURL := providers.ModelsListURL(conn.Provider); listURL != "" {
		token := connData.APIKey
		if token == "" {
			token = connData.AccessToken
		}
		if token == "" {
			handlerutil.WriteJSONError(w, http.StatusBadGateway, "no API key configured")
			return
		}
		headers := map[string]string{"Authorization": "Bearer " + token}
		for k, v := range providers.ModelsListHeaders(conn.Provider) {
			headers[k] = v
		}
		status, body, err := validateProbeDo(r.Context(), http.MethodGet, listURL, headers, nil)
		if err != nil {
			statusCode, _, errMsg := ClassifyUpstreamNetworkError(err)
			handlerutil.WriteJSONError(w, statusCode, "failed to fetch models: "+errMsg)
			return
		}
		if status != http.StatusOK {
			writeCatalogError(w, status, body, connData.APIKey, connData.AccessToken, connData.RefreshToken)
			return
		}
		var listResp struct {
			Data   []any `json:"data"`
			Models []any `json:"models"`
		}
		_ = json.Unmarshal(body, &listResp)
		items := listResp.Data
		if len(items) == 0 {
			items = listResp.Models
		}
		if conn.Provider == "aimlapi" {
			items = providers.FilterAimlapiChatModels(items)
		}
		if conn.Provider == "subq" {
			items = providers.FilterSubqChatModels(items)
		}
		handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
			"provider":     conn.Provider,
			"connectionId": conn.ID,
			"models":       items,
		})
		return
	}

	isOpenAI := strings.HasPrefix(conn.Provider, "openai-compatible-")
	isAnthropic := strings.HasPrefix(conn.Provider, "anthropic-compatible-")
	if !isOpenAI && !isAnthropic {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "provider "+conn.Provider+" does not support models listing")
		return
	}
	baseURL := ""
	if connData.ProviderSpecificData != nil {
		if v, ok := connData.ProviderSpecificData["baseUrl"].(string); ok {
			baseURL = strings.TrimSpace(v)
		}
	}
	if baseURL == "" {
		if _, nodeData, nerr := h.Repo.GetProviderNodeByID(conn.Provider); nerr == nil && nodeData != nil {
			baseURL = strings.TrimSpace(nodeData.BaseURL)
		}
	}
	if baseURL == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "no base URL configured for OpenAI compatible provider")
		return
	}
	baseURL = strings.TrimSuffix(baseURL, "/")
	// The stored baseUrl is write-scope input; the probe carries the stored key.
	// Metadata is refused either way, and private or loopback targets only
	// under the operator's existing opt-ins (or, for loopback, a dashboard
	// request that comes from the same machine, the rule the provider-node
	// write path applies). The guarded probe client below re-judges the
	// resolved address at dial time, so a rebind between this check and the
	// dial still fails.
	if handlerutil.IsCloudMetadataURL(r.Context(), baseURL) {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "base URL is not allowed")
		return
	}
	allowLocal := probeAllowLocal(r)
	if !allowLocal {
		if err := handlerutil.AssertPublicURL(baseURL); err != nil {
			handlerutil.WriteJSONError(w, http.StatusBadRequest, "base URL is not allowed")
			return
		}
	}
	headers := map[string]string{"Content-Type": "application/json"}
	if isAnthropic {
		baseURL = strings.TrimSuffix(baseURL, "/messages")
		headers["x-api-key"] = connData.APIKey
		headers["anthropic-version"] = "2023-06-01"
		headers["Authorization"] = "Bearer " + connData.APIKey
	} else {
		headers["Authorization"] = "Bearer " + connData.APIKey
	}
	status, body, err := validateProbeDo(probeContextFor(r, allowLocal), http.MethodGet, baseURL+"/models", headers, nil)
	if err != nil {
		statusCode, _, errMsg := ClassifyUpstreamNetworkError(err)
		handlerutil.WriteJSONError(w, statusCode, "failed to fetch models: "+errMsg)
		return
	}
	if status != http.StatusOK {
		writeCatalogError(w, status, body, connData.APIKey)
		return
	}
	var parsed struct {
		Data   []any `json:"data"`
		Models []any `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "invalid models response")
		return
	}
	models := parsed.Data
	if models == nil {
		models = parsed.Models
	}
	if models == nil {
		models = []any{}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"provider":     conn.Provider,
		"connectionId": conn.ID,
		"models":       models,
	})
}

// clineFreeTierEndpoint publishes Cline's free tier. The main /api/v1/models
// catalogue carries no `cline-free/*` ids, so the tier has to come from here.
// Upstream: open-sse/services/clinepassModels.js (v0.5.91).
const clineFreeTierEndpoint = "https://api.cline.bot/api/v1/ai/cline/recommended-models"

// clineFreeTierModels returns the recommended-models feed's free[] tier, or nil
// on any failure — the tier is additive, so a dead feed must not break the
// catalogue the caller already has.
func clineFreeTierModels(ctx context.Context) []any {
	status, body, err := validateProbeDo(
		ctx, http.MethodGet, clineFreeTierEndpoint,
		map[string]string{"Accept": "application/json"}, nil,
	)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var feed struct {
		Free []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"free"`
	}
	if err := json.Unmarshal(body, &feed); err != nil {
		return nil
	}
	out := make([]any, 0, len(feed.Free))
	for _, m := range feed.Free {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		out = append(out, map[string]any{"id": m.ID, "name": name})
	}
	return out
}

// mergeClineFreeTier appends the free-tier entries the catalogue is missing.
// First writer wins on a shared id, so anything the two sources agree on keeps
// the catalogue's own entry.
func mergeClineFreeTier(catalogue, free []any) []any {
	if len(free) == 0 {
		return catalogue
	}
	present := make(map[string]bool, len(catalogue))
	for _, m := range catalogue {
		if mm, ok := m.(map[string]any); ok {
			if id, ok := mm["id"].(string); ok {
				present[id] = true
			}
		}
	}
	for _, m := range free {
		mm, _ := m.(map[string]any)
		id, _ := mm["id"].(string)
		if !present[id] {
			catalogue = append(catalogue, m)
		}
	}
	return catalogue
}
