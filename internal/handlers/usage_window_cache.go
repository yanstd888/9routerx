// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/translator"
)

// usageWindowCache memoizes the raw-history aggregate for a sub-day usage
// window so a polling dashboard stops re-reading every row in the window.
//
// The dashboard polls /api/usage/stats every five seconds. A `24h` window holds
// ~85k usageHistory rows after a day of traffic, and folding all of them
// measured 372 ms per poll. Pushing the fold into SQL GROUP BY did not help
// (178-207 ms: the temp b-tree SQLite builds for GROUP BY costs as much as the
// Go-side fold, and a covering index bought ~8% while adding +57% to every
// insert). The rows that cross the window boundary on a 5s tick are a rounding
// error, so re-reading the whole window every 5s is almost entirely wasted work.
//
// Instead the aggregate for a window is built once and then advanced from a
// delta: read MAX(timestamp) — a covering-index seek on idx_uh_ts, O(log n) at
// any table size — and fold in only the rows that are new. A sliding window also
// has to drop the rows that aged out of it, so a read advances the aggregate in
// both directions. Measured against the same data, twelve 24h polls drop from
// ~1500 ms of scanning to ~12 ms.
//
// Correctness rests on four properties, each checked rather than assumed:
//
//   - Timestamps are RFC3339 in UTC with a fixed format, so lexicographic order
//     equals chronological order and a (since, until] range neither drops nor
//     repeats a row.
//   - An entry is keyed by the window's shape (see windowShape), and the
//     window's own lower bound is tracked separately, so a cached aggregate can
//     never outlive the window it describes.
//   - Folding runs oldest-first, and unfolding newest-first, which is the exact
//     reverse. Float addition is not associative, and a cost total that drifts in
//     its last digits reads as a billing error.
//   - A watermark that moves backwards means the history was truncated, restored
//     or replaced. That entry is rebuilt rather than advanced.
//
// A cold cache, a rebuilt window, or a rewound watermark costs exactly what the
// handler cost before this cache existed, so the worst case is unchanged.
const (
	// usageCacheTTL bounds how long an untouched entry is served. The dashboard
	// stops polling when the tab is hidden, so without this a window left open
	// through a quiet spell would pin a stale aggregate.
	usageCacheTTL = 5 * time.Minute
	// usageCacheMaxEntries bounds memory. The dashboard has one user-selected
	// window at a time; a bespoke client may cycle through many. Entries are
	// dropped wholesale at the cap rather than evicted one by one — the working
	// set is tiny and a miss is merely the old cost.
	usageCacheMaxEntries = 32
)

// windowShape names a window for the aggregate cache.
//
// It is decided in resolveUsagePeriod rather than reconstructed from the window's
// start afterwards, because that is where the difference is actually known: the
// instant alone does not distinguish "starts at midnight" from "24 hours ago",
// even though the two must be cached differently.
type windowShape struct {
	// anchoredStart is set for a window whose start is fixed, such as `today`
	// or a daily calendar span. Every poll in that period shares the one
	// instant, so the entry is keyed on it and simply advanced.
	anchoredStart string
	// width is the span of a sliding window such as `24h` or `<n>h`. Its start
	// moves on every request, so the entry is keyed on the width instead.
	//
	// Keying on the start here was measured at 347 ms per poll against a 372 ms
	// cold read — the cache missed every time, which is the same as having no
	// cache at all.
	width time.Duration
	// dailyRollup marks a daily calendar span (7d/30d/60d/all). Such an entry
	// also tracks the usageDaily rollup's signature: the aggregate is folded
	// from raw history, but a rollup-only change (a backfill, a correction, a
	// restore) must rebuild the entry rather than leave it standing.
	dailyRollup bool
}

func anchoredShape(start time.Time) windowShape {
	return windowShape{anchoredStart: start.UTC().Format(time.RFC3339)}
}

// dailyShape anchors a daily calendar span and opts the entry into the rollup
// signature check.
func dailyShape(start time.Time) windowShape {
	return windowShape{anchoredStart: start.UTC().Format(time.RFC3339), dailyRollup: true}
}

func slidingShape(width time.Duration) windowShape {
	return windowShape{width: width}
}

// key identifies the entry this window may share with others. Two windows with
// one key hold the same rows. Daily spans get their own namespace so a
// rollup-checking entry is never shared with a sub-day window that would
// silently skip the check.
func (s windowShape) key() string {
	switch {
	case s.anchoredStart != "" && s.dailyRollup:
		return "daily:" + s.anchoredStart
	case s.anchoredStart != "":
		return "anchored:" + s.anchoredStart
	case s.width > 0:
		return "sliding:" + s.width.String()
	default:
		return ""
	}
}

// rawTotals is the numeric part of one bucket. The display fields the response
// carries (provider display name, account name, key name) are applied by the
// handler after folding, because they are derived from connections and nodes
// that change independently of the ledger.
type rawTotals struct {
	requests         int
	errors           int
	promptTokens     int64
	completionTokens int64
	cachedTokens     int64
	cost             float64
	lastUsed         string
}

func (t *rawTotals) add(row db.UsageHistoryRow, promptTok, complTok, cachedTok int64) {
	if row.Status == "canceled" {
		return
	}
	t.requests++
	if row.Status != "ok" && row.Status != "success" && row.Status != "" {
		t.errors++
	}
	t.promptTokens += promptTok
	t.completionTokens += complTok
	t.cachedTokens += cachedTok
	t.cost += row.Cost
	if row.Timestamp > t.lastUsed {
		t.lastUsed = row.Timestamp
	}
}

// rawMeta is the identifying data a bucket needs to be rendered. Without it a
// cache hit could only carry totals, and the response would lose the model,
// provider, account and key labels the dashboard groups by.
type rawMeta struct {
	rawModel     string
	provider     string
	connectionID string
	apiKey       string
	endpoint     string
}

// rawAggregate is the fold of one window's usageHistory rows.
//
// Bucket keys are the composite keys the response builds, so folding the map
// into the response is a straight copy rather than a second round of key
// composition — with one exception, byAccount, whose response key embeds the
// friendly account name. That name is resolved from the connection list, which
// is not part of the ledger, so the cache keys the account bucket by connection
// id and the handler re-keys it while applying names.
type rawAggregate struct {
	byProvider map[string]*rawTotals
	byModel    map[string]*rawTotals
	byAccount  map[string]*rawTotals
	byAPIKey   map[string]*rawTotals
	byEndpoint map[string]*rawTotals

	providerMeta map[string]rawMeta
	modelMeta    map[string]rawMeta
	accountMeta  map[string]rawMeta
	apiKeyMeta   map[string]rawMeta
	endpointMeta map[string]rawMeta
}

func newRawAggregate() *rawAggregate {
	return &rawAggregate{
		byProvider:   map[string]*rawTotals{},
		byModel:      map[string]*rawTotals{},
		byAccount:    map[string]*rawTotals{},
		byAPIKey:     map[string]*rawTotals{},
		byEndpoint:   map[string]*rawTotals{},
		providerMeta: map[string]rawMeta{},
		modelMeta:    map[string]rawMeta{},
		accountMeta:  map[string]rawMeta{},
		apiKeyMeta:   map[string]rawMeta{},
		endpointMeta: map[string]rawMeta{},
	}
}

func bucket(m map[string]*rawTotals, key string) *rawTotals {
	t, ok := m[key]
	if !ok {
		t = &rawTotals{}
		m[key] = t
	}
	return t
}

// accountKey composes the byAccount bucket key from ledger-only fields.
func accountKey(model, provider, connectionID string) string {
	return model + "\x00" + provider + "\x00" + connectionID
}

// apiKeyBucketKey composes the byApiKey bucket key. The empty and "***" stored
// values are the same bucket: every request served without a key.
func apiKeyBucketKey(apiKey string) string {
	if apiKey == "" || apiKey == "***" {
		return "local-no-key"
	}
	return apiKey
}

// foldRow folds one history row into the aggregate.
//
// Rows must arrive in ascending timestamp order. Float addition is not
// associative, so summing in a different order than the uncached handler did
// would drift the cost total in its last digits — a parity break users would
// read as a billing error.
func (a *rawAggregate) foldRow(row db.UsageHistoryRow) {
	promptTok, complTok := translator.ResolveTokensCounts([]byte(row.Tokens), row.PromptTokens, row.CompletionTokens)
	cachedTok := int64(translator.CachedTokensFromJSON([]byte(row.Tokens)))

	if row.Provider != "" {
		key := row.Provider
		bucket(a.byProvider, key).add(row, promptTok, complTok, cachedTok)
		a.providerMeta[key] = rawMeta{provider: row.Provider}
	}

	modelKey := row.Model
	if row.Provider != "" {
		modelKey = row.Model + " (" + row.Provider + ")"
	}
	bucket(a.byModel, modelKey).add(row, promptTok, complTok, cachedTok)
	a.modelMeta[modelKey] = rawMeta{rawModel: row.Model, provider: row.Provider}

	if row.ConnectionID != "" {
		key := accountKey(row.Model, row.Provider, row.ConnectionID)
		bucket(a.byAccount, key).add(row, promptTok, complTok, cachedTok)
		a.accountMeta[key] = rawMeta{
			rawModel:     row.Model,
			provider:     row.Provider,
			connectionID: row.ConnectionID,
		}
	}

	keyKey := apiKeyBucketKey(row.APIKey) + "|" + row.Model + "|" + row.Provider
	bucket(a.byAPIKey, keyKey).add(row, promptTok, complTok, cachedTok)
	a.apiKeyMeta[keyKey] = rawMeta{
		rawModel: row.Model,
		provider: row.Provider,
		apiKey:   apiKeyBucketKey(row.APIKey),
	}

	if row.Endpoint != "" {
		epKey := row.Endpoint + "|" + row.Model + "|" + row.Provider
		bucket(a.byEndpoint, epKey).add(row, promptTok, complTok, cachedTok)
		a.endpointMeta[epKey] = rawMeta{
			endpoint: row.Endpoint,
			rawModel: row.Model,
			provider: row.Provider,
		}
	}
}

// unfoldRow removes one row's contribution, for a row that aged out of a sliding
// window.
//
// Rows arrive newest-first so that the values are subtracted in the reverse of
// the order they were added, which keeps the float sum from drifting further
// than the fold did.
func (a *rawAggregate) unfoldRow(row db.UsageHistoryRow) {
	promptTok, complTok := translator.ResolveTokensCounts([]byte(row.Tokens), row.PromptTokens, row.CompletionTokens)
	cachedTok := int64(translator.CachedTokensFromJSON([]byte(row.Tokens)))

	if row.Provider != "" {
		t := bucket(a.byProvider, row.Provider)
		subtractFrom(t, row, promptTok, complTok, cachedTok)
		if t.requests <= 0 {
			delete(a.byProvider, row.Provider)
			delete(a.providerMeta, row.Provider)
		} else if t.lastUsed == row.Timestamp {
			// The bucket keeps no per-row record, so the true newest timestamp
			// after this removal is not known here. Clearing it is honest —
			// "not recorded" rather than a value that may no longer exist — and
			// the next fold restores it.
			t.lastUsed = ""
		}
	}

	modelKey := row.Model
	if row.Provider != "" {
		modelKey = row.Model + " (" + row.Provider + ")"
	}
	t := bucket(a.byModel, modelKey)
	subtractFrom(t, row, promptTok, complTok, cachedTok)
	if t.requests <= 0 {
		delete(a.byModel, modelKey)
		delete(a.modelMeta, modelKey)
	} else if t.lastUsed == row.Timestamp {
		t.lastUsed = ""
	}

	if row.ConnectionID != "" {
		key := accountKey(row.Model, row.Provider, row.ConnectionID)
		t := bucket(a.byAccount, key)
		subtractFrom(t, row, promptTok, complTok, cachedTok)
		if t.requests <= 0 {
			delete(a.byAccount, key)
			delete(a.accountMeta, key)
		} else if t.lastUsed == row.Timestamp {
			t.lastUsed = ""
		}
	}

	keyKey := apiKeyBucketKey(row.APIKey) + "|" + row.Model + "|" + row.Provider
	t = bucket(a.byAPIKey, keyKey)
	subtractFrom(t, row, promptTok, complTok, cachedTok)
	if t.requests <= 0 {
		delete(a.byAPIKey, keyKey)
		delete(a.apiKeyMeta, keyKey)
	}

	if row.Endpoint != "" {
		epKey := row.Endpoint + "|" + row.Model + "|" + row.Provider
		t = bucket(a.byEndpoint, epKey)
		subtractFrom(t, row, promptTok, complTok, cachedTok)
		if t.requests <= 0 {
			delete(a.byEndpoint, epKey)
			delete(a.endpointMeta, epKey)
		} else if t.lastUsed == row.Timestamp {
			t.lastUsed = ""
		}
	}
}

func subtractFrom(t *rawTotals, row db.UsageHistoryRow, promptTok, complTok, cachedTok int64) {
	if row.Status == "canceled" {
		return
	}
	t.requests--
	if row.Status != "ok" && row.Status != "success" && row.Status != "" {
		t.errors--
	}
	t.promptTokens -= promptTok
	t.completionTokens -= complTok
	t.cachedTokens -= cachedTok
	t.cost -= row.Cost
	// A bucket on the wire with a negative count reads as corruption. The
	// row-id bound in subtractOutOfWindow is what keeps a row that was never
	// folded from being subtracted; this clamp is the last line.
	t.requests = max(t.requests, 0)
	t.errors = max(t.errors, 0)
	t.promptTokens = max(t.promptTokens, 0)
	t.completionTokens = max(t.completionTokens, 0)
	t.cachedTokens = max(t.cachedTokens, 0)
	t.cost = max(t.cost, 0)
}

// subtractOutOfWindow removes the contribution of the rows that aged out of a
// sliding window, so a `24h` window read every five seconds reports the totals
// it would have reported had it been re-folded from scratch.
//
// The rows that left the window are the ones the cache already folded. They
// stay in the table until a ledger prune deletes them; a prune bumps
// db.LedgerPruneEpoch and the cache rebuilds instead of subtracting rows that
// are gone. Until then reading them back and subtracting is exact: the same
// per-row values go down as went up.
func (a *rawAggregate) subtractOutOfWindow(repo *db.Repo, oldCutoff, newCutoff string, foldedThroughID int64) error {
	if newCutoff <= oldCutoff {
		return nil
	}
	rows, err := repo.GetUsageHistoryAgedOut(oldCutoff, newCutoff)
	if err != nil {
		return err
	}
	// GetUsageHistoryBetween returns oldest-first; the subtraction is defined
	// newest-first.
	for i := len(rows) - 1; i >= 0; i-- {
		// Only rows this aggregate folded may be subtracted. A row written in
		// the same second as the watermark can fall inside the aged-out range
		// without ever having been counted; subtracting it would delete a live
		// bucket.
		if rows[i].ID > foldedThroughID {
			continue
		}
		a.unfoldRow(rows[i])
	}
	return nil
}

// rawWindowEntry is one cached window.
type rawWindowEntry struct {
	agg *rawAggregate
	// watermark is the newest timestamp this aggregate has folded in. It is read
	// before the fold, so a row written during the fold is newer than it and is
	// re-read next time rather than skipped.
	watermark string
	// lastID is the largest usageHistory row id folded into agg. The watermark
	// is second-precision, so it cannot tell a row already folded from another
	// row written in the same second; the id can, and it is also the bound the
	// aged-out subtraction trusts.
	lastID int64
	// cutoff is the window's lower bound at the time of the last fold. A sliding
	// window's bound moves forward between polls, and the rows it left behind
	// are subtracted from the aggregate rather than folded again.
	cutoff    string
	fetchedAt time.Time
	// checkRollup is set for daily calendar spans: the entry describes raw
	// history, and a change in the usageDaily rollup must rebuild it.
	checkRollup bool
	// rollupSig is the usageDaily signature (row count, newest date) the entry
	// was last built or checked against. Empty until the first check.
	rollupSig string
	// rdErrors is the requestDetails error count for the window (failures that
	// never wrote a ledger row). It advances by delta exactly like the ledger
	// fold: a COUNT since the cutoff on every poll is a growing scan otherwise.
	rdErrors int
	// rdWatermark is the newest requestDetails timestamp the count has folded.
	rdWatermark string
	// rdCutoff is the window's lower bound in requestDetails' millisecond
	// RFC3339 spelling at the time of the last error fold.
	rdCutoff string
	// pruneEpoch is db.LedgerPruneEpoch when this entry was folded. A prune
	// deletes rows the aggregate counted at the old end, which the watermark
	// cannot see, so a changed epoch forces a rebuild.
	pruneEpoch uint64
}

// rawWindowCache caches one aggregate per window shape.
//
// Entries are mutex-guarded because the dashboard's five-second poll and a
// manual refresh overlap in practice, and two goroutines folding the same delta
// into the same aggregate would double-count it.
type rawWindowCache struct {
	mu      sync.Mutex
	entries map[string]*rawWindowEntry
}

var rawWindows rawWindowCache

// getRawWindow returns an immutable snapshot of the folded aggregate for window
// alongside the window's requestDetails error count, building both on a miss
// and advancing them from a delta otherwise.
//
// The snapshot is a copy, and the caller must treat it as read-only. The cached
// aggregate itself is mutated in place by the next reader, so returning the
// live pointer would let applyRawAggregate walk a map while a concurrent poll
// is folding rows into it — which shows up as a response that reports some of a
// delta and not the rest.
func (c *rawWindowCache) getRawWindow(repo *db.Repo, window usagePeriod) (*rawAggregate, int, error) {
	key := window.shape.key()
	if key == "" {
		return nil, 0, fmt.Errorf("raw window cache: window %q is not a raw-history window", window.shape.key())
	}
	now := time.Now()
	cutoff := window.since.UTC().Format(time.RFC3339)
	// requestDetails stores RFC3339 with milliseconds, so its cutoff spells the
	// same instant in that format: the strings must compare consistently
	// against the stored timestamps.
	rdCutoff := window.since.UTC().Format("2006-01-02T15:04:05.000Z")

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.entries == nil || len(c.entries) >= usageCacheMaxEntries {
		c.entries = make(map[string]*rawWindowEntry, usageCacheMaxEntries)
	}

	entry, ok := c.entries[key]
	if !ok || now.Sub(entry.fetchedAt) > usageCacheTTL {
		return c.rebuild(repo, key, cutoff, rdCutoff, now)
	}

	// A daily span describes raw history, but the usageDaily rollup is written
	// alongside it and can change without a history row (a backfill, a manual
	// correction, a restore of an older database). A signature change means the
	// cached aggregate no longer describes what the ledger says it should, so
	// the entry rebuilds. A failed signature read also rebuilds: the worst case
	// is the pre-cache cost, while serving a stale aggregate under-reads spend.
	if entry.checkRollup {
		count, newest, err := repo.GetUsageDailySignature()
		if err != nil || entry.rollupSig != dailyRollupSignature(count, newest) {
			return c.rebuild(repo, key, cutoff, rdCutoff, now)
		}
	}

	// A ledger prune deletes rows the aggregate folded, and MAX(timestamp)
	// cannot see a delete at the old end. The epoch is the only signal, so a
	// change rebuilds before any delta or subtraction trusts the cached totals.
	if entry.pruneEpoch != db.LedgerPruneEpoch() {
		return c.rebuild(repo, key, cutoff, rdCutoff, now)
	}

	// The change token is read before the watermark, and both before the rows,
	// for the same reason the watermark is read first: a row written after a
	// read sits above it, so the next poll re-reads it instead of skipping it.
	// A row with an id at or below the token was already in the table when the
	// watermark was read after it, so its timestamp is covered by that
	// watermark.
	token, err := repo.GetUsageHistoryChangeToken()
	if err != nil {
		return nil, 0, err
	}
	watermark, err := repo.GetUsageHistoryWatermark()
	if err != nil {
		return nil, 0, err
	}

	switch {
	case watermark == entry.watermark && cutoff == entry.cutoff && token == entry.lastID:
		// Nothing was written and nothing aged out.
		entry.fetchedAt = now
		if err := entry.advanceErrorCount(repo, rdCutoff); err != nil {
			return nil, 0, err
		}
		return snapshotOf(entry.agg), entry.rdErrors, nil
	case watermark < entry.watermark || token < entry.lastID:
		// The newest row moved backwards, which no append-only writer produces.
		// The database was swapped, restored or truncated, so the cached totals
		// may describe rows that no longer exist.
		return c.rebuild(repo, key, cutoff, rdCutoff, now)
	case cutoff < entry.cutoff:
		// The window widened, so the cached aggregate is too narrow to advance.
		return c.rebuild(repo, key, cutoff, rdCutoff, now)
	}

	if cutoff != entry.cutoff {
		if err := entry.agg.subtractOutOfWindow(repo, entry.cutoff, cutoff, entry.lastID); err != nil {
			return nil, 0, err
		}
		entry.cutoff = cutoff
	}

	// The id range, not the timestamp range, is the delta's bound: a second row
	// written in the newest row's second shares the watermark, and an exclusive
	// timestamp bound would drop it while a later subtraction still removed it.
	rows, err := repo.GetUsageHistoryDelta(entry.lastID, token, cutoff, watermark)
	if err != nil {
		return nil, 0, err
	}
	// GetUsageHistoryDelta returns oldest-first, which is the fold order.
	for _, row := range rows {
		entry.agg.foldRow(row)
		if row.ID > entry.lastID {
			entry.lastID = row.ID
		}
	}
	entry.watermark = watermark
	entry.fetchedAt = now

	if err := entry.advanceErrorCount(repo, rdCutoff); err != nil {
		return nil, 0, err
	}
	return snapshotOf(entry.agg), entry.rdErrors, nil
}

// advanceErrorCount moves the cached requestDetails error count forward: rows
// that aged out of a moved cutoff are subtracted, rows written since the last
// watermark are added, and a watermark that moves backwards (a restore or
// truncation) recounts the window. The full recount is the delta read with
// empty bounds: everything up to the watermark at or above the cutoff.
func (e *rawWindowEntry) advanceErrorCount(repo *db.Repo, rdCutoff string) error {
	rdWatermark, err := repo.GetRequestDetailsWatermark()
	if err != nil {
		return err
	}

	recount := func() error {
		n, err := repo.GetRequestDetailsErrorCountDelta("", rdWatermark, rdCutoff)
		if err != nil {
			return err
		}
		e.rdErrors = n
		e.rdWatermark = rdWatermark
		e.rdCutoff = rdCutoff
		return nil
	}

	switch {
	case rdWatermark < e.rdWatermark || rdCutoff < e.rdCutoff:
		// The ring was truncated or the window widened: neither can be undone by
		// subtracting rows we no longer track, so the window is recounted.
		return recount()
	case rdWatermark == e.rdWatermark && rdCutoff == e.rdCutoff:
		// Nothing was written and nothing aged out.
		return nil
	}

	if rdCutoff != e.rdCutoff {
		aged, err := repo.GetRequestDetailsErrorCountAgedOut(e.rdCutoff, rdCutoff)
		if err != nil {
			return err
		}
		e.rdErrors -= aged
		e.rdCutoff = rdCutoff
	}
	if rdWatermark != e.rdWatermark {
		added, err := repo.GetRequestDetailsErrorCountDelta(e.rdWatermark, rdWatermark, rdCutoff)
		if err != nil {
			return err
		}
		e.rdErrors += added
		e.rdWatermark = rdWatermark
	}
	if e.rdErrors < 0 {
		// Subtraction should never undershoot — the aged rows were counted by
		// this entry — but a negative count on the wire reads as corruption, so
		// the window is recounted rather than reported.
		return recount()
	}
	return nil
}

// rebuild folds the whole window from scratch and installs it as the entry.
// The caller must hold c.mu.
func (c *rawWindowCache) rebuild(repo *db.Repo, key, cutoff, rdCutoff string, now time.Time) (*rawAggregate, int, error) {
	agg, err := c.rebuildAgg(repo, key, cutoff, rdCutoff, now)
	if err != nil {
		return nil, 0, err
	}
	return snapshotOf(agg), c.entries[key].rdErrors, nil
}

// dailyRollupSignature composes the fingerprint the cache compares between
// polls: the rollup's row count and its newest date key.
func dailyRollupSignature(count int64, newest string) string {
	return fmt.Sprintf("%d|%s", count, newest)
}

// rebuildAgg folds the whole window and stores it as the live cache entry.
//
// The watermark is read before the rows, deliberately: a row written between
// the two reads is newer than the watermark, so the next delta re-reads it and
// nothing is silently dropped. Reading it afterwards would skip exactly that
// row.
func (c *rawWindowCache) rebuildAgg(repo *db.Repo, key, cutoff, rdCutoff string, now time.Time) (*rawAggregate, error) {
	// Read the prune epoch before the rows, for the same reason as the
	// watermark: a prune after this read leaves the entry on the old epoch, so
	// the next poll rebuilds instead of folding a delta over deleted rows.
	pruneEpoch := db.LedgerPruneEpoch()
	// The token is read before the watermark, and both before the rows: a row
	// written after either read is above it, so the next poll re-reads it
	// rather than skipping it.
	token, err := repo.GetUsageHistoryChangeToken()
	if err != nil {
		return nil, err
	}
	watermark, err := repo.GetUsageHistoryWatermark()
	if err != nil {
		return nil, err
	}
	rows, err := repo.GetUsageHistoryDelta(0, token, cutoff, watermark)
	if err != nil {
		return nil, err
	}

	agg := newRawAggregate()
	// GetUsageHistoryDelta returns oldest-first, which is the fold order.
	lastID := int64(0)
	for _, row := range rows {
		agg.foldRow(row)
		if row.ID > lastID {
			lastID = row.ID
		}
	}

	entry := &rawWindowEntry{agg: agg, watermark: watermark, lastID: lastID, cutoff: cutoff, fetchedAt: now, rdCutoff: rdCutoff, pruneEpoch: pruneEpoch}
	if watermark != "" && watermark <= cutoff {
		// Nothing in this window has been written yet. An empty watermark would
		// let the first delta re-read from the window start, which is correct but
		// wasteful; the cutoff is the honest answer.
		entry.watermark = cutoff
	}
	// A daily span opts into the rollup signature check; store the signature the
	// rebuild saw so the next hit compares against it.
	if strings.HasPrefix(key, "daily:") {
		entry.checkRollup = true
		if count, newest, err := repo.GetUsageDailySignature(); err == nil {
			entry.rollupSig = dailyRollupSignature(count, newest)
		}
	}
	// The error count is built alongside the ledger fold: the requestDetails
	// failures at or above the cutoff, up to the watermark this build read.
	rdWatermark, err := repo.GetRequestDetailsWatermark()
	if err != nil {
		return nil, err
	}
	n, err := repo.GetRequestDetailsErrorCountDelta("", rdWatermark, rdCutoff)
	if err != nil {
		return nil, err
	}
	entry.rdErrors = n
	entry.rdWatermark = rdWatermark
	c.entries[key] = entry
	return agg, nil
}

// snapshotOf copies an aggregate so a caller can read it while the next request
// mutates the cached one.
//
// The copy is a handful of buckets — one per provider, model, account and key in
// the window — so it costs nothing next to the fold it protects. Sharing the
// live aggregate instead would mean a response is built from a map that a
// concurrent poll is writing into, which surfaces as a total that counts part
// of a delta and not the rest.
func snapshotOf(a *rawAggregate) *rawAggregate {
	if a == nil {
		return nil
	}
	clone := &rawAggregate{
		byProvider:   copyBuckets(a.byProvider),
		byModel:      copyBuckets(a.byModel),
		byAccount:    copyBuckets(a.byAccount),
		byAPIKey:     copyBuckets(a.byAPIKey),
		byEndpoint:   copyBuckets(a.byEndpoint),
		providerMeta: maps.Clone(a.providerMeta),
		modelMeta:    maps.Clone(a.modelMeta),
		accountMeta:  maps.Clone(a.accountMeta),
		apiKeyMeta:   maps.Clone(a.apiKeyMeta),
		endpointMeta: maps.Clone(a.endpointMeta),
	}
	return clone
}

func copyBuckets(m map[string]*rawTotals) map[string]*rawTotals {
	out := make(map[string]*rawTotals, len(m))
	for k, v := range m {
		copied := *v
		out[k] = &copied
	}
	return out
}

// resetUsageWindowCache drops every cached window. Tests use it to observe a
// cold cache; production never calls it.
func resetUsageWindowCache() {
	rawWindows.mu.Lock()
	rawWindows.entries = nil
	rawWindows.mu.Unlock()
}

// displayProviderName resolves a stored provider id to its configured display
// name, falling back to the id when the node has no name of its own.
func displayProviderName(providerID string, nodeNameMap map[string]string) string {
	if dn, ok := nodeNameMap[providerID]; ok && dn != "" {
		return dn
	}
	return providerID
}

// friendlyAccountName resolves a connection id to the name the account
// breakdown displays, falling back to a truncated id for a connection that has
// been deleted.
func friendlyAccountName(connectionID string, connMap map[string]string) string {
	if name := connMap[connectionID]; name != "" {
		return name
	}
	if len(connectionID) > 8 {
		return "Account " + connectionID[:8] + "..."
	}
	return "Account " + connectionID
}

// apiKeyDisplayName resolves the label an API key is shown under. keyNames
// indexes both the stored key and its mask, because the shared database holds
// rows written by both this build and the Next.js dashboard.
func apiKeyDisplayName(storedKey string, keyNames map[string]string) string {
	trimmed := strings.TrimSpace(storedKey)
	switch {
	case keyNames[trimmed] != "":
		return keyNames[trimmed]
	case keyNames[storedKey] != "":
		return keyNames[storedKey]
	case trimmed == "local-no-key" || trimmed == "" || trimmed == "***":
		return "Local (No Key)"
	default:
		if masked := maskAPIKeyForStats(trimmed); masked != "" {
			return masked
		}
		return "Local (No Key)"
	}
}

// applyRawAggregate copies a cached fold onto the response, applying the
// display names that depend on connections and nodes rather than on the ledger.
// applyRawAggregate folds a cached window aggregate into the response.
//
// Only the breakdowns the caller asked for are materialised (see
// usageStatsViews). byProvider is always folded because the handler sums its
// totals from it; the other four are skipped when ?views= left them out, which
// is what keeps the five-second poll from serialising 411-model maps nobody is
// looking at.
func applyRawAggregate(resp *UsageStatsResponse, agg *rawAggregate, nodeNameMap, connMap, keyNames map[string]string, views usageStatsViews) {
	for key, t := range agg.byProvider {
		p := resp.ByProvider[key]
		p.Requests = t.requests
		p.Errors = t.errors
		p.PromptTokens = t.promptTokens
		p.CompletionTokens = t.completionTokens
		p.CachedTokens = t.cachedTokens
		p.Cost = t.cost
		p.LastUsed = t.lastUsed
		resp.ByProvider[key] = p
	}

	if views.model {
		for key, t := range agg.byModel {
			meta := agg.modelMeta[key]
			m := resp.ByModel[key]
			m.RawModel = meta.rawModel
			m.Provider = displayProviderName(meta.provider, nodeNameMap)
			m.Requests = t.requests
			m.PromptTokens = t.promptTokens
			m.CompletionTokens = t.completionTokens
			m.CachedTokens = t.cachedTokens
			m.Cost = t.cost
			m.LastUsed = t.lastUsed
			resp.ByModel[key] = m
		}

	}

	if views.account {
		for key, t := range agg.byAccount {
			meta := agg.accountMeta[key]
			accName := friendlyAccountName(meta.connectionID, connMap)
			accKey := meta.rawModel + " (" + meta.provider + " - " + accName + ")"
			a := resp.ByAccount[accKey]
			a.RawModel = meta.rawModel
			a.Provider = displayProviderName(meta.provider, nodeNameMap)
			a.ConnectionID = meta.connectionID
			a.AccountName = accName
			a.Requests = t.requests
			a.PromptTokens = t.promptTokens
			a.CompletionTokens = t.completionTokens
			a.CachedTokens = t.cachedTokens
			a.Cost = t.cost
			a.LastUsed = t.lastUsed
			resp.ByAccount[accKey] = a
		}

	}

	if views.apiKey {
		for key, t := range agg.byAPIKey {
			meta := agg.apiKeyMeta[key]
			k := resp.ByApiKey[key]
			k.RawModel = meta.rawModel
			k.Provider = displayProviderName(meta.provider, nodeNameMap)
			masked := maskAPIKeyForStats(meta.apiKey)
			if masked == "" {
				masked = "local-no-key"
			}
			k.ApiKeyMasked = masked
			k.ApiKeyKey = masked
			k.KeyName = apiKeyDisplayName(meta.apiKey, keyNames)
			k.Requests = t.requests
			k.PromptTokens = t.promptTokens
			k.CompletionTokens = t.completionTokens
			k.CachedTokens = t.cachedTokens
			k.Cost = t.cost
			k.LastUsed = t.lastUsed
			resp.ByApiKey[key] = k
		}

	}

	if views.endpoint {
		for key, t := range agg.byEndpoint {
			meta := agg.endpointMeta[key]
			e := resp.ByEndpoint[key]
			e.Endpoint = meta.endpoint
			e.RawModel = meta.rawModel
			e.Provider = displayProviderName(meta.provider, nodeNameMap)
			e.Requests = t.requests
			e.PromptTokens = t.promptTokens
			e.CompletionTokens = t.completionTokens
			e.CachedTokens = t.cachedTokens
			e.Cost = t.cost
			e.LastUsed = t.lastUsed
			resp.ByEndpoint[key] = e
		}
	}
}

// cacheHitTotalsEntry is one cached cache-hit read: the JSON-extracting CTE
// over the window's rows, gated on the ledger watermark.
type cacheHitTotalsEntry struct {
	hit       int64
	total     int64
	token     int64
	fetchedAt time.Time
}

// cacheHitTotalsCache caches one read per since string. The dashboard's
// ledger read fixed its 7-day window per request and the CTE json_extract-extracts
// four fields from every row in it; a watermark seek per read folds in only
// ledger changes.
type cacheHitTotalsCache struct {
	mu      sync.Mutex
	entries map[string]*cacheHitTotalsEntry
}

var cacheHitTotals cacheHitTotalsCache

// cacheHitTotalsMaxEntries bounds the read cache. Its key is the exact since
// string, which moves with the request, so an unbounded map would keep one
// entry per poll for the process lifetime.
const cacheHitTotalsMaxEntries = 32

// resetCacheHitTotalsCache drops the cached reads. Tests use it to observe a
// cold cache; production never calls it.
func resetCacheHitTotalsCache() {
	cacheHitTotals.mu.Lock()
	cacheHitTotals.entries = nil
	cacheHitTotals.mu.Unlock()
}

// pruneCacheHitTotalsLocked drops entries past the TTL and, while the map is at
// the cap, the least recently served one. Caller holds the lock.
func pruneCacheHitTotalsLocked(now time.Time) {
	for key, entry := range cacheHitTotals.entries {
		if now.Sub(entry.fetchedAt) > usageCacheTTL {
			delete(cacheHitTotals.entries, key)
		}
	}
	for len(cacheHitTotals.entries) >= cacheHitTotalsMaxEntries {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range cacheHitTotals.entries {
			if oldestKey == "" || entry.fetchedAt.Before(oldest) {
				oldestKey, oldest = key, entry.fetchedAt
			}
		}
		if oldestKey == "" {
			return
		}
		delete(cacheHitTotals.entries, oldestKey)
	}
}

// cachedUsageCacheHitTotals serves the cache-hit totals for since from the
// cache, recounting when the ledger change token moved. The token is captured
// before the query and stored with the result, so an insert that lands while
// the query runs does not make the stale totals look current. A token read that
// itself fails falls through to the uncached read rather than blocking it.
func cachedUsageCacheHitTotals(repo *db.Repo, since string) (int64, int64, error) {
	cacheHitTotals.mu.Lock()
	defer cacheHitTotals.mu.Unlock()

	now := time.Now()
	pruneCacheHitTotalsLocked(now)
	token, tokenErr := repo.GetUsageHistoryChangeToken()
	if entry, ok := cacheHitTotals.entries[since]; ok && now.Sub(entry.fetchedAt) <= usageCacheTTL {
		if tokenErr == nil && token == entry.token {
			entry.fetchedAt = time.Now()
			return entry.hit, entry.total, nil
		}
	}

	hit, total, err := repo.GetUsageCacheHitTotalsSince(since)
	if err != nil {
		return 0, 0, err
	}
	if tokenErr == nil {
		if cacheHitTotals.entries == nil {
			cacheHitTotals.entries = make(map[string]*cacheHitTotalsEntry)
		}
		cacheHitTotals.entries[since] = &cacheHitTotalsEntry{hit: hit, total: total, token: token, fetchedAt: time.Now()}
	}
	return hit, total, nil
}

// recentHistoryEntry is one cached recent-request fallback list. The live SSE
// stream merges recent requests into the same panel; the five-second (or
// fifteen-second, on long ranges) stats poll refreshes the fallback list, and
// re-reading 60 ledger rows on every poll is the residual cost once the window
// aggregate is cached. A short TTL keeps the fallback within a couple of
// seconds of the ledger while removing that read from the poll.
type recentHistoryEntry struct {
	rows      []db.UsageHistoryRow
	fetchedAt time.Time
}

var recentHistoryCache = struct {
	mu    sync.Mutex
	entry *recentHistoryEntry
}{}

// recentHistoryTTL is deliberately shorter than a poll: a missed live event
// is repaired by the next SSE frame or by the next poll, never held for a
// full cache TTL.
const recentHistoryTTL = 2 * time.Second

// resetRecentHistoryCache drops the cached fallback list. Tests use it to
// observe a cold cache; production never calls it.
func resetRecentHistoryCache() {
	recentHistoryCache.mu.Lock()
	recentHistoryCache.entry = nil
	recentHistoryCache.mu.Unlock()
}

// cachedRecentHistory serves the recent-request fallback list from a short-TTL
// cache, reading through when it expires.
func cachedRecentHistory(repo *db.Repo) ([]db.UsageHistoryRow, error) {
	recentHistoryCache.mu.Lock()
	if entry := recentHistoryCache.entry; entry != nil && time.Since(entry.fetchedAt) <= recentHistoryTTL {
		rows := entry.rows
		recentHistoryCache.mu.Unlock()
		return rows, nil
	}
	recentHistoryCache.mu.Unlock()

	rows, err := repo.GetRecentUsageHistory(60)
	if err != nil {
		return nil, err
	}
	recentHistoryCache.mu.Lock()
	recentHistoryCache.entry = &recentHistoryEntry{rows: rows, fetchedAt: time.Now()}
	recentHistoryCache.mu.Unlock()
	return rows, nil
}
