// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import (
	json "encoding/json/v2"
	"log/slog"
	"os"
)

// GuardrailChainingEnabled reports whether per-request guardrail chaining (A14)
// is on. Default OFF: unset keeps the historical single-guardrail behaviour
// (most-specific policy wins outright) — byte-identical to before.
func GuardrailChainingEnabled() bool {
	return os.Getenv("9ROUTERX_GUARDRAIL_CHAIN") == "1"
}

// marshalPolicyConfig serialises a policy config the way it is stored, so the
// resolver tests can build rows without a database.
func marshalPolicyConfig(cfg policyConfig) ([]byte, error) {
	return json.Marshal(cfg)
}

// Chain applies several guardrail engines to one request in order, merging their
// findings and letting the strictest action win — the per-request pipeline the
// reference design calls chaining. It exposes the same Scan/ScanJSON/Enabled
// surface as a single Engine, so the inbound and outbound taps can hold either a
// lone engine or a chain without knowing which.
//
// With the knob off the chain holds exactly one engine (the last-wins
// resolution), which reproduces the historical behaviour precisely.
type Chain struct {
	engines []*Engine
}

// Enabled reports whether the chain runs anything at all. An empty chain, like
// a disabled engine, must not rewrite content.
func (c *Chain) Enabled() bool {
	if c == nil {
		return false
	}
	for _, e := range c.engines {
		if e.Enabled() {
			return true
		}
	}
	return false
}

// Scan runs every engine in the chain over the text, threading a masking
// engine's rewritten output into the next guard so a later detector sees
// redacted content rather than the original secret. Findings from all guards are
// merged and the strictest action wins.
func (c *Chain) Scan(text string) *Decision {
	if !c.Enabled() || text == "" {
		return &Decision{Action: ActionAllow}
	}
	merged := &Decision{Action: ActionAllow}
	current := text
	for _, e := range c.engines {
		if !e.Enabled() {
			continue
		}
		d := e.Scan(current)
		merged.Action = StrictestAction(merged.Action, d.Action)
		merged.Findings = append(merged.Findings, d.Findings...)
		if d.WasMutated() {
			merged.Mutated = d.Mutated
			// The next guard scans the already-masked text, so its findings are
			// not computed over a secret a prior guard already redacted.
			current = d.Mutated
		}
	}
	return merged
}

// ScanJSON runs the chain over a decoded payload. Each engine walks the payload
// in turn; the strictest action across all of them wins and the last rewrite is
// returned. Because ScanJSON already re-walks nested strings, threading the
// mutation into the next engine is what Scan does internally — here the payload
// is walked once per engine, which is the cost of an ordered pipeline.
func (c *Chain) ScanJSON(payload any) (any, *Decision) {
	if !c.Enabled() {
		return payload, &Decision{Action: ActionAllow}
	}
	merged := &Decision{Action: ActionAllow}
	out := payload
	for _, e := range c.engines {
		if !e.Enabled() {
			continue
		}
		scanned, d := e.ScanJSON(out)
		merged.Action = StrictestAction(merged.Action, d.Action)
		merged.Findings = append(merged.Findings, d.Findings...)
		if d.WasMutated() {
			merged.Mutated = d.Mutated
			out = scanned
		}
	}
	return out, merged
}

// ResolveChain returns the guardrails that apply to a target. With chaining off
// it reproduces Resolve exactly (one engine, most-specific wins); with chaining
// on it returns every matching policy across the scope chain, least to most
// specific, so they all run. A malformed row is skipped rather than taking the
// request down.
func ResolveChain(store PolicyStore, t Target) (*Chain, error) {
	if !GuardrailChainingEnabled() {
		engine, err := Resolve(store, t)
		if err != nil {
			return nil, err
		}
		var single []*Engine
		if engine != nil {
			single = append(single, engine)
		}
		return &Chain{engines: single}, nil
	}

	var engines []*Engine
	for _, sc := range scopeChain(t) {
		policies, err := store.ListGuardrailPolicies(sc.Scope, sc.ScopeID)
		if err != nil {
			return nil, err
		}
		for _, p := range policies {
			cfg, err := parsePolicyConfig(p.Config)
			if err != nil {
				// A malformed row must not take the gateway down, but it must
				// not vanish either: an operator who mistyped a policy would
				// otherwise believe it is enforced when it is skipped.
				slog.Warn("guardrails: skipping malformed policy config", "scope", sc.Scope, "scope_id", sc.ScopeID, "error", err)
				continue
			}
			if len(cfg.Detectors) == 0 && len(cfg.CustomPatterns) == 0 {
				continue
			}
			engines = append(engines, NewEngineWithCustom(cfg.Detectors, Action(cfg.Action), cfg.CustomPatterns))
		}
	}
	return &Chain{engines: engines}, nil
}
