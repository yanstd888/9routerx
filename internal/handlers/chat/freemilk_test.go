package chat

import (
	"strings"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/providers/freemilk"
)

func TestFreeMilkFreshCatalog(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.ExecContext(t.Context(), "DELETE FROM providerConnections"); err != nil {
		t.Fatal(err)
	}
	h := NewChatHandler(db.NewRepo(database))
	var count int
	for _, id := range modelsIDs(t, h) {
		if strings.HasPrefix(id, "fm/") {
			count++
		}
	}
	if count != 6 {
		t.Errorf("fresh /v1/models lists %d fm models, want 6", count)
	}
}

func TestFreeMilkAccountCatalogIsNotAFallback(t *testing.T) {
	for _, id := range []string{"freemilk", "fm"} {
		t.Run(id, func(t *testing.T) {
			if isFreeRoutableProvider(id) || providerServesModel(id, "gpt-6-luna") {
				t.Fatal("discovery seed must not dispatch across providers")
			}
		})
	}
}

func TestFreeMilkNoGenericFallback(t *testing.T) {
	freemilk.SetEnabled(false)
	h := NewChatHandler(nil)
	for _, id := range []string{"freemilk", "fm"} {
		t.Run(id, func(t *testing.T) {
			cfg, err := h.getProviderConfig(id, &ConnectionData{BaseURL: "https://example.invalid"})
			if err == nil || cfg != nil {
				t.Error("disabled provider permitted generic dispatch")
			}
		})
	}
}
