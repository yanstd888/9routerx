// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"testing"

	"github.com/yanstd888/9routerx/internal/guardrails"
)

// A failed read must not be cached as "nothing hidden": the next request has to
// retry the store instead of serving a stale empty policy.
func TestPhase3HiddenModelsErrorNotCached(t *testing.T) {
	repo := newTestRepo(t)
	defaultHiddenPolicyCache.clear()
	h := &ChatHandler{Repo: repo}

	if _, ok := h.loadHiddenModels("phase3-key"); !ok {
		t.Fatal("healthy read should report ok")
	}
	_ = h.effectiveHiddenModels("phase3-key")
	if _, hit := defaultHiddenPolicyCache.get("phase3-key"); !hit {
		t.Fatal("healthy effective read should be cached")
	}
	if err := repo.RawDB().Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	if got := h.effectiveHiddenModels("phase3-key2"); len(got) != 0 {
		t.Errorf("failed effective read must fail open, got %v", got)
	}
	if _, hit := defaultHiddenPolicyCache.get("phase3-key2"); hit {
		t.Error("failed effective read must not be cached")
	}
}

// An unreadable guardrail policy resolves to a fail-closed engine and is not
// cached, so the next request retries the store.
func TestPhase3GuardrailResolveErrorFailsClosedAndNotCached(t *testing.T) {
	repo := newTestRepo(t)
	if err := repo.RawDB().Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	e := cachedGuardrailEngine(repo, "phase3-key", "phase3-model")
	if e == nil || !e.Enabled() {
		t.Fatalf("unreadable policy must yield an enabled fail-closed engine, got %#v", e)
	}
	if d := e.Scan("hello"); d == nil || d.Action != guardrails.ActionBlock {
		t.Fatalf("fail-closed engine action = %v, want block", d)
	}
	guardrailEngines.mu.Lock()
	_, hit := guardrailEngines.entries[guardrailEngineKey{repo: repo, keyID: "phase3-key", model: "phase3-model"}]
	guardrailEngines.mu.Unlock()
	if hit {
		t.Error("failed resolution must not be cached")
	}
}
