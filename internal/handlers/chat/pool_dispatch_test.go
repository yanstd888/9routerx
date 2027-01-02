// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

type fakePoolSource map[string]*db.ProxyPool

func (f fakePoolSource) GetProxyPoolContext(ctx context.Context, id string) (*db.ProxyPool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p, ok := f[id]; ok {
		return p, nil
	}
	return nil, fmt.Errorf("proxy pool %s: not found", id)
}

func (f fakePoolSource) ActivePoolIDsContext(ctx context.Context) []string {
	if err := ctx.Err(); err != nil {
		return nil
	}
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// countingProxy is an HTTP proxy that answers every request 200 and records
// how many requests it served.
type countingProxy struct {
	server *httptest.Server
	hits   atomic.Int64
}

func newCountingProxy(t *testing.T) *countingProxy {
	t.Helper()
	p := &countingProxy{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func TestPoolDispatchTransport_RoundRobinsAcrossPools(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{proxyB.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	for i := 0; i < 4; i++ {
		resp, err := client.Get("http://upstream.test/v1/models")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		resp.Body.Close()
	}
	if got := proxyA.hits.Load(); got != 2 {
		t.Fatalf("pool-a hits = %d, want 2", got)
	}
	if got := proxyB.hits.Load(); got != 2 {
		t.Fatalf("pool-b hits = %d, want 2", got)
	}
}

func TestNormalizeProxyPoolIDList_AllSentinelIsExclusive(t *testing.T) {
	got := normalizeProxyPoolIDList([]string{"pool-a", db.ProxyPoolAllSentinel, "pool-b"})
	if len(got) != 1 || got[0] != db.ProxyPoolAllSentinel {
		t.Fatalf("normalizeProxyPoolIDList = %v, want [%s]", got, db.ProxyPoolAllSentinel)
	}
}

func TestPoolDispatchTransport_AllActivePoolsResolvesLive(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{proxyB.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{db.ProxyPoolAllSentinel},
		source:     source,
		counter:    new(atomic.Uint64),
		all:        true,
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	for i := 0; i < 4; i++ {
		resp, err := client.Get("http://upstream.test/v1/models")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		resp.Body.Close()
	}
	if got := proxyA.hits.Load(); got != 2 {
		t.Fatalf("pool-a hits = %d, want 2", got)
	}
	if got := proxyB.hits.Load(); got != 2 {
		t.Fatalf("pool-b hits = %d, want 2", got)
	}

	// The active set is read per request, not frozen when the client was built.
	proxyC := newCountingProxy(t)
	source["pool-c"] = &db.ProxyPool{ID: "pool-c", IsActive: true, Type: "http", URLs: []string{proxyC.server.URL}}
	for i := 0; i < 3; i++ {
		resp, err := client.Get("http://upstream.test/v1/models")
		if err != nil {
			t.Fatalf("request after add %d: %v", i, err)
		}
		resp.Body.Close()
	}
	if got := proxyC.hits.Load(); got != 1 {
		t.Fatalf("pool-c hits = %d, want 1", got)
	}
}

// A pool that is not selected must not advance its member cursor: otherwise a
// pool used every other request lands on the same member every time.
func TestPoolDispatchTransport_RoundRobinsMembersOfEachPool(t *testing.T) {
	a1, a2 := newCountingProxy(t), newCountingProxy(t)
	b1, b2 := newCountingProxy(t), newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{a1.server.URL, a2.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{b1.server.URL, b2.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	for i := 0; i < 4; i++ {
		resp, err := client.Get("http://upstream.test/v1/models")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		resp.Body.Close()
	}
	for name, p := range map[string]*countingProxy{"a1": a1, "a2": a2, "b1": b1, "b2": b2} {
		if got := p.hits.Load(); got != 1 {
			t.Errorf("%s hits = %d, want 1", name, got)
		}
	}
}

func TestPoolDispatchTransport_InactivePoolDropsOut(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: false, Type: "http", URLs: []string{proxyB.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for i := 0; i < 3; i++ {
		resp, err := client.Get("http://upstream.test/")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		resp.Body.Close()
	}
	if proxyB.hits.Load() != 0 {
		t.Fatalf("inactive pool was dialled %d times", proxyB.hits.Load())
	}
	if proxyA.hits.Load() != 3 {
		t.Fatalf("pool-a hits = %d, want 3", proxyA.hits.Load())
	}
}

// Inactive entries at the start of the rotation must not skew the share of
// the live pools on later requests.
func TestPoolDispatchTransport_InactivePoolDoesNotSkewRoundRobin(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	proxyC := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: false, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{proxyB.server.URL}},
		"pool-c": {ID: "pool-c", IsActive: true, Type: "http", URLs: []string{proxyC.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b", "pool-c"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for i := 0; i < 6; i++ {
		resp, err := client.Get("http://upstream.test/v1/models")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		resp.Body.Close()
	}
	if proxyA.hits.Load() != 0 {
		t.Fatalf("inactive pool-a hits = %d, want 0", proxyA.hits.Load())
	}
	if proxyB.hits.Load() != 3 || proxyC.hits.Load() != 3 {
		t.Fatalf("hits b=%d c=%d, want 3/3", proxyB.hits.Load(), proxyC.hits.Load())
	}
}

// A recently failed pool is a last resort, not a dead entry: when every
// candidate is cooling down the request still tries one instead of failing
// without any attempt.
func TestPoolDispatchTransport_StalePoolsAreLastResort(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{proxyB.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}

	// Fresh pool wins while another pool cools down.
	markPoolURLFailed("pool-a", proxyA.server.URL)
	resp, err := client.Get("http://upstream.test/v1/models")
	if err != nil {
		t.Fatalf("fresh-pool request: %v", err)
	}
	resp.Body.Close()
	if proxyA.hits.Load() != 0 || proxyB.hits.Load() != 1 {
		t.Fatalf("fresh preference: a=%d b=%d, want 0/1", proxyA.hits.Load(), proxyB.hits.Load())
	}

	// All candidates cooling down: still one attempt succeeds.
	markPoolURLFailed("pool-b", proxyB.server.URL)
	resp, err = client.Get("http://upstream.test/v1/models")
	if err != nil {
		t.Fatalf("last-resort request: %v", err)
	}
	resp.Body.Close()
	if proxyA.hits.Load()+proxyB.hits.Load() != 2 {
		t.Fatalf("last resort did not attempt any pool: a=%d b=%d", proxyA.hits.Load(), proxyB.hits.Load())
	}
}

func TestPoolDispatchTransport_NoneUsableIsHardError(t *testing.T) {
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: false, Type: "http", URLs: []string{"http://127.0.0.1:1"}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "missing"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	if _, err := client.Get("http://upstream.test/"); err == nil {
		t.Fatal("expected an error when no assigned pool is usable")
	}
}

func TestProxyPoolIDsFromPSD_Normalizes(t *testing.T) {
	psd := map[string]any{"proxyPoolIds": []any{" a ", "b", "a", "", "__none__", "c"}}
	got := proxyPoolIDsFromPSD(psd)
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if ids := proxyPoolIDsFromPSD(map[string]any{"proxyPoolIds": "not-a-list"}); ids != nil {
		t.Fatalf("a scalar binding must be ignored, got %v", ids)
	}
	many := make([]string, 0, maxProxyPoolsPerConnection+5)
	for i := 0; i < maxProxyPoolsPerConnection+5; i++ {
		many = append(many, fmt.Sprintf("p%d", i))
	}
	if got := normalizeProxyPoolIDList(many); len(got) != maxProxyPoolsPerConnection {
		t.Fatalf("cap = %d, want %d", len(got), maxProxyPoolsPerConnection)
	}
}

func TestGetClientForConnection_MultiPoolWinsOverSingleAndIsMarked(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS proxyPools (
		id TEXT PRIMARY KEY,
		isActive INTEGER DEFAULT 1,
		testStatus TEXT,
		data TEXT NOT NULL,
		createdAt TEXT NOT NULL,
		updatedAt TEXT NOT NULL
	);`); err != nil {
		t.Fatalf("create proxyPools: %v", err)
	}
	repo := db.NewRepo(database)
	mk := func(name string) string {
		pool, err := repo.InsertProxyPool(db.ProxyPoolData{Name: name, ProxyURL: "http://172.17.0.1:8001", Type: "http"})
		if err != nil {
			t.Fatalf("insert pool %s: %v", name, err)
		}
		return pool["id"].(string)
	}
	idA := mk("warp")
	idB := mk("warp 2")

	h := NewChatHandler(repo)
	connData := &ConnectionData{ProxyPoolID: idA, ProxyPoolIDs: []string{idB}}
	client, err := h.getClientForConnection(connData)
	if err != nil {
		t.Fatalf("multi-pool client: %v", err)
	}
	if !internalproxy.ForbidsDirectReplay(client) {
		t.Fatal("a multi-pool binding must refuse the direct replay")
	}
	if connData.ResolvedProxyPool != "1 pools" {
		t.Fatalf("egress label = %q, want %q", connData.ResolvedProxyPool, "1 pools")
	}
	again, err := h.getClientForConnection(&ConnectionData{ProxyPoolIDs: []string{idB}})
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if again != client {
		t.Fatal("the same ordered pool list must be served from the client cache")
	}
	single, err := h.getClientForConnection(&ConnectionData{ProxyPoolID: idB})
	if err != nil {
		t.Fatalf("single-pool client: %v", err)
	}
	if single == client {
		t.Fatal("multi-pool and single-pool clients must not share a cache entry")
	}
}

func TestGetClientForConnection_MultiPoolNoneUsable(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS proxyPools (
		id TEXT PRIMARY KEY,
		isActive INTEGER DEFAULT 1,
		testStatus TEXT,
		data TEXT NOT NULL,
		createdAt TEXT NOT NULL,
		updatedAt TEXT NOT NULL
	);`); err != nil {
		t.Fatalf("create proxyPools: %v", err)
	}
	h := NewChatHandler(db.NewRepo(database))
	if _, err := h.getClientForConnection(&ConnectionData{ProxyPoolIDs: []string{"missing-1", "missing-2"}}); err == nil {
		t.Fatal("expected a hard error naming the unusable binding")
	}
}

func TestPoolDispatchTransport_ConcurrentSelectionIsUnique(t *testing.T) {
	proxyA := newCountingProxy(t)
	proxyB := newCountingProxy(t)
	source := fakePoolSource{
		"pool-a": {ID: "pool-a", IsActive: true, Type: "http", URLs: []string{proxyA.server.URL}},
		"pool-b": {ID: "pool-b", IsActive: true, Type: "http", URLs: []string{proxyB.server.URL}},
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-a", "pool-b"},
		source:     source,
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Get("http://upstream.test/")
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	if total := proxyA.hits.Load() + proxyB.hits.Load(); total != 8 {
		t.Fatalf("total hits = %d, want 8", total)
	}
}

// deadlineRoundTripper waits for the request context to expire, then reports
// its error the way a real transport does on a deadline.
type deadlineRoundTripper struct{ calls int }

func (d *deadlineRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	d.calls++
	<-req.Context().Done()
	return nil, req.Context().Err()
}

// An expired request must not put a healthy proxy member into the failure
// cooldown just because the attempt observed the deadline.
func TestPoolDispatchTransport_DoesNotMarkMemberFailedAfterDeadline(t *testing.T) {
	resetPoolURLFailures()
	t.Cleanup(resetPoolURLFailures)

	const proxyURL = "http://proxy.invalid:9"
	rt := &deadlineRoundTripper{}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-deadline"},
		source:     fakePoolSource{"pool-deadline": {ID: "pool-deadline", IsActive: true, Type: "http", URLs: []string{proxyURL}}},
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{proxyURL: rt},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://upstream.test/", nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	if _, err := tr.RoundTrip(req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if rt.calls != 1 {
		t.Fatalf("transport attempts = %d, want 1", rt.calls)
	}
	if poolURLRecentlyFailed("pool-deadline", proxyURL) {
		t.Fatal("proxy member was marked failed after the request deadline expired")
	}
}

// A request cancelled before the first attempt still has an open body; the
// RoundTripper contract requires closing it instead of leaking it.
func TestPoolDispatchTransport_ClosesBodyWhenCanceledBeforeAttempt(t *testing.T) {
	resetPoolURLFailures()
	t.Cleanup(resetPoolURLFailures)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := &trackingBody{}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://upstream.test/", body)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	tr := &poolDispatchTransport{
		ids:        []string{"pool-cancel"},
		source:     fakePoolSource{"pool-cancel": {ID: "pool-cancel", IsActive: true, Type: "http", URLs: []string{"http://proxy.invalid:9"}}},
		counter:    new(atomic.Uint64),
		base:       http.DefaultTransport,
		transports: map[string]http.RoundTripper{},
	}
	if _, err := tr.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !body.closed {
		t.Fatal("request body was not closed when the request was cancelled before any attempt")
	}
}

func TestGetClientForConnectionContextHonorsCancellation(t *testing.T) {
	h := NewChatHandler(poolRotationDB(t, `{}`))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, connData := range map[string]*ConnectionData{
		"single pool": {ProxyPoolID: "pool-cancel"},
		"multi pool":  {ProxyPoolIDs: []string{"pool-cancel"}},
	} {
		if _, err := h.getClientForConnectionContext(ctx, connData); !errors.Is(err, context.Canceled) {
			t.Fatalf("%s: error = %v, want context.Canceled", name, err)
		}
	}
}
