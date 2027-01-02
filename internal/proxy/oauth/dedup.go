// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package oauth

import (
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/yanstd888/9routerx/internal/providers"
	"net/http"
)

const (
	refreshResultTTL       = 10 * time.Second
	refreshCacheMaxEntries = 512
)

type refreshCacheEntry struct {
	result    *TokenResult
	expiresAt time.Time
}

var (
	refreshFlight singleflight.Group
	refreshMu     sync.Mutex
	refreshCache  = make(map[string]refreshCacheEntry)
)

func cacheKey(provider, oldToken string) string {
	normalizedProvider := providers.ResolveAlias(provider)
	return normalizedProvider + ":" + oldToken
}

func getCachedRefresh(key string) *TokenResult {
	refreshMu.Lock()
	defer refreshMu.Unlock()
	entry, ok := refreshCache[key]
	if !ok {
		return nil
	}
	if time.Now().After(entry.expiresAt) {
		delete(refreshCache, key)
		return nil
	}
	return entry.result
}

func storeRefresh(key string, result *TokenResult) {
	refreshMu.Lock()
	defer refreshMu.Unlock()
	if len(refreshCache) >= refreshCacheMaxEntries {
		now := time.Now()
		for k, v := range refreshCache {
			if now.After(v.expiresAt) {
				delete(refreshCache, k)
			}
		}
		if len(refreshCache) >= refreshCacheMaxEntries {
			for k := range refreshCache {
				delete(refreshCache, k)
				break
			}
		}
	}
	refreshCache[key] = refreshCacheEntry{
		result:    result,
		expiresAt: time.Now().Add(refreshResultTTL),
	}
}

func CopyTokenResult(result *TokenResult) *TokenResult {
	if result == nil {
		return nil
	}
	copied := &TokenResult{
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
		ExpiresIn:    result.ExpiresIn,
		Scope:        result.Scope,
		ProjectID:    result.ProjectID,
		APIKey:       result.APIKey,
	}
	// ProviderSpecificData rides along: the background refresher merges it into
	// the stored row, so dropping it here silently discarded a provider's
	// rotated material (google-ai-plan's dpop-nonce, for one).
	if len(result.ProviderSpecificData) > 0 {
		copied.ProviderSpecificData = make(map[string]any, len(result.ProviderSpecificData))
		for k, v := range result.ProviderSpecificData {
			copied.ProviderSpecificData[k] = v
		}
	}
	return copied
}

func DedupRefresh(ctx context.Context, provider, oldToken string, force bool, fn func(ctx context.Context) (*TokenResult, error)) (*TokenResult, error) {
	if oldToken == "" || provider == "" {
		return fn(ctx)
	}

	key := cacheKey(provider, oldToken)
	if !force {
		if cached := getCachedRefresh(key); cached != nil {
			return CopyTokenResult(cached), nil
		}
	}

	ch := refreshFlight.DoChan(key, func() (res any, err error) {
		// DoChan runs the flight on its own goroutine and re-panics there when
		// the flight panics, which would crash the whole process instead of
		// letting the caller fall back. Convert a panic into an ordinary error.
		defer func() {
			if r := recover(); r != nil {
				res = nil
				err = fmt.Errorf("oauth refresh panic: %v", r)
			}
		}()
		if !force {
			if cached := getCachedRefresh(key); cached != nil {
				return cached, nil
			}
		}
		// CCE-03: a refresh must not hang forever holding the per-connection
		// refresh lock. WithoutCancel keeps the leader alive when the waiter
		// goes away, and the timeout bounds how long a stalled token endpoint
		// can hold the flight.
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
		defer cancel()
		result, err := fn(flightCtx)
		if err != nil {
			// A failed write-back still carries the rotated token: the
			// exchange already spent the refresh token, so the caller must be
			// able to use (and report) it instead of discarding it.
			return result, err
		}
		if result != nil {
			storeRefresh(key, result)
		}
		return result, nil
	})

	// A waiter whose request went away must not stay parked on the flight
	// for the full refresh timeout; the leader keeps running detached
	// (WithoutCancel above) and still caches the rotated token.
	var res any
	var err error
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case out := <-ch:
		res, err = out.Val, out.Err
	}

	if err != nil {
		if result, ok := res.(*TokenResult); ok {
			return CopyTokenResult(result), err
		}
		return nil, err
	}
	result, ok := res.(*TokenResult)
	if !ok {
		return nil, nil
	}
	return CopyTokenResult(result), nil
}

func ResetRefreshCache() {
	refreshMu.Lock()
	defer refreshMu.Unlock()
	refreshCache = make(map[string]refreshCacheEntry)
}

// refreshTimeout bounds one OAuth token refresh flight (CCE-03): the refresh
// client has no total timeout (it is the streaming client), so a token
// endpoint that sends headers and then stalls would otherwise hold the
// connection's refresh lock forever.
var refreshTimeout = 60 * time.Second

// refreshHTTPClient returns a client with a bounded total timeout for a token
// refresh. Callers pass the streaming client (Timeout 0); a stalled token
// endpoint would otherwise never time out.
func refreshHTTPClient(c *http.Client) *http.Client {
	if c != nil && c.Timeout > 0 {
		return c
	}
	var transport http.RoundTripper
	if c != nil {
		transport = c.Transport
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: transport}
}
