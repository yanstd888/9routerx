// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/models"
	"github.com/yanstd888/9routerx/internal/providers"
)

// comboHealthLoader is the shared read state behind member health for one
// GET /api/combos answer: the node-prefix map and every connection row,
// loaded once. Deriving health per combo used to re-run the prefix query
// plus one connection query per distinct provider per combo (N+1 across
// the combo list); the loader makes the whole answer two queries.
type comboHealthLoader struct {
	nodeByPrefix map[string]string
	byProvider   map[string][]*models.ProviderConnection
}

func (h *DashboardHandler) newComboHealthLoader() *comboHealthLoader {
	loader := &comboHealthLoader{
		nodeByPrefix: map[string]string{},
		byProvider:   map[string][]*models.ProviderConnection{},
	}
	// Combo members address custom nodes by their registered prefix
	// (sy/model), while connections are stored under the node row ID
	// (openai-compatible-chat-<uuid>). Resolve prefix -> node ID first,
	// mirroring chat resolution, or every node member reads no-connection.
	if prefixMap, err := h.Repo.GetProviderNodePrefixMap(); err == nil {
		for nodeID, prefix := range prefixMap {
			loader.nodeByPrefix[prefix] = nodeID
		}
	}
	if conns, err := h.Repo.ListProviderConnections(context.Background(), nil, false); err == nil {
		for _, conn := range conns {
			loader.byProvider[conn.Provider] = append(loader.byProvider[conn.Provider], conn)
		}
	}
	return loader
}

// comboMemberHealth derives per-member health for GET /api/combos from the
// connection rows: last error, when, and any cooldown/lock recovery time.
// A member that is silently parked must be visible here, not only in logs.
func (h *DashboardHandler) comboMemberHealth(members []string, comboNames map[string]bool) []models.ComboMemberHealth {
	return h.newComboHealthLoader().health(members, comboNames)
}

func (loader *comboHealthLoader) health(members []string, comboNames map[string]bool) []models.ComboMemberHealth {
	out := make([]models.ComboMemberHealth, 0, len(members))
	nodeByPrefix := loader.nodeByPrefix
	byProvider := loader.byProvider
	for _, member := range members {
		health := models.ComboMemberHealth{Member: member, Status: "unknown"}
		provider, model, found := strings.Cut(member, "/")
		if !found || provider == "" {
			if comboNames[member] {
				health.Status = "nested-combo"
			}
			out = append(out, health)
			continue
		}
		if nodeID, ok := nodeByPrefix[provider]; ok {
			health.Provider = nodeID
		} else {
			health.Provider = providers.ResolveAlias(provider)
		}
		health.Model = model
		conns := byProvider[health.Provider]
		if len(conns) == 0 {
			// A no-auth provider serves keyless: no connection row is
			// its normal state, not a missing credential.
			if providers.IsNoAuthProvider(health.Provider) {
				health.Status = "ok"
			} else {
				health.Status = "no-connection"
			}
			out = append(out, health)
			continue
		}
		// Aggregate over the whole pool, order-independently: one usable
		// connection makes the member ok even while a sibling cools down,
		// and when every active connection is parked the member reports
		// cooldown until the earliest recovery — the moment it can serve
		// again. The old last-connection-wins loop reported whichever
		// connection happened to sort last.
		health.Status = "disabled"
		var earliestUntil time.Time
		var cooldownFields, errorFields connHealthFields
		hasError := false
		for _, conn := range conns {
			if conn.IsActive != 1 {
				continue
			}
			fields := connectionHealthFields(conn.Data, model)
			until, parked := db.ConnectionModelLockedUntil(conn.Data, model)
			if !parked {
				if coolingUntil, cooling := db.ConnectionCooldownUntil(conn.Data); cooling && coolingUntil.After(time.Now()) {
					until, parked = coolingUntil, true
				}
			}
			if parked {
				if earliestUntil.IsZero() || until.Before(earliestUntil) {
					earliestUntil = until
					cooldownFields = fields
				}
				continue
			}
			if fields.testStatus == "error" || (fields.lastError != "" && fields.currentError) {
				// The most recent error names the member's state; the
				// first row in sort order may carry an older one.
				if !hasError || fields.lastAt > errorFields.lastAt {
					hasError = true
					errorFields = fields
				}
				continue
			}
			health.Status = "ok"
		}
		if health.Status != "ok" {
			switch {
			case !earliestUntil.IsZero():
				health.Status = "cooldown"
				health.Until = earliestUntil.UTC().Format(time.RFC3339)
				health.LastError, health.LastAt = cooldownFields.lastError, cooldownFields.lastAt
			case hasError:
				health.Status = "error"
				health.LastError, health.LastAt = errorFields.lastError, errorFields.lastAt
			}
		}
		out = append(out, health)
	}
	return out
}

type connHealthFields struct {
	testStatus string
	lastError  string
	lastAt     string
	// currentError is false when the row says the connection recovered
	// (testStatus/status active) but a historical lastError is still
	// stored: history must not park the member in "error" forever. The
	// message is kept for the cooldown branch, which has its own
	// recovery instant proving the park is current.
	currentError bool
}

func connectionHealthFields(data, model string) connHealthFields {
	var raw map[string]any
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return connHealthFields{}
	}
	f := connHealthFields{currentError: true}
	f.testStatus, _ = raw["testStatus"].(string)
	f.lastAt, _ = raw["lastErrorAt"].(string)
	switch v := raw["lastError"].(type) {
	case string:
		f.lastError = v
	case map[string]any:
		// A model-scoped error (RecordConnectionScopedError) names the
		// model it belongs to; it must not mark a sibling model on the
		// same connection as errored.
		if scoped, _ := v["model"].(string); scoped != "" && scoped != model {
			f.lastAt = ""
			break
		}
		f.lastError, _ = v["message"].(string)
		if f.lastAt == "" {
			f.lastAt, _ = v["timestamp"].(string)
		}
	}
	if f.testStatus == "active" || raw["status"] == "active" {
		f.currentError = false
	}
	return f
}
