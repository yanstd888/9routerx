// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	json "encoding/json/v2"
	"fmt"
	"math/big"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// ProxyPoolAllSentinel binds a connection to every active pool. The dispatcher
// resolves the set per request, so pools added, removed or deactivated later
// take effect without rewriting the connection.
const ProxyPoolAllSentinel = "__all__"

// ProxyPool represents a pool of proxy URLs for routing requests.
type ProxyPool struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	IsActive    bool     `json:"isActive"`
	URLs        []string `json:"urls"`
	Strategy    string   `json:"strategy"` // "round-robin" or "random"
	Type        string   `json:"type"`     // "http", "vercel", "cloudflare", "deno", "netlify"
	NoProxy     string   `json:"noProxy"`
	StrictProxy bool     `json:"strictProxy"`
	// RelaySecret is data.relaySecret: the shared secret a deployed edge relay
	// requires on every request. Empty for pools deployed before the gate
	// existed (and for non-relay pools).
	RelaySecret string `json:"-"`
	// AllowedHosts is data.allowedHosts: the target-host allowlist baked into
	// a deployed edge relay. Dashboard probes target an allowed host instead of
	// a fixed public URL when one is configured.
	AllowedHosts []string `json:"allowedHosts,omitempty"`
	// TestStatus is the proxyPools.testStatus column: "failed" marks a pool
	// whose last probe failed. Rotation never picks a failed pool (a dead
	// member must be replaced by the healthy ones, not retried forever).
	TestStatus string `json:"testStatus,omitempty"`
	// AutoDeactivated reports data.autoDeactivated: the pool was taken out of
	// rotation by a failed probe (not by the operator). A passing probe later
	// brings it back automatically; a manual disable never carries the flag.
	AutoDeactivated bool `json:"-"`
	// DisabledURLs is data.health's `disabled` flag per URL: the health
	// sweeper keeps a manually managed URL in the pool but takes it out of
	// rotation after repeated failures. Never persisted as a struct field.
	DisabledURLs map[string]bool `json:"-"`
	index        uint64          // atomic counter for round-robin
	probeIndex   uint64          // atomic counter for dashboard probes
	// rotation is the shared cursor pair when this pool came from
	// GetProxyPool. Pools built elsewhere (tests, fixtures) fall back to the
	// per-value counters above. Probe and production cursors are separate so a
	// dashboard probe never consumes a production rotation slot.
	rotation *poolRotation
}

// poolRotation is the per-database, per-pool cursor pair. One entry lives in
// proxyPoolRotations for the life of the pool row.
type poolRotation struct {
	next  atomic.Uint64
	probe atomic.Uint64
}

// nextIndex advances the shared cursor when there is one, so reading a fresh
// row does not reset rotation. Zero-based: the first pick is element 0.
func (p *ProxyPool) nextIndex() uint64 {
	if p.rotation != nil {
		return p.rotation.next.Add(1) - 1
	}
	return atomic.AddUint64(&p.index, 1) - 1
}

// nextProbeIndex is nextIndex for dashboard probes: same sharing across fresh
// reads, its own cursor.
func (p *ProxyPool) nextProbeIndex() uint64 {
	if p.rotation != nil {
		return p.rotation.probe.Add(1) - 1
	}
	return atomic.AddUint64(&p.probeIndex, 1) - 1
}

// IsEdgeRelay reports whether a pool is an edge relay (vercel/cloudflare/deno/
// netlify) rather than a dialable HTTP proxy. A relay is an ordinary HTTPS
// endpoint that forwards to whichever upstream the x-relay-target / x-relay-path
// headers name, so it must never be dialed with http.ProxyURL — that produces
// "malformed HTTP status code".
//
// A pool typed "http" (or with no type) whose URL sits on a known edge platform
// is still a relay: those hosts answer HTTP requests, not CONNECT tunnels, so a
// pasted relay URL created with the wrong type would otherwise be dialed as a
// proxy and every request would fail. The URL host decides in that case, which is
// what keeps this predicate and the pool's actual transport from disagreeing.
//
// One predicate for all four platforms: they share a contract, so a fifth edge
// runtime belongs here rather than in every caller's own list.
func (p *ProxyPool) IsEdgeRelay() bool {
	if p == nil {
		return false
	}
	switch p.Type {
	case "vercel", "cloudflare", "deno", "netlify":
		return true
	case "", "http":
		for _, u := range p.URLs {
			if IsEdgeRelayURL(u) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// IsEdgeRelayURL reports whether a URL is hosted on a platform that serves edge
// relays rather than CONNECT proxies (Vercel, Cloudflare Workers, Deno Deploy,
// Netlify Functions). It exists so a relay URL pasted into a pool declared as a
// plain HTTP proxy is recognised for what it is before any dial.
func IsEdgeRelayURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{"vercel.app", "workers.dev", "deno.dev", "netlify.app"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return strings.HasSuffix(strings.ToLower(u.Path), "/.netlify/functions/relay")
}

// proxyPoolWriteMu serialises UpdateProxyPool's read-modify-write of the data
// blob: the SELECT and the UPDATE are separate statements, so two concurrent
// writers could each merge into the same stale snapshot and the later write
// would drop the other writer's keys. The gateway is one process per database,
// so a package mutex is the whole fix.
var proxyPoolWriteMu sync.Mutex

var proxyPoolRotations sync.Map // map[poolRotationKey]*poolRotation

// poolRotationKey scopes a rotation cursor to one database handle and pool.
// Keyed by pool id alone, two databases holding the same id shared a cursor.
// The database is held weakly: the registry must not keep a closed handle (and
// its driver connections) alive for the life of the process.
type poolRotationKey struct {
	db     weak.Pointer[sql.DB]
	poolID string
}

func newPoolRotationKey(database *sql.DB, poolID string) poolRotationKey {
	return poolRotationKey{db: weak.Make(database), poolID: poolID}
}

// invalidateActivePoolIDs drops this Repo's rotation candidate cache. It
// stores a typed nil pointer rather than a nil slice: a nil slice asserts to
// []string successfully, which would leave the cache permanently empty.
func (r *Repo) invalidateActivePoolIDs() {
	r.activePoolIDs.Store((*[]string)(nil))
}

// GetProxyPool reads a proxy pool from the proxyPools table.
func (r *Repo) GetProxyPool(poolID string) (*ProxyPool, error) {
	return r.GetProxyPoolContext(context.Background(), poolID)
}

// GetProxyPoolContext is GetProxyPool bound to the caller's request context so
// a cancelled request stops waiting on the lookup.
func (r *Repo) GetProxyPoolContext(ctx context.Context, poolID string) (*ProxyPool, error) {
	var data string
	var isActive int
	var testStatus string
	err := r.db.QueryRowContext(ctx,
		`SELECT data, isActive, COALESCE(testStatus, '') FROM proxyPools WHERE id = ?`, poolID,
	).Scan(&data, &isActive, &testStatus)
	if err != nil && strings.Contains(err.Error(), "no such column") {
		// A legacy database (or a fixture) predates the testStatus column.
		err = r.db.QueryRowContext(ctx,
			`SELECT data, isActive FROM proxyPools WHERE id = ?`, poolID,
		).Scan(&data, &isActive)
		testStatus = ""
	}
	if err != nil {
		return nil, fmt.Errorf("proxy pool %s: %w", poolID, err)
	}

	var raw map[string]any
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return nil, fmt.Errorf("parse pool data: %w", err)
	}

	pool := &ProxyPool{
		ID:              poolID,
		IsActive:        isActive == 1,
		TestStatus:      testStatus,
		AutoDeactivated: raw["autoDeactivated"] == true,
		Name:            handlerutil.GetString(raw, "name"),
		Strategy:        handlerutil.GetString(raw, "strategy"),
	}

	if urls, ok := raw["urls"].([]any); ok {
		for _, u := range urls {
			if s, ok := u.(string); ok && s != "" {
				pool.URLs = append(pool.URLs, s)
			}
		}
	}
	if len(pool.URLs) == 0 {
		if singleURL := handlerutil.GetString(raw, "proxyUrl"); singleURL != "" {
			pool.URLs = append(pool.URLs, singleURL)
		}
	}

	pool.Type = handlerutil.GetString(raw, "type")
	if pool.Type == "" {
		pool.Type = "http"
	}
	pool.NoProxy = handlerutil.GetString(raw, "noProxy")
	pool.RelaySecret = handlerutil.GetString(raw, "relaySecret")
	if hosts, ok := raw["allowedHosts"].([]any); ok {
		for _, h := range hosts {
			if s, ok := h.(string); ok && s != "" {
				pool.AllowedHosts = append(pool.AllowedHosts, s)
			}
		}
	}
	if sp, ok := raw["strictProxy"].(bool); ok {
		pool.StrictProxy = sp
	}
	if health, ok := raw["health"].(map[string]any); ok {
		for u, entry := range health {
			if m, ok := entry.(map[string]any); ok {
				if disabled, _ := m["disabled"].(bool); disabled {
					if pool.DisabledURLs == nil {
						pool.DisabledURLs = make(map[string]bool)
					}
					pool.DisabledURLs[u] = true
				}
			}
		}
	}

	if pool.Strategy == "" {
		pool.Strategy = "round-robin"
	}

	// Rotation state is shared per database and pool; the pool value itself is
	// always the row just read, so an external writer is visible immediately.
	key := newPoolRotationKey(r.db, poolID)
	cursor, loaded := proxyPoolRotations.LoadOrStore(key, new(poolRotation))
	if !loaded {
		// Drop the entry when the database handle is collected. The cleanup
		// argument holds only the weak key, so it cannot keep the handle alive.
		runtime.AddCleanup(r.db, func(k poolRotationKey) { proxyPoolRotations.Delete(k) }, key)
	}
	pool.rotation = cursor.(*poolRotation)
	return pool, nil
}

// NextURL returns the next proxy URL. The pool's Strategy decides how:
// "random" picks uniformly at random, every other value round-robins.
func (p *ProxyPool) NextURL() string {
	if len(p.URLs) == 0 {
		return ""
	}
	if normalizePoolStrategy(p.Strategy) == "random" {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(p.URLs))))
		if err == nil {
			return p.URLs[n.Int64()]
		}
		// fall through to round-robin on the (vanishingly rare) rand error
	}
	idx := p.nextIndex()
	return p.URLs[idx%uint64(len(p.URLs))]
}

// UsableURLs returns the pool's URLs minus the ones the health sweeper
// disabled after repeated probe failures.
func (p *ProxyPool) UsableURLs() []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, len(p.URLs))
	for _, u := range p.URLs {
		if !p.DisabledURLs[u] {
			out = append(out, u)
		}
	}
	return out
}

func (p *ProxyPool) NextProbeURL() string {
	usable := p.UsableURLs()
	if len(usable) == 0 {
		return ""
	}
	idx := p.nextProbeIndex()
	return usable[idx%uint64(len(usable))]
}

// NextUsableURL rotates over UsableURLs with NextURL's strategy semantics. It
// exists beside NextURL instead of changing it: callers that have nothing
// disabled keep the exact old path (and its tests), while rotation never hands
// out a URL the sweeper parked.
func (p *ProxyPool) NextUsableURL() string {
	usable := p.UsableURLs()
	if len(usable) == 0 {
		return ""
	}
	if len(usable) == len(p.URLs) {
		return p.NextURL()
	}
	if normalizePoolStrategy(p.Strategy) == "random" {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(usable))))
		if err == nil {
			return usable[n.Int64()]
		}
		// fall through to round-robin on the (vanishingly rare) rand error
	}
	idx := p.nextIndex()
	return usable[idx%uint64(len(usable))]
}

// ProxyPoolData is the JSON payload stored in the proxyPools.data column for
// deploy-type pools. Field order matches what the Next.js dashboard writes so
// the shared DB stays byte-compatible.
type ProxyPoolData struct {
	Name         string  `json:"name"`
	ProxyURL     string  `json:"proxyUrl"`
	NoProxy      string  `json:"noProxy"`
	Type         string  `json:"type"`
	StrictProxy  bool    `json:"strictProxy"`
	LastTestedAt *string `json:"lastTestedAt"`
	LastError    *string `json:"lastError"`
	// RelaySecret is the shared secret baked into a deployed edge relay. It is
	// last and omitempty so pools written before it existed stay byte
	// identical (the Next.js dashboard shares this column).
	RelaySecret  string   `json:"relaySecret,omitempty"`
	AllowedHosts []string `json:"allowedHosts,omitempty"`
}

// InsertProxyPool inserts a new proxy pool row and returns the pool object in
// the same shape as the dashboard's createProxyPool result. The pool starts
// active unless the caller passes false as the optional argument — the
// dashboard create form sends its Active switch here, while programmatic
// creators (relay deploys) keep the active default.
func (r *Repo) InsertProxyPool(d ProxyPoolData, active ...bool) (map[string]any, error) {
	return r.InsertProxyPoolWithID(randomID(), d, active...)
}

// InsertProxyPoolWithID inserts a new proxy pool row under a caller-supplied
// id. Callers that must find the row again (the proxy harvester keeps one pool
// at a fixed id) use this instead of InsertProxyPool's random id.
func (r *Repo) InsertProxyPoolWithID(id string, d ProxyPoolData, active ...bool) (map[string]any, error) {
	activeVal := true
	if len(active) > 0 {
		activeVal = active[0]
	}
	activeInt := 0
	if activeVal {
		activeInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	dataBytes, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("marshal pool data: %w", err)
	}
	_, err = r.db.ExecContext(context.Background(),
		`INSERT INTO proxyPools (id, isActive, testStatus, data, createdAt, updatedAt) VALUES (?, ?, ?, ?, ?, ?)`,
		id, activeInt, "unknown", string(dataBytes), now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("insert proxy pool: %w", err)
	}
	r.invalidateActivePoolIDs()
	return map[string]any{
		"id":           id,
		"name":         d.Name,
		"proxyUrl":     d.ProxyURL,
		"noProxy":      d.NoProxy,
		"type":         d.Type,
		"strictProxy":  d.StrictProxy,
		"isActive":     activeVal,
		"testStatus":   "unknown",
		"lastTestedAt": nil,
		"lastError":    nil,
		"createdAt":    now,
		"updatedAt":    now,
	}, nil
}

// randomID returns a random hex id (uuid-shaped, like the dashboard's uuidv4).
func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("pool-%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b)
}

// ListProxyPools returns all proxy pools with their data unpacked.
//
// testStatus is nullable in the shared schema and this database is written by
// both dashboards, so a pool row can legitimately carry NULL there. Scanning it
// as a plain string would fail the whole read and blank the tab over one pool
// that has simply never been probed; the missing value reads as "" here. Any
// other scan failure still aborts: that is a broken read, not an absent value.
func (r *Repo) ListProxyPools() ([]map[string]any, error) {
	rows, err := r.db.QueryContext(context.Background(), `SELECT id, isActive, testStatus, data, createdAt, updatedAt FROM proxyPools ORDER BY createdAt DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var list []map[string]any
	for rows.Next() {
		var id, dataStr, createdAt, updatedAt string
		var isActiveInt int
		var testStatus sql.NullString
		if err := rows.Scan(&id, &isActiveInt, &testStatus, &dataStr, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan proxyPools: %w", err)
		}
		var poolData map[string]any
		if err := json.Unmarshal([]byte(dataStr), &poolData); err != nil {
			poolData = make(map[string]any)
		}
		// A `data` column holding the JSON literal `null` unmarshals without
		// error and leaves the map nil, so the fields below would panic. Start
		// from an empty map, exactly as the unmarshal-error path above does.
		if poolData == nil {
			poolData = make(map[string]any)
		}
		poolData["id"] = id
		poolData["isActive"] = (isActiveInt == 1)
		poolData["testStatus"] = testStatus.String
		poolData["createdAt"] = createdAt
		poolData["updatedAt"] = updatedAt
		list = append(list, poolData)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate proxyPools: %w", err)
	}
	if list == nil {
		list = []map[string]any{}
	}
	return list, nil
}

// ActivePoolIDs returns the ids of every active pool that carries a URL, in
// creation order. Proxy rotation picks from this list, so it is cached: the
// list is read on the forwarding hot path and changes only when a pool is
// written. Every mutation below drops the cache, so a stale entry cannot
// outlive a change to the pool table.
//
// The cache is per-Repo rather than package state because the answer belongs
// to one database: two Repos over different handles would otherwise read each
// other's pools.
func (r *Repo) ActivePoolIDs() []string {
	return r.ActivePoolIDsContext(context.Background())
}

// ActivePoolIDsContext is ActivePoolIDs bound to the caller's context so a
// cancelled request stops waiting on the candidate lookup.
func (r *Repo) ActivePoolIDsContext(ctx context.Context) []string {
	if err := ctx.Err(); err != nil {
		return nil
	}
	// A cached-but-nil pointer means invalidated: dereferencing it would panic,
	// so both the empty list and the miss fall through to a fresh read.
	if cached, ok := r.activePoolIDs.Load().(*[]string); ok && cached != nil {
		return *cached
	}
	ids, ok := r.queryActivePoolIDsContext(ctx)
	if !ok {
		// Jangan cache kegagalan: satu error iterasi transient tidak boleh
		// mengunci daftar pool kosong sampai ada invalidasi.
		return ids
	}
	r.activePoolIDs.Store(&ids)
	return ids
}

// queryActivePoolIDsContext reads the candidate list straight from the table. The
// filter runs in SQL and the payload decodes into a typed struct, so a database
// holding many pools does not pay for rows rotation can never pick.
func (r *Repo) queryActivePoolIDsContext(ctx context.Context) ([]string, bool) {
	// A pool whose last probe failed is not a rotation candidate: the dead
	// member must be skipped so the healthy pools take over (a failed pool that
	// is pinned by a connection is still used by that connection and reports
	// its own error).
	rows, err := r.db.QueryContext(ctx, `SELECT id, data FROM proxyPools WHERE isActive = 1 AND COALESCE(testStatus, '') <> 'failed' ORDER BY createdAt`)
	if err != nil && strings.Contains(err.Error(), "no such column") {
		// Legacy table without testStatus: fall back to the active filter only.
		rows, err = r.db.QueryContext(ctx, `SELECT id, data FROM proxyPools WHERE isActive = 1 ORDER BY createdAt`)
	}
	if err != nil {
		return nil, false
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			continue
		}
		var payload struct {
			ProxyURL string                     `json:"proxyUrl"`
			URLs     []string                   `json:"urls"`
			Health   map[string]poolHealthEntry `json:"health"`
		}
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			continue
		}
		if poolPayloadHasUsableURL(payload.ProxyURL, payload.URLs, payload.Health) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false // jangan cache daftar parsial saat iterasi gagal di tengah
	}
	return ids, true
}

// poolHealthEntry is data.health's per-URL record, as far as rotation cares.
type poolHealthEntry struct {
	Disabled bool `json:"disabled"`
}

// poolPayloadHasUsableURL reports whether a pool carries at least one URL the
// health sweeper has not disabled. A pool whose every URL is parked cannot
// serve a request, so rotation must not select it — that would hand a share of
// the traffic to a pool the resolver then refuses.
func poolPayloadHasUsableURL(proxyURL string, urls []string, health map[string]poolHealthEntry) bool {
	// Mirror GetProxyPool's precedence: urls wins, proxyUrl is the legacy
	// single-URL fallback. A stale proxyUrl must not keep an all-disabled
	// pool in rotation.
	if len(urls) == 0 {
		urls = []string{proxyURL}
	}
	for _, u := range urls {
		if u = strings.TrimSpace(u); u != "" && !health[u].Disabled {
			return true
		}
	}
	return false
}

// poolEgressChanged reports whether an update changes the endpoint a relay
// secret would be sent to. Values are compared as JSON so a []any decoded from
// the request matches the []string a caller passes in code.
func poolEgressChanged(existing, updates map[string]any) bool {
	for _, key := range []string{"proxyUrl", "urls", "type"} {
		next, ok := updates[key]
		if !ok {
			continue
		}
		a, _ := json.Marshal(existing[key])
		b, _ := json.Marshal(next)
		if string(a) != string(b) {
			return true
		}
	}
	return false
}

// normalizePoolStrategy canonicalizes a saved strategy value. IsProxyPoolRotation
// accepts mixed case and spaces, so NextURL must read the value the same way or
// a pool rotates but never randomizes.
func normalizePoolStrategy(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// IsProxyPoolRotation reports whether a saved value means "rotate across the
// active pools". Only the two values the provider card offers are accepted: it
// writes exactly `round-robin` and `random`. `sticky` is deliberately not
// accepted — it is a connection-rotation value, and taking it here used to
// serve round-robin, promising an affinity this rotation does not keep.
func IsProxyPoolRotation(s string) bool {
	switch normalizePoolStrategy(s) {
	case "round-robin", "roundrobin", "random":
		return true
	}
	return false
}

// DeleteProxyPool removes a proxy pool by id.
func (r *Repo) DeleteProxyPool(id string) error {
	_, err := r.db.ExecContext(context.Background(), `DELETE FROM proxyPools WHERE id = ?`, id)
	proxyPoolRotations.Delete(newPoolRotationKey(r.db, id))
	r.invalidateActivePoolIDs()
	return err
}

// UpdateProxyPool updates a proxy pool's data, isActive, and testStatus.
//
// The data blob is merged read-modify-write; two concurrent writers (an
// operator PUT racing a health-check write, say) could each read the old blob
// and the later UPDATE would silently drop the other's keys. The package mutex
// serialises the merge inside the process that owns the database.
func (r *Repo) UpdateProxyPool(id string, updates map[string]any) error {
	proxyPoolWriteMu.Lock()
	defer proxyPoolWriteMu.Unlock()

	var dataStr string
	var isActive int
	var testStatus string
	// testStatus is nullable in the shared schema: scan NULL as empty instead
	// of failing the whole update.
	err := r.db.QueryRowContext(context.Background(), `SELECT data, isActive, COALESCE(testStatus, '') FROM proxyPools WHERE id = ?`, id).Scan(&dataStr, &isActive, &testStatus)
	if err != nil {
		return err
	}
	var existing map[string]any
	_ = json.Unmarshal([]byte(dataStr), &existing)
	if existing == nil {
		existing = make(map[string]any)
	}
	// A relay secret belongs to the relay URL it was deployed with. Changing
	// the egress URL (or the relay type) must not carry the old credential to
	// the new endpoint: clear it unless this same update explicitly supplies a
	// replacement. The allowlist is baked into the same deployment, so it is
	// cleared with it.
	if poolEgressChanged(existing, updates) {
		if _, ok := updates["relaySecret"]; !ok {
			delete(existing, "relaySecret")
		}
		if _, ok := updates["allowedHosts"]; !ok {
			delete(existing, "allowedHosts")
		}
	}
	for k, v := range updates {
		if k == "isActive" {
			if b, ok := v.(bool); ok {
				if b {
					isActive = 1
					// An explicit re-enable clears the auto-deactivation marker:
					// the pool is the operator's again, not the probe's.
					delete(existing, "autoDeactivated")
				} else {
					isActive = 0
				}
			}
		} else if k == "autoDeactivated" {
			if b, ok := v.(bool); ok && b {
				existing["autoDeactivated"] = true
			} else {
				delete(existing, "autoDeactivated")
			}
		} else if k == "testStatus" {
			if s, ok := v.(string); ok {
				testStatus = s
			}
		} else if k != "id" && k != "createdAt" && k != "updatedAt" {
			existing[k] = v
		}
	}
	updatedBytes, _ := json.Marshal(existing)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = r.db.ExecContext(context.Background(), `UPDATE proxyPools SET data = ?, isActive = ?, testStatus = ?, updatedAt = ? WHERE id = ?`,
		string(updatedBytes), isActive, testStatus, now, id)
	r.invalidateActivePoolIDs()
	return err
}
