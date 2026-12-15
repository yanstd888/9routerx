package executor

import (
	"bytes"
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/dbtest"
	"9routerx/proxy/internal/providers"
	"9routerx/proxy/internal/providers/freemilk"
	"9routerx/proxy/internal/proxy"
)

func TestFreeMilkExecutorGate(t *testing.T) {
	RegisterAll()
	freemilk.SetEnabled(false)
	t.Cleanup(func() { freemilk.SetEnabled(false) })
	if Get("freemilk") != nil {
		t.Fatal("executor enabled without opt-in")
	}
	freemilk.SetEnabled(true)
	run := Get("freemilk")
	if run == nil {
		t.Fatal("executor missing")
	}
	freemilk.SetEnabled(false)
	err := run(httptest.NewRecorder(), &Request{Ctx: t.Context()})
	var up *proxy.UpstreamError
	if !errors.As(err, &up) || up.StatusCode != 403 || !bytes.Contains(up.Body, []byte("FREEMILK_ENABLED")) {
		t.Error("selected executor must respect kill switch")
	}
}

func freeMilkDB(t *testing.T) *db.Repo {
	t.Helper()
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := dbtest.CreateTables(sqlDB); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(sqlDB)
	if err := repo.CreateProviderConnectionFull("account", "freemilk", "oauth", "Test", nil, `{"accessToken":"old","apiKey":"old","refreshToken":"fixture","providerSpecificData":{"deviceId":"device"},"keep":1}`); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestFreeMilkChat(t *testing.T) {
	freemilk.SetEnabled(true)
	t.Cleanup(func() { freemilk.SetEnabled(false) })
	for _, tt := range []struct {
		name                               string
		first, status, attempts, refreshes int
		word, want                         string
		stream                             bool
	}{
		{"refresh and fold", 401, 200, 2, 1, "", "ok", false},
		{"stream", 200, 200, 1, 0, "", "[DONE]", true},
		{"second unauthorized", 401, 401, 2, 1, "", "login", false},
		{"unsupported", 403, 403, 1, 0, "unsupported client", "versi", false},
		{"quota", 402, 429, 1, 0, "allowance reached", "kuota", false},
		{"unknown mode", 200, 400, 0, 0, "", "mode untuk sample tidak ditemukan di katalog akun", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := freeMilkDB(t)
			var chats, refreshes, catalogs atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/auth/models":
					catalogs.Add(1)
					if tt.attempts == 0 {
						io.WriteString(w, `{"models":[]}`)
						return
					}
					io.WriteString(w, `{"models":[{"id":"sample","api_format":"chat_completions","mode":"catalog-mode"}]}`)
				case "/auth/refresh":
					refreshes.Add(1)
					if r.Header.Get("X-Device-Id") != "device" {
						t.Error("lost device")
					}
					io.WriteString(w, `{"access_token":"fresh","refresh_token":"rotated","expires_in":3600}`)
				case "/chat/completions":
					n := chats.Add(1)
					expected := "Bearer old"
					if n > 1 {
						expected = "Bearer fresh"
					}
					if r.Header.Get("Authorization") != expected || r.Header.Get("X-Milq-Mode") != "catalog-mode" || r.Header.Get("Accept-Language") != "en-US,en" {
						t.Error("invalid chat headers")
					}
					var payload struct {
						Max    int        `json:"max_tokens"`
						Effort string     `json:"reasoning_effort"`
						Stream bool       `json:"stream"`
						Tools  []struct{} `json:"tools"`
						Choice string     `json:"tool_choice"`
					}
					if err := json.UnmarshalRead(r.Body, &payload); err != nil || payload.Max != 128000 || payload.Effort != "medium" || !payload.Stream || len(payload.Tools) != 1 || payload.Choice != "auto" {
						t.Error("bad wire body")
					}
					status := tt.first
					if n > 1 {
						status = tt.status
					}
					if status != 200 {
						http.Error(w, tt.word, status)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, `data: {"id":"chatcmpl-test","model":"sample","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}

data: [DONE]

`)
				default:
					t.Error("unknown endpoint")
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			req := &Request{Ctx: t.Context(), Client: srv.Client(), Provider: "freemilk", Config: &providers.ProviderConfig{}, APIKey: "old", ConnectionID: "account", Connections: repo, ConnData: map[string]any{"deviceId": "device"}, IsStream: tt.stream, Body: []byte(`{"model":"sample","messages":[{"role":"user","content":"hi"}],"max_tokens":3,"reasoning_effort":"medium","tools":[{}],"tool_choice":"auto"}`)}
			rec := httptest.NewRecorder()
			service := freeMilkService{apiBase: srv.URL, chatBase: srv.URL}
			err := service.forward(rec, req)
			if tt.status == 200 {
				if err != nil || !strings.Contains(rec.Body.String(), tt.want) || (!tt.stream && strings.Contains(rec.Body.String(), "data: ")) {
					t.Errorf("invalid chat response: %v", err)
				}
			} else {
				var up *proxy.UpstreamError
				if !errors.As(err, &up) || up.StatusCode != tt.status || !bytes.Contains(up.Body, []byte(tt.want)) {
					t.Errorf("wrong failure: %v", err)
				}
			}
			if int(chats.Load()) != tt.attempts || int(refreshes.Load()) != tt.refreshes || catalogs.Load() != 1 {
				t.Errorf("chat=%d refresh=%d catalog=%d", chats.Load(), refreshes.Load(), catalogs.Load())
			}
			if tt.refreshes > 0 {
				conn, err := repo.GetProviderConnectionByID("account")
				if err != nil || conn == nil {
					t.Fatal("connection unavailable")
				}
				var stored struct {
					Access  string    `json:"accessToken"`
					Key     string    `json:"apiKey"`
					Refresh string    `json:"refreshToken"`
					Expires time.Time `json:"expiresAt"`
					Keep    int       `json:"keep"`
				}
				if err := json.Unmarshal([]byte(conn.Data), &stored); err != nil || stored.Access != "fresh" || stored.Key != "fresh" || stored.Refresh != "rotated" || stored.Keep != 1 || stored.Expires.IsZero() {
					t.Error("refresh not persisted correctly")
				}
			}
		})
	}
}

func TestFreeMilkCatalogIsolation(t *testing.T) {
	var c freeMilkCache
	now := time.Now()
	c.put("a", []freemilk.Model{{ID: "m", Mode: "one"}}, now)
	if got := c.get("a", now.Add(9*time.Minute)); len(got) != 1 || got[0].Mode != "one" {
		t.Error("cache miss")
	}
	if c.get("b", now) != nil || c.get("a", now.Add(10*time.Minute)) != nil {
		t.Error("shared or expired catalog")
	}
}
