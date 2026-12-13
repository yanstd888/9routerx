// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/models"
)

// probeRoundTripFunc adapts a function to http.RoundTripper so a probe test can
// observe (and refuse) the dial without a listening socket.
type probeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f probeRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// countingServer is an httptest upstream that counts the requests it receives.
func countingServer(t *testing.T, hits *int32, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		if body != "" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// F-2892b08097: GET /api/providers/{id}/models dials the connection's stored
// baseUrl. With private networking not opted in, a loopback base must never be
// reached (and the stored key must not be sent there).
func TestConnectionModelsProbeBlocksPrivateBaseURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits int32
	srv := countingServer(t, &hits, `{"data":[{"id":"m"}]}`)

	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateProviderConnectionFull("conn-ssrf", "openai-compatible-ssrf", "compatible", "ssrf", nil,
		`{"apiKey":"sk-secret","providerSpecificData":{"baseUrl":"`+srv.URL+`"}}`); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	h := NewDashboardHandler(repo)
	r := chi.NewRouter()
	r.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)
	req := httptest.NewRequest(http.MethodGet, "/api/providers/conn-ssrf/models", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("the model probe reached a private base URL %d time(s); status %d body %s", got, rec.Code, rec.Body.String())
	}
}

// F-c63c3a2aab: the custom-provider quota fetch dials the stored baseUrl.
func TestCustomCreditsUsageBlocksPrivateBaseURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits int32
	srv := countingServer(t, &hits, `{"credits":1,"total":2,"used":1}`)

	res, ok := fetchCustomCreditsUsage(context.Background(), "openai-compatible-custom", map[string]any{
		"apiKey":               "sk-custom",
		"providerSpecificData": map[string]any{"baseUrl": srv.URL},
	})
	if !ok {
		t.Fatalf("expected a handled result, got %+v", res)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("the quota fetch reached a private base URL %d time(s)", got)
	}
}

// F-c63c3a2aab: an absolute quotaPath replaces the configured base URL, so the
// stored key would travel to a host the operator never configured for it.
func TestCustomCreditsUsageRejectsAbsoluteQuotaPath(t *testing.T) {
	var hits int32
	target := countingServer(t, &hits, `{"credits":1,"total":2,"used":1}`)
	base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the base URL was dialed for an absolute quotaPath: %s", r.URL)
	}))
	defer base.Close()

	res, ok := fetchCustomCreditsUsage(context.Background(), "openai-compatible-custom", map[string]any{
		"apiKey": "sk-custom",
		"providerSpecificData": map[string]any{
			"baseUrl":   base.URL,
			"quotaPath": target.URL + "/credits",
		},
	})
	if !ok {
		t.Fatalf("expected a handled result, got %+v", res)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("an absolute quotaPath was dialed %d time(s)", got)
	}
	if !strings.Contains(res.message, "relative") {
		t.Fatalf("expected a refusal naming the relative path rule, got %q", res.message)
	}
}

// F-527e956e8d: a connection probe without a proxy falls back to the default
// client, which must still carry the SSRF guard.
func TestConnectionProbeDirectClientBlocksPrivateUpstream(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits int32
	srv := countingServer(t, &hits, "{}")

	status, _, err := connectionProbeDo(context.Background(), nil, http.MethodGet, srv.URL+"/models", nil, nil)
	if err == nil {
		t.Fatalf("the probe reached a private upstream: status %d", status)
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("the probe dialed a private upstream %d time(s)", got)
	}
}

// F-527e956e8d: the default probe client follows an upstream 30x to another
// origin, carrying x-api-key that net/http does not strip.
func TestConnectionProbeRefusesCrossOriginRedirect(t *testing.T) {
	var targetHits int32
	target := countingServer(t, &targetHits, "{}")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/models", http.StatusFound)
	}))
	defer origin.Close()

	_, _, err := connectionProbeDo(context.Background(), nil, http.MethodGet, origin.URL+"/models",
		map[string]string{"x-api-key": "secret"}, nil)
	if err == nil {
		t.Fatal("the probe followed a cross-origin redirect without an error")
	}
	if got := atomic.LoadInt32(&targetHits); got != 0 {
		t.Fatalf("the probe followed a redirect to another origin %d time(s)", got)
	}
}

// X-0269fbbb38: the Devin catalogue probe judges only URL literals, then dials
// with an unguarded client. A hostname that resolves to loopback must be
// refused before any dial.
func TestDevinCatalogRejectsResolvedLoopbackBaseURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	original := handlerutil.ResolvePublicAddrs
	t.Cleanup(func() { handlerutil.ResolvePublicAddrs = original })
	handlerutil.ResolvePublicAddrs = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("127.0.0.1")}, nil
	}
	var dialed int32
	client := &http.Client{Transport: probeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&dialed, 1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})}

	req := httptest.NewRequest(http.MethodGet, "/api/providers/conn-devin/models", nil)
	req = req.WithContext(withProbeClient(req.Context(), client))
	conn := &models.ProviderConnection{
		ID:   "conn-devin",
		Data: `{"apiKey":"devin-key","providerSpecificData":{"baseUrl":"http://rebind.example"}}`,
	}
	h := &DashboardHandler{}
	rec := httptest.NewRecorder()
	h.writeDevinConnectionModels(rec, req, conn)

	if got := atomic.LoadInt32(&dialed); got != 0 {
		t.Fatalf("the Devin probe dialed a hostname resolving to loopback %d time(s); status %d", got, rec.Code)
	}
}

// F-08dbb7bf50: the node update path stores baseUrl without the URL gate its
// create sibling applies, and the probe dials it later.
func TestUpdateProviderNodeRejectsInternalBaseURL(t *testing.T) {
	repo, cleanup := setupNodeTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	node, err := repo.CreateProviderNode("openai-compatible-chat-abc", "openai-compatible", "Old",
		`{"prefix":"acme","apiType":"chat","baseUrl":"https://a.example.com/v1"}`)
	if err != nil || node == nil {
		t.Fatalf("seed node: %v", err)
	}
	for _, baseURL := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://127.0.0.1:11434/v1",
		"http://192.168.1.10/v1",
		"http://0.0.0.0:8080/v1",
	} {
		rec := putNode(t, router, node.ID,
			`{"name":"N","prefix":"acme","apiType":"chat","baseUrl":"`+baseURL+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("baseUrl %q: status = %d, want 400 (%s)", baseURL, rec.Code, rec.Body.String())
		}
	}
}

// F-57465dfc54: the validation probe checks only the typed URL, then follows
// redirects on the default client.
func TestValidateProbeRefusesCrossOriginRedirect(t *testing.T) {
	var targetHits int32
	target := countingServer(t, &targetHits, "{}")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/models", http.StatusFound)
	}))
	defer origin.Close()

	_, _, err := validateProbeDo(context.Background(), http.MethodGet, origin.URL+"/v1/models", nil, nil)
	if err == nil {
		t.Fatal("the validation probe followed a cross-origin redirect without an error")
	}
	if got := atomic.LoadInt32(&targetHits); got != 0 {
		t.Fatalf("the validation probe followed a redirect to another origin %d time(s)", got)
	}
}

// F-e0b0f2d1de: the arena's client has the default transport and redirect
// policy, so an upstream-chosen Location is dialed unguarded.
func TestArenaRefusesCrossOriginRedirect(t *testing.T) {
	var targetHits int32
	target := countingServer(t, &targetHits, `{"choices":[{"message":{"content":"internal"}}]}`)
	_, router, cleanup := arenaFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/chat/completions", http.StatusFound)
	})
	defer cleanup()

	arenaCall(t, router, map[string]any{
		"prompt":  "hi",
		"members": []string{"openai-compatible-arena/arena-model"},
	})
	if got := atomic.LoadInt32(&targetHits); got != 0 {
		t.Fatalf("the arena followed a redirect to another origin %d time(s)", got)
	}
}

// F-b20a989d31 and X-a0422ec815: the jailbreak import dial guard treats
// 0.0.0.0/8 and other special-purpose ranges as public, and IPv6 transition
// addresses are judged by their wrapper instead of the IPv4 they carry.
func TestJailbreakImportGuardRejectsSpecialPurposeRanges(t *testing.T) {
	imp := newJailbreakImporter()
	imp.allowPrivate = false
	for _, address := range []string{
		"0.1.2.3:80",              // 0.0.0.0/8, routed to the local host on Linux
		"198.18.0.1:80",           // RFC2544 benchmark
		"192.0.0.192:80",          // Oracle Cloud metadata
		"192.88.99.1:80",          // deprecated 6to4 relay anycast
		"[64:ff9b::a9fe:a9fe]:80", // NAT64-wrapped 169.254.169.254
		"[2002:a9fe:a9fe::1]:80",  // 6to4-wrapped 169.254.169.254
	} {
		if err := imp.dialControl("tcp", address, nil); err == nil {
			t.Errorf("dialControl accepted %s", address)
		}
	}
	if err := imp.dialControl("tcp", "8.8.8.8:443", nil); err != nil {
		t.Errorf("dialControl refused a public address: %v", err)
	}
}
