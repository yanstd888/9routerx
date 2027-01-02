// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/models"
)

func TestSelectConnectionsNeedingRefresh(t *testing.T) {
	now := time.Now()
	mk := func(id, authType, data string) *models.ProviderConnection {
		return &models.ProviderConnection{ID: id, Provider: "kiro", AuthType: authType, Data: data}
	}

	tests := []struct {
		name string
		conn *models.ProviderConnection
		want bool
	}{
		{
			name: "expiring oauth connection is due",
			conn: mk("c1", "oauth", `{"refreshToken":"rt","expiresAt":"`+now.Add(10*time.Minute).UTC().Format(time.RFC3339)+`"}`),
			want: true,
		},
		{
			name: "fresh oauth connection is not due",
			conn: mk("c2", "oauth", `{"refreshToken":"rt","expiresAt":"`+now.Add(2*time.Hour).UTC().Format(time.RFC3339)+`"}`),
			want: false,
		},
		{
			name: "apikey connection is not due",
			conn: mk("c3", "apikey", `{"apiKey":"sk","expiresAt":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`"}`),
			want: false,
		},
		{
			name: "missing refresh token is not due",
			conn: mk("c4", "oauth", `{"expiresAt":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`"}`),
			want: false,
		},
		{
			name: "missing expiry is not due",
			conn: mk("c5", "oauth", `{"refreshToken":"rt"}`),
			want: false,
		},
		{
			name: "parked connection is not retried on every tick",
			conn: mk("c6", "oauth", `{"refreshToken":"rt","expiresAt":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`","oauthLockedUntil":"`+now.Add(20*time.Minute).UTC().Format(time.RFC3339)+`"}`),
			want: false,
		},
		{
			name: "expired park lets the connection back in",
			conn: mk("c7", "oauth", `{"refreshToken":"rt","expiresAt":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`","oauthLockedUntil":"`+now.Add(-time.Minute).UTC().Format(time.RFC3339)+`"}`),
			want: true,
		},
		{
			name: "malformed park is not due-blocking",
			conn: mk("c8", "oauth", `{"refreshToken":"rt","expiresAt":"`+now.Add(time.Minute).UTC().Format(time.RFC3339)+`","oauthLockedUntil":"soon"}`),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SelectConnectionsNeedingRefresh([]*models.ProviderConnection{tt.conn}, now)
			if (len(got) > 0) != tt.want {
				t.Errorf("due = %v, want %v", len(got) > 0, tt.want)
			}
		})
	}
}

// backgroundTestRepo opens a real SQLite database with the connection table
// the background refresh reads and writes.
func backgroundTestRepo(t *testing.T) *db.Repo {
	t.Helper()
	sqlDB, err := db.OpenDatabase(filepath.Join(t.TempDir(), "background.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if _, err := sqlDB.Exec(`CREATE TABLE providerConnections (
		id TEXT PRIMARY KEY, provider TEXT NOT NULL, authType TEXT NOT NULL,
		name TEXT, email TEXT, priority INTEGER, isActive INTEGER DEFAULT 1,
		data TEXT NOT NULL, lastUsedAt TEXT, consecutiveUseCount INTEGER DEFAULT 0,
		createdAt TEXT NOT NULL, updatedAt TEXT NOT NULL,
		disabledReason TEXT, disabledAt TEXT)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	return db.NewRepo(sqlDB)
}

// The background refresh shares the request path's per-connection lock: the
// refresh token is single-use, so two exchanges of the same connection would
// brick the grant and the background snapshot could overwrite the request
// path's persisted rotation.
func TestBackgroundRefreshTakesConnectionLock(t *testing.T) {
	ResetRefreshSlots()
	t.Cleanup(ResetRefreshSlots)

	repo := backgroundTestRepo(t)
	const connID = "conn-bg-lock"
	expires := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt, disabledReason, disabledAt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		connID, "bg-lock-test", "oauth", "n", 1,
		`{"refreshToken":"rt-old","accessToken":"old","expiresAt":"`+expires+`"}`,
		"2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z", "", "",
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	Register("bg-lock-test", func(_ context.Context, _ *Params) (*TokenResult, error) {
		close(entered)
		<-release
		return &TokenResult{AccessToken: "new", RefreshToken: "rt-new", ExpiresIn: 3600}, nil
	})
	t.Cleanup(func() { Unregister("bg-lock-test") })

	done := make(chan struct{})
	go func() {
		defer close(done)
		refreshBackgroundConnection(context.Background(), repo, ConnectionNeedingRefresh{
			ID: connID, Provider: "bg-lock-test", RefreshToken: "rt-old", AccessToken: "old",
		})
	}()
	<-entered

	if SlotFor(connID).Mu.TryLock() {
		SlotFor(connID).Mu.Unlock()
		close(release)
		<-done
		t.Fatal("background refresh exchanged the token without holding the per-connection refresh lock")
	}
	close(release)
	<-done
}

// A stored payload the merge cannot read must not be overwritten with the
// partial parse: the refresh is skipped before the single-use token is spent,
// and the row keeps its original bytes.
func TestBackgroundRefreshSkipsMalformedData(t *testing.T) {
	ResetRefreshSlots()
	t.Cleanup(ResetRefreshSlots)

	repo := backgroundTestRepo(t)
	const connID = "conn-bg-malformed"
	expires := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	original := `{"refreshToken":"rt-old","accessToken":"old","expiresAt":"` + expires + `","keepMe":"keep", BROKEN`
	if _, err := repo.RawDB().Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, isActive, data, createdAt, updatedAt, disabledReason, disabledAt)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		connID, "bg-malformed-test", "oauth", "n", 1, original,
		"2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z", "", "",
	); err != nil {
		t.Fatalf("insert connection: %v", err)
	}

	exchanged := false
	Register("bg-malformed-test", func(_ context.Context, _ *Params) (*TokenResult, error) {
		exchanged = true
		return &TokenResult{AccessToken: "new", RefreshToken: "rt-new", ExpiresIn: 3600}, nil
	})
	t.Cleanup(func() { Unregister("bg-malformed-test") })

	refreshBackgroundConnection(context.Background(), repo, ConnectionNeedingRefresh{
		ID: connID, Provider: "bg-malformed-test", RefreshToken: "rt-old", AccessToken: "old",
	})

	if exchanged {
		t.Error("background refresh exchanged a token it could not persist")
	}
	conn, err := repo.GetProviderConnectionByID(connID)
	if err != nil || conn == nil {
		t.Fatalf("read row: %v", err)
	}
	if conn.Data != original {
		t.Errorf("stored data was rewritten:\n got %s\nwant %s", conn.Data, original)
	}
}

func TestRefreshKiroRegistered(t *testing.T) {
	if Get("kiro") == nil {
		t.Fatal("kiro refresher not registered")
	}
}

func TestRefreshKiroRejectsInvalidRegion(t *testing.T) {
	_, err := refreshKiro(context.Background(), &Params{
		RefreshToken:         "rt",
		ProviderSpecificData: map[string]string{"clientId": "cid", "clientSecret": "cs", "region": "evil;region"},
	})
	if err == nil || !strings.Contains(err.Error(), "invalid region") {
		t.Errorf("expected invalid region error, got %v", err)
	}
}
