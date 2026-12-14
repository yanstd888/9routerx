// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/vault"
)

// BenchmarkProviderLists1200 measures the full dashboard responses, including
// SQLite, credential masking, status computation and serialization. The paged
// usage list also has to ignore the custom nodes when selecting eligible rows.
func BenchmarkProviderLists1200(b *testing.B) {
	for _, sealed := range []bool{false, true} {
		b.Run(fmt.Sprintf("vault=%t", sealed), func(b *testing.B) {
			h := NewDashboardHandler(seedProviderLists(b, sealed))
			for _, endpoint := range []struct {
				path string
				get  http.HandlerFunc
			}{
				{"/api/connections", h.HandleGetConnections},
				{"/api/provider-nodes", h.HandleGetProviderNodes},
				{"/api/providers/client", h.HandleGetProvidersClient},
			} {
				b.Run(endpoint.path[5:], func(b *testing.B) {
					req := httptest.NewRequest(http.MethodGet, endpoint.path, nil)
					b.ReportAllocs()
					var size int
					for b.Loop() {
						rec := httptest.NewRecorder()
						endpoint.get(rec, req)
						if rec.Code != http.StatusOK {
							b.Fatalf("GET %s: %d %s", endpoint.path, rec.Code, rec.Body)
						}
						size = rec.Body.Len()
					}
					b.ReportMetric(float64(size), "response-B/op")
				})
			}
		})
	}
}

func seedProviderLists(b *testing.B, sealed bool) *db.Repo {
	b.Helper()
	database, err := db.OpenDatabase(filepath.Join(b.TempDir(), "data.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { database.Close() })
	if err := db.EnsureCoreSchema(database); err != nil {
		b.Fatal(err)
	}
	repo := db.NewRepo(database)
	if sealed {
		v, err := vault.New(make([]byte, 32))
		if err != nil {
			b.Fatal(err)
		}
		repo.SetVault(v)
	}
	priority := 1
	for i := range 1200 {
		id := fmt.Sprintf("openai-compatible-chat-fixture-%04d", i)
		name := fmt.Sprintf("Fixture %04d", i)
		if _, err := database.Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt)
			VALUES (?, 'openai-compatible', ?, ?, datetime('now'), datetime('now'))`,
			id, name, fmt.Sprintf(`{"prefix":"f%04d","apiType":"chat","baseUrl":"http://localhost/v1"}`, i)); err != nil {
			b.Fatal(err)
		}
		if err := repo.CreateProviderConnectionFull(id, id, "apikey", name, &priority,
			`{"apiKey":"synthetic-test-key","testStatus":"active","providerSpecificData":{"baseUrl":"http://localhost/v1"}}`); err != nil {
			b.Fatal(err)
		}
	}
	for i := range 25 {
		id := fmt.Sprintf("eligible-%02d", i)
		if err := repo.CreateProviderConnection(id, "deepseek", "apikey", id, "synthetic-test-key"); err != nil {
			b.Fatal(err)
		}
	}
	return repo
}
