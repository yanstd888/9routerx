// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"net/http"
	"testing"
)

// Antigravity multi-account sign-in contract at the create boundary:
//
//   - Two distinct Google accounts each get their OWN connection row and id.
//   - The same account re-signed-in is refused as a duplicate (409) rather than
//     silently collapsed onto the first account's id — collapsing would make
//     the router "fall back" to the same account's quota.
//   - The duplicate check is provider-scoped: the same Google email on opencode
//     is a different provider and creates its own row (antigravity != opencode).

// createConnectionID posts a create and returns the created id, failing on a
// non-200 response.
func createConnectionID(t *testing.T, router http.Handler, body string) string {
	t.Helper()
	rec := postConnection(t, router, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d, want 200: %s", rec.Code, rec.Body)
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	id, _ := resp["id"].(string)
	if id == "" {
		t.Fatalf("create returned no id: %s", rec.Body)
	}
	return id
}

func TestAntigravityCreate_TwoAccountsGetDistinctIDs(t *testing.T) {
	tests := []struct {
		name  string
		first string
		next  string
	}{
		{
			name:  "email at the top level of data",
			first: `{"provider":"antigravity","authType":"oauth","name":"Alpha","data":{"email":"alpha@gmail.com","accessToken":"tok-a"}}`,
			next:  `{"provider":"antigravity","authType":"oauth","name":"Beta","data":{"email":"beta@gmail.com","accessToken":"tok-b"}}`,
		},
		{
			name:  "email nested under providerSpecificData",
			first: `{"provider":"antigravity","authType":"oauth","name":"Alpha","providerSpecificData":{"email":"alpha@gmail.com","projectId":"p-alpha"},"apiKey":"tok-a"}`,
			next:  `{"provider":"antigravity","authType":"oauth","name":"Beta","providerSpecificData":{"email":"beta@gmail.com","projectId":"p-beta"},"apiKey":"tok-b"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, cleanup := setupTestDB(t)
			defer cleanup()
			router := setupTestRouter(repo)

			idA := createConnectionID(t, router, tt.first)
			idB := createConnectionID(t, router, tt.next)

			if idA == idB {
				t.Fatalf("two different Google accounts share connection id %q", idA)
			}

			conns, err := repo.GetProviderConnections("antigravity", false)
			if err != nil {
				t.Fatalf("list connections: %v", err)
			}
			if len(conns) != 2 {
				t.Fatalf("antigravity rows = %d, want 2", len(conns))
			}
			seen := map[string]bool{}
			for _, c := range conns {
				if seen[c.ID] {
					t.Fatalf("duplicate connection id %q across rows", c.ID)
				}
				seen[c.ID] = true
			}
		})
	}
}

// The same account re-signed-in must not silently collapse onto the first row's
// id, and the second account's row must survive untouched.
func TestAntigravityCreate_SameAccountReSignInIsDuplicate(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	firstID := createConnectionID(t, router,
		`{"provider":"antigravity","authType":"oauth","name":"Alpha","data":{"email":"alpha@gmail.com","accessToken":"tok-a"}}`)
	createConnectionID(t, router,
		`{"provider":"antigravity","authType":"oauth","name":"Beta","data":{"email":"beta@gmail.com","accessToken":"tok-b"}}`)

	// Same account (same email) in the other stored shape: still the same account.
	dup := postConnection(t, router,
		`{"provider":"antigravity","authType":"oauth","name":"Alpha again","providerSpecificData":{"email":"alpha@gmail.com"},"apiKey":"tok-a2"}`)
	if dup.Code != http.StatusConflict {
		t.Fatalf("re-login of the same account = %d, want 409: %s", dup.Code, dup.Body)
	}
	var conflict map[string]any
	if err := json.Unmarshal(dup.Body.Bytes(), &conflict); err != nil {
		t.Fatalf("decode conflict: %v", err)
	}
	if code, _ := conflict["code"].(string); code != "duplicate" {
		t.Errorf("code = %q, want duplicate", code)
	}
	if dupMeta, ok := conflict["duplicate"].(map[string]any); ok {
		if got, _ := dupMeta["existingId"].(string); got != firstID {
			t.Errorf("existingId = %q, want the first account's %q", got, firstID)
		}
	}

	// Still exactly two rows — the refused create inserted nothing, and the
	// other account was not replaced.
	conns, err := repo.GetProviderConnections("antigravity", false)
	if err != nil {
		t.Fatalf("list connections: %v", err)
	}
	if len(conns) != 2 {
		t.Fatalf("antigravity rows = %d, want 2 after the refused re-login", len(conns))
	}
}

// Provider isolation at the create boundary: Antigravity and opencode are
// independent providers. The same Google email on opencode is not an
// Antigravity duplicate, and the two rows keep their own ids.
func TestAntigravityCreate_OpencodeSameEmailIsNotDuplicate(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	agID := createConnectionID(t, router,
		`{"provider":"antigravity","authType":"oauth","name":"Antigravity Shared","data":{"email":"shared@gmail.com","accessToken":"tok-ag"}}`)
	ocID := createConnectionID(t, router,
		`{"provider":"opencode","authType":"apikey","name":"opencode Shared","apiKey":"sk-opencode","data":{"email":"shared@gmail.com"}}`)

	if agID == ocID {
		t.Fatalf("antigravity and opencode rows share id %q", agID)
	}
	agConns, err := repo.GetProviderConnections("antigravity", false)
	if err != nil {
		t.Fatalf("list antigravity: %v", err)
	}
	if len(agConns) != 1 || agConns[0].ID != agID {
		t.Fatalf("antigravity rows = %+v, want only %q", agConns, agID)
	}
	ocConns, err := repo.GetProviderConnections("opencode", false)
	if err != nil {
		t.Fatalf("list opencode: %v", err)
	}
	if len(ocConns) != 1 || ocConns[0].ID != ocID {
		t.Fatalf("opencode rows = %+v, want only %q", ocConns, ocID)
	}
}
