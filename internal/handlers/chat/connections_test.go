// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

func TestGetProviderConfigCloudflareAccountID(t *testing.T) {
	tests := []struct {
		name        string
		accountID   string
		envOverride string
		wantURL     string
		wantErr     bool
		errContains string
	}{
		{
			name:      "resolves accountId from providerSpecificData",
			accountID: "abc123def456",
			wantURL:   "https://api.cloudflare.com/client/v4/accounts/abc123def456/ai/v1/chat/completions",
			wantErr:   false,
		},
		{
			name:        "falls back to CLOUDFLARE_ACCOUNT_ID env var",
			accountID:   "",
			envOverride: "envfallback789",
			wantURL:     "https://api.cloudflare.com/client/v4/accounts/envfallback789/ai/v1/chat/completions",
			wantErr:     false,
		},
		{
			name:        "errors when both accountId and env are absent",
			accountID:   "",
			envOverride: "",
			wantErr:     true,
			errContains: "requires accountId",
		},
		{
			name:        "empty string accountId falls back to env",
			accountID:   "  ",
			envOverride: "trimmed789",
			wantURL:     "https://api.cloudflare.com/client/v4/accounts/trimmed789/ai/v1/chat/completions",
			wantErr:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLOUDFLARE_ACCOUNT_ID", tt.envOverride)

			connData := &ConnectionData{}
			if tt.accountID != "" {
				connData.ProviderSpecificData = map[string]any{"accountId": strings.TrimSpace(tt.accountID)}
			}

			handler := &ChatHandler{}
			cfg, err := handler.getProviderConfig("cloudflare-ai", connData)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("wanted error containing %q, got nil", tt.errContains)
				}
				if !strings.Contains(err.Error(), tt.errContains) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg == nil {
				t.Fatal("cfg is nil")
			}
			if cfg.BaseURL != tt.wantURL {
				t.Errorf("BaseURL = %q, want %q", cfg.BaseURL, tt.wantURL)
			}
		})
	}
}

// relayPool creates an edge-relay pool carrying urls and returns its id.
func relayPool(t *testing.T, repo *db.Repo, urls ...string) string {
	t.Helper()
	pool, err := repo.InsertProxyPool(db.ProxyPoolData{
		Name: "relay", Type: "vercel", ProxyURL: urls[0],
	})
	if err != nil {
		t.Fatalf("insert relay pool: %v", err)
	}
	id := pool["id"].(string)
	if err := repo.UpdateProxyPool(id, map[string]any{"urls": urls, "type": "vercel"}); err != nil {
		t.Fatalf("set relay urls: %v", err)
	}
	return id
}

// One request must make one relay decision: the config (egress label) and the
// client (actual dial) previously drew from the same cursor twice, so with an
// even URL count the client only ever saw half of them.
func TestRelayURLIsPickedOncePerRequest(t *testing.T) {
	repo := poolRotationDB(t, `{}`)
	urls := []string{"https://relay-a.vercel.app/relay", "https://relay-b.vercel.app/relay"}
	id := relayPool(t, repo, urls...)
	h := NewChatHandler(repo)

	seen := map[string]int{}
	for i := range 4 {
		connData := &ConnectionData{ProxyPoolID: id}
		cfgURL, _ := h.resolveEdgeRelay(connData)
		if cfgURL == "" {
			t.Fatalf("request %d: config resolved no relay url", i)
		}
		client, err := h.getClientForConnection(connData)
		if err != nil {
			t.Fatalf("request %d: client: %v", i, err)
		}
		if want := h.relayClient(cfgURL, ""); client != want {
			t.Fatalf("request %d: client relay differs from config relay %q", i, cfgURL)
		}
		seen[cfgURL]++
	}
	if seen[urls[0]] != 2 || seen[urls[1]] != 2 {
		t.Fatalf("relay rotation = %v, want each url used twice", seen)
	}
}

// A relay URL the health sweeper disabled must not be selected, in the config
// or in the client.
func TestRelayURLSkipsDisabledURL(t *testing.T) {
	repo := poolRotationDB(t, `{}`)
	urls := []string{"https://relay-a.vercel.app/relay", "https://relay-b.vercel.app/relay", "https://relay-c.vercel.app/relay"}
	id := relayPool(t, repo, urls...)
	if err := repo.UpdateProxyPool(id, map[string]any{
		"health": map[string]any{urls[1]: map[string]any{"disabled": true}},
	}); err != nil {
		t.Fatalf("disable relay url: %v", err)
	}
	h := NewChatHandler(repo)

	connData := &ConnectionData{ProxyPoolID: id}
	cfgURL, _ := h.resolveEdgeRelay(connData)
	if cfgURL == urls[1] {
		t.Fatalf("config picked disabled relay %q", cfgURL)
	}
	client, err := h.getClientForConnection(connData)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	if want := h.relayClient(cfgURL, ""); client != want {
		t.Fatalf("client relay differs from config relay %q", cfgURL)
	}
}

// An assigned edge-relay pool with no usable URL must not fall back to the
// legacy per-connection relay: the client refuses to go direct, so the config
// would name a relay the request never uses.
func TestEdgeRelayWithoutUsableURLDoesNotFallBack(t *testing.T) {
	repo := poolRotationDB(t, `{}`)
	urls := []string{"https://relay-a.vercel.app/relay", "https://relay-b.vercel.app/relay"}
	id := relayPool(t, repo, urls...)
	health := map[string]any{}
	for _, u := range urls {
		health[u] = map[string]any{"disabled": true}
	}
	if err := repo.UpdateProxyPool(id, map[string]any{"health": health}); err != nil {
		t.Fatalf("disable relay urls: %v", err)
	}
	h := NewChatHandler(repo)

	connData := &ConnectionData{
		ProxyPoolID: id,
		ProviderSpecificData: map[string]any{
			"vercelRelayUrl":    "https://connection-relay.example/relay",
			"connectionNoProxy": "connection.example",
		},
	}
	cfgURL, noProxy := h.resolveEdgeRelay(connData)
	if cfgURL != "" {
		t.Fatalf("config fell back to %q despite an assigned relay pool", cfgURL)
	}
	if noProxy != "" {
		t.Fatalf("config kept a fallback noProxy %q", noProxy)
	}
	if _, err := h.getClientForConnection(connData); err == nil {
		t.Fatal("client accepted an assigned relay pool with no usable url")
	}
}
