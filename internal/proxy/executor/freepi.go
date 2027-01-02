// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"
)

// FreePI's CLI requires a minimum client version on every request. The header
// is not optional: an older value answers 426 upgrade_required with the new
// minimum in the body, which the executor lifts into subsequent requests.
const freepiDefaultVersion = "0.6.28"

var freepiVersionPattern = regexp.MustCompile(`below the required minimum \(([0-9]+\.[0-9]+\.[0-9]+)\)`)

// ParseFreepiRequiredVersion extracts the minimum version from a 426 body.
func ParseFreepiRequiredVersion(body []byte) string {
	m := freepiVersionPattern.FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	return string(m[1])
}

// clampFreepiMaxTokens raises a too-small output budget to the floor. FreePI's
// Particle model writes reasoning before content; a 30-60 token budget ends
// with finish_reason=length and an empty message in ~23% of live requests.
// Returns the body, which field changed ("" when none), and whether it changed.
func clampFreepiMaxTokens(body []byte, min, cap int) ([]byte, string, bool) {
	if min <= 0 || len(body) == 0 {
		return body, "", false
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil || doc == nil {
		return body, "", false
	}
	key := ""
	if v, ok := doc["max_tokens"].(float64); ok {
		key = "max_tokens"
		if v >= float64(min) {
			return body, "", false
		}
	} else if v, ok := doc["max_completion_tokens"].(float64); ok {
		key = "max_completion_tokens"
		if v >= float64(min) {
			return body, "", false
		}
	} else {
		return body, "", false
	}
	newVal := min
	if newVal > cap {
		newVal = cap
	}
	doc[key] = newVal
	out, err := json.Marshal(doc)
	if err != nil {
		return body, "", false
	}
	return out, key, true
}

func freepiMinMaxTokens() int {
	v := os.Getenv("FREEPI_MIN_MAX_TOKENS")
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 256
	}
	if n > 4096 {
		return 4096
	}
	return n
}

func freepiQueueWait() time.Duration {
	v := os.Getenv("FREEPI_QUEUE_MAX_WAIT_MS")
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 120 * time.Second
	}
	return time.Duration(n) * time.Millisecond
}

var (
	freepiVersionMu  sync.RWMutex
	freepiVersion    = freepiDefaultVersion
	freepiQueues     = newFreepiTokenQueue(freepiQueueWait())
	freepiAffinities = newFreepiAffinity(24*time.Hour, time.Now)
	freepiSweepMu    sync.Mutex
	freepiLastSweep  time.Time
)

// housekeepFreepiState bounds the per-token maps: idle conversations and
// tokens are dropped on a five-minute cadence so a long-lived process cannot
// pin memory for accounts that never return.
func housekeepFreepiState() {
	freepiSweepMu.Lock()
	defer freepiSweepMu.Unlock()
	if time.Since(freepiLastSweep) < 5*time.Minute {
		return
	}
	freepiLastSweep = time.Now()
	live := make(map[string]bool)
	freepiAffinities.sweep()
	// The queue sweep needs the set of live token keys; every slot currently
	// held is live, and callers release on every path, so a slot with no live
	// conversation pin is safe to drop only when idle. Conservative choice:
	// pass an empty live set to the bounded sweep, which drops slots whose
	// token has not been seen in this interval (mirrors upstream sweepFreePiState).
	freepiQueues.sweep(live)
}

func init() {
	if v := strings.TrimSpace(os.Getenv("FREEPI_CLI_VERSION")); v != "" {
		if parseFreepiVersionParts(v) {
			freepiVersion = v
		}
	}
}

func parseFreepiVersionParts(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	return true
}

func currentFreepiVersion() string {
	freepiVersionMu.RLock()
	defer freepiVersionMu.RUnlock()
	return freepiVersion
}

// liftFreepiVersion raises the mutable version when upstream asks for a newer
// client. A 426 must not disable the pool until the next deploy.
func liftFreepiVersion(required string) {
	if required == "" || !parseFreepiVersionParts(required) {
		return
	}
	freepiVersionMu.Lock()
	defer freepiVersionMu.Unlock()
	if compareFreepiVersions(required, freepiVersion) > 0 {
		freepiVersion = required
	}
}

func compareFreepiVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			if na > nb {
				return 1
			}
			return -1
		}
	}
	return 0
}

// ForwardFreepi is the FreePI executor. It enforces the per-token single-
// concurrency slot, raises a too-small output budget, and installs the required
// x-client-version header before delegating to the shared OpenAI forwarder.
func ForwardFreepi(w http.ResponseWriter, req *Request) error {
	housekeepFreepiState()
	if req == nil || req.Config == nil {
		return fmt.Errorf("freepi: missing request config")
	}
	// Key the queue on a hash of the credential, never the raw token: a FreePI
	// token is ~477 bytes and must not sit in a map key in a heap snapshot.
	tokenKey := freepiTokenFingerprint(req.APIKey)
	if req.SessionID != "" {
		tokenKey = freepiAffinities.Pin(req.SessionID, tokenKey)
	}
	unlock, err := freepiQueues.Acquire(req.Ctx, tokenKey)
	if err != nil {
		return err
	}
	defer unlock()

	body, _, _ := clampFreepiMaxTokens(req.Body, freepiMinMaxTokens(), 4096)
	cfg := *req.Config
	if cfg.StaticHeaders == nil {
		cfg.StaticHeaders = make(map[string]string)
	}
	cfg.StaticHeaders["x-client-version"] = currentFreepiVersion()
	req.Config = &cfg
	req.Body = body

	// A 426 with a higher minimum is retried once on the lifted version. The
	// retry is bounded by a capture writer so the first response is not sent
	// to the client before we know whether it needs replacing.
	capture := &freepiHeaderProbe{ResponseWriter: w, buffering: true}
	if err := ForwardOpenAI(capture, req); err != nil {
		return err
	}
	if capture.status == http.StatusUpgradeRequired && !capture.released {
		required := ParseFreepiRequiredVersion(capture.body)
		if required != "" && compareFreepiVersions(required, currentFreepiVersion()) > 0 {
			liftFreepiVersion(required)
			cfg.StaticHeaders["x-client-version"] = currentFreepiVersion()
			req.Config = &cfg
			retry := &freepiHeaderProbe{ResponseWriter: w, buffering: true}
			if err := ForwardOpenAI(retry, req); err != nil {
				return err
			}
			retry.flush()
			return nil
		}
	}
	capture.flush()
	return nil
}

// freepiTokenFingerprint is a short, non-reversible key for queue maps.
func freepiTokenFingerprint(token string) string {
	sum := freepiHash([]byte(token))
	return strconv.FormatUint(uint64(sum), 16)
}

// freepiMaxProbeBody bounds the 426 body the probe buffers. The version lift
// only needs the small JSON error document; a larger body is streamed through
// instead of being held.
const freepiMaxProbeBody = 64 << 10

// freepiHeaderProbe buffers a non-streaming response just long enough to
// inspect a 426 body. Everything else is written through unchanged.
type freepiHeaderProbe struct {
	http.ResponseWriter
	status    int
	header    http.Header
	body      []byte
	decided   bool
	buffering bool
	flushed   bool
	// released is set once the body outgrew the buffer and was passed through:
	// the response can no longer be replaced by a version-lift retry.
	released bool
}

func (p *freepiHeaderProbe) WriteHeader(status int) {
	if p.decided {
		p.ResponseWriter.WriteHeader(status)
		return
	}
	p.decided = true
	p.status = status
	if status == http.StatusUpgradeRequired {
		// Only a 426 is buffered: it is a small JSON document and the version
		// lift needs its body. Every other status (including streams) is
		// written straight through without buffering or delaying a byte.
		p.header = p.ResponseWriter.Header().Clone()
		return
	}
	p.buffering = false
	p.ResponseWriter.WriteHeader(status)
}
func (p *freepiHeaderProbe) Write(b []byte) (int, error) {
	if !p.decided {
		p.WriteHeader(http.StatusOK)
	}
	if p.buffering {
		if len(p.body)+len(b) <= freepiMaxProbeBody {
			p.body = append(p.body, b...)
			return len(b), nil
		}
		// The body outgrew what the version lift needs: write what was held and
		// stream the rest, so the upstream cannot grow the buffer any further.
		p.release()
	}
	return p.ResponseWriter.Write(b)
}

// Flush keeps the streaming contract intact through the probe: a buffered 426
// must not reach the client early, and once buffering ends every flush goes
// straight to the underlying writer.
func (p *freepiHeaderProbe) Flush() {
	if p.buffering {
		return
	}
	if f, ok := p.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// release gives up on replacing the response: the buffered prefix is written
// out and everything after it is passed through.
func (p *freepiHeaderProbe) release() {
	p.buffering = false
	p.released = true
	p.flushed = true
	if p.status == 0 {
		p.status = http.StatusOK
	}
	for k, vals := range p.header {
		for _, v := range vals {
			p.ResponseWriter.Header().Add(k, v)
		}
	}
	p.ResponseWriter.WriteHeader(p.status)
	if len(p.body) > 0 {
		_, _ = p.ResponseWriter.Write(p.body)
	}
	p.body = nil
}

func (p *freepiHeaderProbe) flush() {
	if p.flushed || !p.buffering {
		return
	}
	p.release()
}

// freepiHash is a small FNV-1a; used only to key in-memory queue slots.
func freepiHash(b []byte) uint32 {
	const prime = 16777619
	h := uint32(2166136261)
	for _, c := range b {
		h ^= uint32(c)
		h *= prime
	}
	return h
}

// ensure context import is used by the queue acquire signature in tests.
var _ = context.Background
