// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package middleware

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/keikey"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/securitylog"
)

// ContextKey is a custom type for context keys to avoid collisions.
type ContextKey string

// ApiKeyContextKey is the context key for the authenticated API key object.
const ApiKeyContextKey ContextKey = "apiKey"

// RequireApiKey creates a middleware handler that authenticates requests using client API keys.
// It checks the Authorization header (Bearer <key>) and the query parameter `key`.
// Valid keys are retrieved from the SQLite database; inactive or disabled keys are rejected with 401.
func RequireApiKey(repo *db.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiKeyString := ExtractApiKey(r)
			if apiKeyString == "" {
				securitylog.Record(securitylog.Entry{
					Type:      "apikey_auth_failed",
					Severity:  "warn",
					IP:        auth.LoginClientIP(r),
					Method:    r.Method,
					Path:      r.URL.Path,
					Status:    http.StatusUnauthorized,
					Detail:    "Missing API key",
					UserAgent: r.UserAgent(),
				})
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Authentication required. Provide an API key via Authorization: Bearer <key> header or ?key=<key> query parameter.")
				return
			}

			// Validate via SQLite repository and retrieve details
			lookup := keikey.LookupHash(apiKeyString)
			cache := keikey.DefaultAuthCache()
			// Snapshot before resolving: a revocation that lands while this
			// request runs must win over the row it is holding.
			cacheGen := cache.Generation()
			// Skip the argon2 verify when the lookup cache holds this exact
			// key (lookup = sha256(plaintext); a cache hit already proves the
			// plaintext produced this row within the 5s TTL).
			var apiKeyObj *models.APIKey
			var err error
			cacheHit := false
			if cached, ok := cache.Get(lookup); ok {
				// A typed-nil (or otherwise foreign) entry must not count as a
				// hit: it would skip both the verify step and the nil check.
				if cachedKey, ok := cached.(*models.APIKey); ok && cachedKey != nil {
					apiKeyObj = cachedKey
					cacheHit = true
				}
			}
			if !cacheHit {
				apiKeyObj, err = resolveApiKey(repo, lookup, apiKeyString)
				if err != nil {
					log.Error("auth", "DB lookup error", "error", err)
					handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Internal server error")
					return
				}
			}
			if !cacheHit && (apiKeyObj == nil || !verifyApiKeyFn(apiKeyString, apiKeyObj)) {
				securitylog.Record(securitylog.Entry{
					Type:      "apikey_auth_failed",
					Severity:  "warn",
					IP:        auth.LoginClientIP(r),
					Method:    r.Method,
					Path:      r.URL.Path,
					Status:    http.StatusUnauthorized,
					Detail:    "Invalid API key",
					UserAgent: r.UserAgent(),
				})
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Invalid API key.")
				return
			}

			if apiKeyObj.IsActive != 1 {
				securitylog.Record(securitylog.Entry{
					Type:      "apikey_auth_failed",
					Severity:  "warn",
					IP:        auth.LoginClientIP(r),
					Actor:     apiKeyObj.ID,
					Method:    r.Method,
					Path:      r.URL.Path,
					Status:    http.StatusUnauthorized,
					Detail:    "Invalid or inactive API key",
					UserAgent: r.UserAgent(),
				})
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Invalid or inactive API key.")
				return
			}

			// F-14: Check key expiry
			if apiKeyExpired(apiKeyObj.ExpiresAt, time.Now()) {
				securitylog.Record(securitylog.Entry{
					Type:      "apikey_auth_failed",
					Severity:  "warn",
					IP:        auth.LoginClientIP(r),
					Actor:     apiKeyObj.ID,
					Method:    r.Method,
					Path:      r.URL.Path,
					Status:    http.StatusUnauthorized,
					Detail:    "API key expired",
					UserAgent: r.UserAgent(),
				})
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "API key expired.")
				return
			}

			// F-14 usage accounting. Best-effort: the row write must never turn
			// a served request into a failure, and a failed write only means the
			// resale bookkeeping undercounts by one.
			//
			// It runs after every check that can reject, so a request refused for
			// a bad key, a disabled key, or an expired contract is never counted
			// as usage.
			if apiKeyObj.ID != "" {
				if uErr := repo.RecordApiKeyUsage(apiKeyObj.ID); uErr != nil {
					log.Warn("auth", "api key usage update failed", "key", apiKeyObj.ID, "error", uErr)
				}
			}

			// Only a key that passed every check above enters the cache, and
			// only for 5s: a revoked or deleted key cannot outlive that window,
			// and a flood against a dead key cannot evict live entries with
			// rows that would be rejected anyway. The active/expiry checks re-
			// run on every request, so a cached row is never trusted blindly.
			// SetIfGeneration drops the write if the key was revoked while this
			// request held the row, so an in-flight request cannot renew a
			// revoked key's TTL.
			if lookup != "" {
				cache.SetIfGeneration(lookup, apiKeyObj, cacheGen)
			}

			// Inject API Key info into the request context for downstream handlers/logging
			ctx := context.WithValue(r.Context(), ApiKeyContextKey, apiKeyObj)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// apiKeyExpired reports whether the key's F-14 expiry stamp has passed. A
// missing stamp, or one that fails to parse, never expires: the dashboard
// refuses malformed values at write time (validateAPIKeyExpiry), so an
// unparseable one can only come from a restore or a hand edit, and failing
// closed there would lock the key out of a service it was sold with.
//
// Shared with RequireDashboardAuth, whose API-key fallback must enforce the
// same contract an expired key meets on the engine path — expiry is a revenue
// control, not a latency knob.
func apiKeyExpired(expiresAt *string, now time.Time) bool {
	if expiresAt == nil || *expiresAt == "" {
		return false
	}
	expires, err := time.Parse(time.RFC3339, *expiresAt)
	return err == nil && now.After(expires)
}

// resolveApiKey finds the row for an incoming key. Since issue #199 the
// plaintext column is the primary path again, matching upstream; the argon2id
// lookup remains only so a row created under F-6 keeps authenticating after the
// upgrade. There is no self-heal in either direction: rewriting a row would
// destroy the one property the dashboard now depends on, which is that the
// secret can be read back.
func resolveApiKey(repo *db.Repo, lookup, plaintext string) (*models.APIKey, error) {
	if cached, ok := keikey.DefaultAuthCache().Get(lookup); ok {
		return cached.(*models.APIKey), nil
	}
	return resolveUncachedApiKey(repo, lookup, plaintext)
}

func resolveUncachedApiKey(repo *db.Repo, lookup, plaintext string) (*models.APIKey, error) {
	apiKey, err := repo.GetApiKeyByKey(plaintext)
	if err != nil || apiKey == nil {
		if err != nil {
			return nil, err
		}
		return repo.FindApiKeyByLookup(lookup)
	}
	return apiKey, nil
}

// verifyApiKeyFn checks the secret against the row. A row written before issue
// #199 carries an argon2id verifier and is confirmed with it; every other row
// was matched on the plaintext column itself, so there is nothing left to check.
// It is a package variable so tests can observe whether a cache hit skips it.
var verifyApiKeyFn = func(plaintext string, apiKey *models.APIKey) bool {
	if apiKey == nil || strings.HasPrefix(plaintext, "\x00argon2id:") || strings.HasPrefix(plaintext, "sxb1-masked:") {
		return false
	}
	if apiKey.KeyHash == nil || *apiKey.KeyHash == "" {
		return !db.IsHashedKeyRow(apiKey) && apiKey.Key == plaintext
	}
	return keikey.Verify(plaintext, *apiKey.KeyHash)
}

// GetAuthenticatedApiKey retrieves the authenticated APIKey object from the request context.
func GetAuthenticatedApiKey(r *http.Request) *models.APIKey {
	val := r.Context().Value(ApiKeyContextKey)
	if val == nil {
		return nil
	}
	keyObj, ok := val.(*models.APIKey)
	if !ok {
		return nil
	}
	return keyObj
}

// AuthenticatedApiKeyFromContext retrieves the authenticated API key from a
// context rather than a request.
//
// The usage ledger needs it after the response is written, when the request
// object is gone (#365): a per-key token budget is measured from what the
// caller spent, so the row has to name the caller. The auth middleware already
// stores the key on the request context, so this is the same value the request
// path sees, read through the only handle the writer still holds.
func AuthenticatedApiKeyFromContext(ctx context.Context) *models.APIKey {
	if ctx == nil {
		return nil
	}
	val := ctx.Value(ApiKeyContextKey)
	if val == nil {
		return nil
	}
	keyObj, ok := val.(*models.APIKey)
	if !ok {
		return nil
	}
	return keyObj
}

// ExtractApiKey extracts the client API key from the request.
// For standard API routes, only header-based auth is accepted to avoid leaks.
// For EventSource / SSE stream endpoints (where browsers cannot set custom headers),
// query parameters `key` or `apiKey` are accepted as a fallback.
func ExtractApiKey(r *http.Request) string {
	// 1. Try Authorization header
	authHeader := r.Header.Get("Authorization")
	if authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) == 2 && strings.ToLower(parts[0]) == "bearer" {
			return strings.TrimSpace(parts[1])
		}
	}

	// 2. Try custom X-API-Key header as fallback
	if xApiKey := r.Header.Get("X-API-Key"); xApiKey != "" {
		return xApiKey
	}

	// 3. For EventSource / SSE endpoints, accept query parameter key or apiKey
	if strings.HasSuffix(r.URL.Path, "/stream") {
		if qKey := r.URL.Query().Get("key"); qKey != "" {
			return qKey
		}
		if qKey := r.URL.Query().Get("apiKey"); qKey != "" {
			return qKey
		}
	}

	return ""
}
