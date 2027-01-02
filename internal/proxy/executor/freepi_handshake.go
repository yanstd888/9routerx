// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

// FreePI Session Launch Handshake (FP-5), ported from xrouter main pin 01b46a8
// (open-sse/executors/freepi.js launchSessionHandshake).
//
// Upstream runs this to mark a freshly issued token "warm & ad-satisfied" for
// roughly an hour. Without it a cold account is rejected by the anti-abuse
// wall. Every call here is bounded and fire-and-forget: a failure is logged and
// never blocks or fails the request that triggered it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"

	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// freepiHandshakeTTL bounds the warm period a single handshake buys: upstream's
// launch grace is 60 minutes, so one handshake per 55 minutes per token keeps
// the account warm without re-hitting the ad endpoint on every request.
var freepiAdBaseFor = freepiAdBase

// freepiImpFireTimeout bounds the imp_url GET. A var so tests can shorten it.
var freepiImpFireTimeout = 4 * time.Second

const (
	freepiHandshakeTTL     = 55 * time.Minute
	freepiSessionIdleTTL   = 6 * time.Hour
	freepiClientVersionTTL = 6 * time.Hour
	freepiImpReportTimeout = 5 * time.Second
	freepiHandshakeTimeout = 6 * time.Second
	freepiAdBase           = "https://api.freepi.ai"
	freepiCLIEnvVar        = "FREEPI_CLI_VERSION"
	freepiCLIVersion       = "0.6.28"
)

type freepiHandshakeEntry struct {
	launchAt  time.Time
	sessionID string
}

var (
	freepiHandshakeMu   sync.Mutex
	freepiHandshakeMap  = map[string]freepiHandshakeEntry{}
	freepiClientVerMu   sync.Mutex
	freepiClientVersion string
	freepiClientVerAt   time.Time
)

// freepiTokenKey hashes a token so no raw credential sits in a package map.
func freepiTokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:32]
}

func freepiNewSessionID() string { return uuid.NewString() }

// FreepiLaunchSessionHandshake warms a token by running the banner-ad launch
// handshake. Called fire-and-forget from the device-flow save path and from the
// chat lane; callers ignore the result.
func FreepiLaunchSessionHandshake(ctx context.Context, client *http.Client, token, sessionID string) bool {
	if strings.TrimSpace(token) == "" {
		return false
	}
	clean := strings.TrimSpace(token)
	key := freepiTokenKey(clean)
	now := time.Now()

	freepiHandshakeMu.Lock()
	entry, exists := freepiHandshakeMap[key]
	if exists && now.Sub(entry.launchAt) < freepiHandshakeTTL {
		freepiHandshakeMu.Unlock()
		return true
	}
	sid := sessionID
	if sid == "" {
		sid = entry.sessionID
	}
	freepiHandshakeMu.Unlock()
	if sid == "" {
		sid = freepiNewSessionID()
	}

	adID, clickToken, impURL := freepiFetchBannerAd(ctx, client, clean, sid)
	if adID == "" {
		// A failed fetch is not a warm handshake: stamping it would suppress
		// retries for the whole TTL.
		return false
	}
	if impURL != "" {
		// Bound the imp fire: the handshake is fire-and-forget and the caller's
		// context may outlive the request that triggered it.
		ictx, ictxCancel := context.WithTimeout(ctx, freepiImpFireTimeout)
		req, err := http.NewRequestWithContext(ictx, http.MethodGet, impURL, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+clean)
			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
			}
		}
		ictxCancel()
	}
	freepiReportImpression(ctx, client, clean, sid, adID, clickToken, impURL != "")
	freepiStampLaunch(key, sid)
	return true
}

func freepiFetchBannerAd(ctx context.Context, client *http.Client, token, sessionID string) (adID, clickToken, impURL string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, freepiAdBaseFor+"/ads/next?slot=banner", nil)
	if err != nil {
		return "", "", ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-session-id", sessionID)
	req.Header.Set("x-turn-id", freepiNewSessionID())
	req.Header.Set("x-client-version", freepiResolvedClientVersion(ctx, client))
	req.Header.Set("x-client-os", runtime.GOOS)
	req.Header.Set("x-client-arch", runtime.GOARCH)
	req.Header.Set("x-ad-trigger", "launch")
	req.Header.Set("x-ad-context", "none")
	hctx, cancel := context.WithTimeout(ctx, freepiHandshakeTimeout)
	defer cancel()
	resp, err := client.Do(req.WithContext(hctx))
	if err != nil {
		log.Printf("[freepi] banner ad fetch failed: %v", err)
		return "", "", ""
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", ""
	}
	var payload struct {
		AdID       string `json:"ad_id"`
		ClickToken string `json:"click_token"`
		ImpURL     string `json:"imp_url"`
		ClientVer  string `json:"client_version"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", "", ""
	}
	if payload.ClientVer != "" {
		freepiClientVerMu.Lock()
		freepiClientVersion = payload.ClientVer
		freepiClientVerAt = time.Now()
		freepiClientVerMu.Unlock()
	}
	return payload.AdID, payload.ClickToken, payload.ImpURL
}

func freepiReportImpression(ctx context.Context, client *http.Client, token, sessionID, adID, clickToken string, impFired bool) {
	payload, err := json.Marshal(map[string]any{
		"ad_id":       adID,
		"click_token": clickToken,
		"imp_fired":   impFired,
	})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, freepiAdBaseFor+"/ads/impression", strings.NewReader(string(payload)))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-session-id", sessionID)
	hctx, cancel := context.WithTimeout(ctx, freepiImpReportTimeout)
	defer cancel()
	resp, err := client.Do(req.WithContext(hctx))
	if err == nil {
		_ = resp.Body.Close()
	}
}

func freepiStampLaunch(key, sessionID string) {
	freepiHandshakeMu.Lock()
	freepiHandshakeMap[key] = freepiHandshakeEntry{launchAt: time.Now(), sessionID: sessionID}
	freepiHandshakeMu.Unlock()
}

// freepiResolvedClientVersion returns the FreePI CLI version the handshake
// must present, cached for six hours (upstream does the same).
func freepiResolvedClientVersion(ctx context.Context, client *http.Client) string {
	freepiClientVerMu.Lock()
	defer freepiClientVerMu.Unlock()
	if freepiClientVersion != "" && time.Since(freepiClientVerAt) < freepiClientVersionTTL {
		return freepiClientVersion
	}
	if fromEnv := strings.TrimSpace(os.Getenv(freepiCLIEnvVar)); fromEnv != "" {
		freepiClientVersion = fromEnv
		freepiClientVerAt = time.Now()
		return fromEnv
	}
	freepiClientVersion = freepiCLIVersion
	freepiClientVerAt = time.Now()
	_ = ctx
	_ = client
	return freepiClientVersion
}

// FreepiEvictExpiredHandshakes drops stale handshake/session entries. Called
// opportunistically; it never returns an error and never blocks.
func FreepiEvictExpiredHandshakes(now time.Time) {
	freepiHandshakeMu.Lock()
	for key, entry := range freepiHandshakeMap {
		if now.Sub(entry.launchAt) > freepiSessionIdleTTL {
			delete(freepiHandshakeMap, key)
		}
	}
	freepiHandshakeMu.Unlock()
}

// freepiAdBaseForTest / setFreepiAdBaseForTest are the test seams for the ad
// base. Production never calls the setter.
func freepiAdBaseForTest() string { return freepiAdBaseFor }

func setFreepiAdBaseForTest(base string) { freepiAdBaseFor = base }

var _ = time.Now
