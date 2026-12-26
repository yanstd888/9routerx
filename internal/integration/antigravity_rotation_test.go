//go:build integration

// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package integration

import (
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlers/chat"
)

// This file pins the multi-account Antigravity contract through the real
// router: two signed-in accounts are two distinct connections, every active
// connection is reachable by rotation, an exhausted account falls through to
// the next one while only that account is parked, and no Antigravity request
// can be served by — or a pinned Antigravity connection hijacked into — the
// opencode lane (AGENTS.md §3 provider isolation).

const antigravityModel = "antigravity/gemini-3.8-flash"

// antigravityBearer is the Authorization header the fake upstream sees when a
// request was served by the account whose connection id is id. The token is
// per-account on purpose: it is the only signal that survives the translation
// to CloudCode's v1internal envelope.
func antigravityBearer(id string) string { return "Bearer ya29." + id }

// addAntigravityAccount stores one OAuth-shaped Antigravity connection pointed
// at the fake upstream, with its own access token, refresh token and project id
// so a request can be attributed to exactly one account. addAntigravityConnection
// in batch_52_56_test.go seeds a single account and cannot be reused here.
func addAntigravityAccount(t *testing.T, env *Env, id, email string, up *Upstream, priority int) {
	t.Helper()
	// expiresAt in the future keeps the OAuth refresh off the wire, and
	// projectId keeps the onboarding RPC off it: with either missing the
	// gateway dials Google instead of the fake upstream.
	data := fmt.Sprintf(`{"accessToken":%q,"apiKey":%q,"refreshToken":%q,`+
		`"expiresAt":%q,"projectId":%q,"email":%q,"baseUrl":%q}`,
		"ya29."+id, "ya29."+id, "1//refresh-"+id,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"project-"+id, email, up.URL)
	if err := env.Repo.CreateProviderConnectionFull(id, "antigravity", "oauth",
		"Antigravity "+email, &priority, data); err != nil {
		t.Fatalf("create antigravity connection %s: %v", id, err)
	}
	stored, err := env.Repo.GetProviderConnectionByID(id)
	if err != nil || stored == nil {
		t.Fatalf("read back antigravity connection %s: %v", id, err)
	}
	if !strings.Contains(stored.Data, up.URL) {
		t.Fatalf("connection %s data %q does not carry the fake upstream %q — the request would dial Google",
			id, stored.Data, up.URL)
	}
}

// saveAntigravityRotation writes the provider's connection rotation through the
// dashboard endpoint the operator uses, so the test reads the same settings
// path production does.
func saveAntigravityRotation(t *testing.T, env *Env, strategy string, sticky int) {
	t.Helper()
	res := env.Do(t, http.MethodPatch, "/api/settings", map[string]any{
		"providerStrategies": map[string]any{
			"antigravity": map[string]any{
				"fallbackStrategy":      strategy,
				"stickyRoundRobinLimit": sticky,
			},
		},
	})
	if res.Status != http.StatusOK {
		t.Fatalf("save antigravity rotation %s/%d: %d: %s",
			strategy, sticky, res.Status, truncate(res.Body))
	}
}

// stubAntigravityQuota keeps the 429 path hermetic. A quota error makes the
// fallback refresh the account's live quota, and that request carries the
// connection's own client — a dial internal/testnet's seal does not cover, so
// without this stub the test reaches cloudcode-pa.googleapis.com for real.
func stubAntigravityQuota(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":{}}`))
	}))
	restore := chat.SetAntigravityQuotaBaseURLForTest(srv.URL)
	t.Cleanup(func() {
		restore()
		srv.Close()
	})
}

// activeModelLocks returns the model locks a connection currently holds. It
// reads the same data blob the selector reads, and it reports only locks that
// are still in the future: clearing a lock writes the key back as null, so a
// key's mere presence proves nothing.
func activeModelLocks(t *testing.T, env *Env, id string) map[string]string {
	t.Helper()
	conn, err := env.Repo.GetProviderConnectionByID(id)
	if err != nil || conn == nil {
		t.Fatalf("read connection %s: %v", id, err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(conn.Data), &data); err != nil {
		t.Fatalf("decode connection %s data: %v", id, err)
	}
	locks := map[string]string{}
	now := time.Now()
	for key, raw := range data {
		if !strings.HasPrefix(key, "modelLock_") {
			continue
		}
		stamp, ok := raw.(string)
		if !ok || stamp == "" {
			continue
		}
		until, err := time.Parse(time.RFC3339, stamp)
		if err != nil || !until.After(now) {
			continue
		}
		locks[strings.TrimPrefix(key, "modelLock_")] = stamp
	}
	return locks
}

// TestAntigravityAccountsAreDistinctAndAllRotated is the owner's first two
// requirements end to end: two signed-in accounts are stored as two rows with
// two ids, and every one of them actually serves traffic.
func TestAntigravityAccountsAreDistinctAndAllRotated(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, geminiOK(t))
	addAntigravityAccount(t, env, "ag-alpha", "alpha@gmail.com", up, 1)
	addAntigravityAccount(t, env, "ag-bravo", "bravo@gmail.com", up, 2)
	saveAntigravityRotation(t, env, "round-robin", 1)

	alpha, err := env.Repo.GetProviderConnectionByID("ag-alpha")
	if err != nil || alpha == nil {
		t.Fatalf("read ag-alpha: %v", err)
	}
	bravo, err := env.Repo.GetProviderConnectionByID("ag-bravo")
	if err != nil || bravo == nil {
		t.Fatalf("read ag-bravo: %v", err)
	}
	if alpha.ID == bravo.ID {
		t.Fatalf("both accounts share connection id %q", alpha.ID)
	}
	if alpha.Provider != "antigravity" || bravo.Provider != "antigravity" {
		t.Fatalf("providers = %q/%q, want antigravity/antigravity", alpha.Provider, bravo.Provider)
	}

	// sticky 1 alternates strictly, so the sequence is also the proof that the
	// selector walks both rows rather than re-picking the first forever.
	want := []string{antigravityBearer("ag-alpha"), antigravityBearer("ag-bravo"),
		antigravityBearer("ag-alpha"), antigravityBearer("ag-bravo")}
	for i, expected := range want {
		res := env.Post(t, "/v1/chat/completions", ChatBody(antigravityModel, false))
		if res.Status != http.StatusOK {
			t.Fatalf("request %d: status %d, want 200: %s", i+1, res.Status, truncate(res.Body))
		}
		if got := up.Last(t).Header.Get("Authorization"); got != expected {
			t.Fatalf("request %d served by %q, want %q", i+1, got, expected)
		}
	}
	if got := up.Count(); got != len(want) {
		t.Fatalf("upstream calls = %d, want %d", got, len(want))
	}
	for _, id := range []string{"ag-alpha", "ag-bravo"} {
		conn, err := env.Repo.GetProviderConnectionByID(id)
		if err != nil || conn == nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if conn.LastUsedAt == nil {
			t.Errorf("connection %s never rotated in, although it is active", id)
		}
	}
}

// TestAntigravityQuotaFallsThroughAndMarksOnlyThatAccount pins the third
// requirement: a 429/quota verdict on one account selects the next Antigravity
// connection and parks only the account that answered 429.
func TestAntigravityQuotaFallsThroughAndMarksOnlyThatAccount(t *testing.T) {
	// Both rotation strategies an operator can pick must fail over the same
	// way; "fill-first" walks DB priority order, round-robin alternates.
	for _, tc := range []struct {
		name     string
		strategy string
		sticky   int
	}{
		{"round-robin", "round-robin", 1},
		{"fill-first", "fill-first", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubAntigravityQuota(t)
			env := newEnv(t)
			up := env.NewUpstream(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == antigravityBearer("ag-alpha") {
					// The shape Google answers when the account's quota is spent.
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`))
					return
				}
				geminiOK(t)(w, r)
			})
			addAntigravityAccount(t, env, "ag-alpha", "alpha@gmail.com", up, 1)
			addAntigravityAccount(t, env, "ag-bravo", "bravo@gmail.com", up, 2)
			saveAntigravityRotation(t, env, tc.strategy, tc.sticky)

			res := env.Post(t, "/v1/chat/completions", ChatBody(antigravityModel, false))
			if res.Status != http.StatusOK {
				t.Fatalf("request served after fallthrough = %d, want 200: %s", res.Status, truncate(res.Body))
			}
			if got := up.Count(); got != 2 {
				t.Fatalf("upstream calls = %d, want 2 (the 429 account then the next one)", got)
			}
			if got := up.Last(t).Header.Get("Authorization"); got != antigravityBearer("ag-bravo") {
				t.Fatalf("fallthrough landed on %q, want ag-bravo", got)
			}

			alpha, err := env.Repo.GetProviderConnectionByID("ag-alpha")
			if err != nil || alpha == nil {
				t.Fatalf("read ag-alpha: %v", err)
			}
			bravo, err := env.Repo.GetProviderConnectionByID("ag-bravo")
			if err != nil || bravo == nil {
				t.Fatalf("read ag-bravo: %v", err)
			}
			until, cooling := db.ConnectionCooldownUntil(alpha.Data)
			if !cooling || !until.After(time.Now()) {
				t.Errorf("exhausted account ag-alpha is not parked: cooldown %v (present %v)", until, cooling)
			}
			if locks := activeModelLocks(t, env, "ag-alpha"); len(locks) == 0 {
				t.Errorf("exhausted account ag-alpha holds no model lock: %s", alpha.Data)
			}
			if until, cooling := db.ConnectionCooldownUntil(bravo.Data); cooling && until.After(time.Now()) {
				t.Errorf("healthy account ag-bravo was parked until %s by ag-alpha's 429: %s", until, bravo.Data)
			}
			if locks := activeModelLocks(t, env, "ag-bravo"); len(locks) != 0 {
				t.Errorf("healthy account ag-bravo carries locks %v set by ag-alpha's 429: %s", locks, bravo.Data)
			}

			// The turn after the fallthrough is still served by the healthy
			// account, so the client never sees the exhaustion twice.
			again := env.Post(t, "/v1/chat/completions", ChatBody(antigravityModel, false))
			if again.Status != http.StatusOK {
				t.Fatalf("second request = %d, want 200: %s", again.Status, truncate(again.Body))
			}
			if got := up.Last(t).Header.Get("Authorization"); got != antigravityBearer("ag-bravo") {
				t.Fatalf("second request served by %q, want ag-bravo", got)
			}
		})
	}
}

// TestAntigravityAndOpencodeStayIsolated pins AGENTS.md §3 across the wire: an
// Antigravity request is served only by Antigravity, an opencode request is
// served only by opencode, and pinning an Antigravity connection id on an
// opencode request cannot hand that account's credential to the opencode lane.
func TestAntigravityAndOpencodeStayIsolated(t *testing.T) {
	env := newEnv(t)
	agUp := env.NewUpstream(t, geminiOK(t))
	ocUp := env.NewUpstream(t, streamResponder())
	addAntigravityAccount(t, env, "ag-alpha", "alpha@gmail.com", agUp, 1)
	// The opencode lane dials its own inference path, so the fixture mirrors
	// the baseUrl shape the opencode tests use rather than AddConnection's
	// generic /chat/completions.
	priority := 1
	ocData := fmt.Sprintf(`{"apiKey":"public","baseUrl":%q}`, ocUp.URL+"/inference/v1/chat/completions")
	if err := env.Repo.CreateProviderConnectionFull("conn-oc", "opencode", "apikey", "OpenCode", &priority, ocData); err != nil {
		t.Fatalf("create opencode connection: %v", err)
	}
	saveAntigravityRotation(t, env, "round-robin", 1)

	res := env.Post(t, "/v1/chat/completions", ChatBody(antigravityModel, false))
	if res.Status != http.StatusOK {
		t.Fatalf("antigravity request = %d, want 200: %s", res.Status, truncate(res.Body))
	}
	if agUp.Count() != 1 {
		t.Fatalf("antigravity upstream calls = %d, want 1", agUp.Count())
	}
	if ocUp.Count() != 0 {
		t.Fatalf("opencode upstream received %d antigravity request(s): %s", ocUp.Count(), truncate(ocUp.Last(t).Body))
	}

	// An opencode model with an Antigravity connection id pinned to it. The pin
	// belongs to another provider, so the resolver must refuse it and serve the
	// request from the opencode lane — the Antigravity credential never leaves.
	pin := WithHeader("x-connection-id", "ag-alpha")
	res = env.Post(t, "/v1/chat/completions", ChatBody("oc/deepseek-v4-flash-free", false), pin)
	if res.Status != http.StatusOK {
		t.Fatalf("opencode request = %d, want 200: %s", res.Status, truncate(res.Body))
	}
	if agUp.Count() != 1 {
		t.Fatalf("pinning an antigravity id on an opencode request reached the antigravity upstream %d time(s)", agUp.Count()-1)
	}
	if ocUp.Count() != 1 {
		t.Fatalf("opencode upstream calls = %d, want 1", ocUp.Count())
	}
	if got := ocUp.Last(t).Header.Get("Authorization"); got == antigravityBearer("ag-alpha") {
		t.Fatalf("antigravity credential %q leaked onto the opencode lane", got)
	}
}
