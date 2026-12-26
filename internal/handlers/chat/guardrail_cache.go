// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/guardrails"
	"github.com/yanstd888/9routerx/internal/log"
)

// Outbound guardrail policy resolution is per-request work: Resolve walks the
// scope chain (global, model, apiKey) and issues one SELECT per scope even when
// no policy is configured — which is the common case. The resolved engine only
// changes when a policy row is written, and every write bumps the repo's
// policy generation, so the answer is cached per target and dropped as soon as
// the generation moves. The TTL is a backstop for writers that bypass the repo
// (a restored database, a hand-edited row).

// guardrailEngineCacheTTL bounds how long a resolved engine is reused when no
// policy write happened in between.
const guardrailEngineCacheTTL = 5 * time.Second

// guardrailEngineCacheMaxEntries bounds the cache. When the map is full it is
// cleared wholesale: one extra resolution per live target is cheaper than
// tracking recency for a cache whose entries are all cheap to rebuild.
const guardrailEngineCacheMaxEntries = 1024

type guardrailEngineKey struct {
	repo  *db.Repo
	keyID string
	model string
}

type guardrailEngineEntry struct {
	// engine is nil when no policy applies, which is a result worth caching:
	// that is the case the per-scope SELECTs were paid for.
	engine *guardrails.Engine
	gen    uint64
	at     time.Time
}

var guardrailEngines = struct {
	mu      sync.Mutex
	entries map[guardrailEngineKey]guardrailEngineEntry
}{}

// cachedGuardrailEngine returns the outbound policy engine for (keyID, model)
// on this repo, resolving it at most once per TTL per target and re-resolving
// immediately after a policy write bumped the repo's generation.
func cachedGuardrailEngine(repo *db.Repo, keyID, model string) *guardrails.Engine {
	if repo == nil {
		return nil
	}
	key := guardrailEngineKey{repo: repo, keyID: keyID, model: model}
	gen := repo.GuardrailPolicyGeneration()
	guardrailEngines.mu.Lock()
	if e, ok := guardrailEngines.entries[key]; ok && e.gen == gen && time.Since(e.at) < guardrailEngineCacheTTL {
		guardrailEngines.mu.Unlock()
		return e.engine
	}
	guardrailEngines.mu.Unlock()

	engine, err := guardrails.Resolve(
		guardrails.NewStore(repo.RawDB()),
		guardrails.Target{APIKeyID: keyID, Model: model},
	)
	if err != nil {
		// Do not cache: the next request must retry the store. Fail closed for
		// this one, because "policy unreadable" is not "no policy".
		log.Error("guardrails", "policy resolve failed", "error", err)
		return guardrails.FailClosedEngine()
	}
	if engine == nil || !engine.Enabled() {
		engine = nil
	}

	guardrailEngines.mu.Lock()
	if guardrailEngines.entries == nil || len(guardrailEngines.entries) >= guardrailEngineCacheMaxEntries {
		guardrailEngines.entries = make(map[guardrailEngineKey]guardrailEngineEntry)
	}
	guardrailEngines.entries[key] = guardrailEngineEntry{engine: engine, gen: gen, at: time.Now()}
	guardrailEngines.mu.Unlock()
	return engine
}

// InvalidateGuardrailEngineCache drops every cached policy resolution. Policy
// writes through the repo already bump its generation; this is for callers that
// change guardrail rows another way and want the next request to re-resolve.
func InvalidateGuardrailEngineCache() {
	guardrailEngines.mu.Lock()
	guardrailEngines.entries = nil
	guardrailEngines.mu.Unlock()
}
