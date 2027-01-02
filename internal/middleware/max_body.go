// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// DefaultMaxBodySize caps request bodies for the JSON APIs (chat, embeddings,
// dashboard CRUD). Media uploads are far larger than any JSON payload, so they
// carry their own ceiling instead — see MediaMaxBodySize (#125).
const DefaultMaxBodySize = 10 * 1024 * 1024 // 10MB

// MediaMaxFileUploadBytes caps one uploaded batch file. It matches the file
// handler's own ceiling so the middleware never rejects an upload the handler
// itself would accept.
const MediaMaxFileUploadBytes = 32 << 20 // 32 MiB

// MediaMaxBodySize caps multipart uploads. Video generation accepts clips of
// 15-50MB and /audio/transcriptions accepts 30-60 minute recordings that can
// exceed 100MB, so the media ceiling is a separate, deliberately larger limit
// rather than a raised global: raising the global would let every JSON endpoint
// buffer 128MB and reintroduce the OOM risk DefaultMaxBodySize exists to stop.
const MediaMaxBodySize = 128 * 1024 * 1024 // 128MB

// BodyLimitRule raises the body limit for a request path suffix.
type BodyLimitRule struct {
	// Suffix matches the end of the request path, so a route registered both
	// bare (/videos/generations) and behind a prefix (/v1/videos/generations,
	// /api/v1/videos/generations) is covered by one rule.
	Suffix string
	// MaxBytes is the ceiling for matching requests. A rule lower than the
	// default is ignored — overrides may only raise, never silently shrink the
	// protection the default provides.
	MaxBytes int64
}

// MediaBodyLimitRules returns the per-path overrides for endpoints that
// legitimately receive large multipart bodies.
func MediaBodyLimitRules() []BodyLimitRule {
	return []BodyLimitRule{
		{Suffix: "/videos/generations", MaxBytes: MediaMaxBodySize},
		{Suffix: "/videos/edits", MaxBytes: MediaMaxBodySize},
		{Suffix: "/videos/extensions", MaxBytes: MediaMaxBodySize},
		{Suffix: "/audio/transcriptions", MaxBytes: MediaMaxBodySize},
		// Image edits is a multipart upload of the image to edit plus its
		// optional mask; providers accept images far past the 10MB JSON default,
		// so without the rule a legitimate edit answered 413.
		{Suffix: "/images/edits", MaxBytes: MediaMaxBodySize},
		// Batch file uploads match the handler's own ceiling; without the
		// rule an upload between the JSON default and that ceiling answered
		// 413 before the handler ever saw it.
		{Suffix: "/files", MaxBytes: MediaMaxFileUploadBytes},
	}
}

// MaxBody returns a middleware that limits request body size.
func MaxBody(maxBytes int64) func(http.Handler) http.Handler {
	return MaxBodyByPath(maxBytes, nil)
}

// MaxBodyByPath applies defaultBytes to every request whose path matches no
// rule, and the rule's ceiling to the ones that do.
//
// It replaces the global limit rather than stacking above it: two MaxBody
// layers would each wrap r.Body, and the smaller one would still cut first —
// which is exactly why the media endpoints could not be given a higher limit
// before (#125). The applied ceiling is recorded on the request context so a
// handler that trips it can name the number instead of guessing.
func MaxBodyByPath(defaultBytes int64, rules []BodyLimitRule) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limit := BodyLimitForPath(r.URL.Path, defaultBytes, rules)
			r = r.WithContext(WithBodyLimit(r.Context(), limit))
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

// CapBody re-applies the request's body ceiling at the handler boundary, for
// handlers that read the body themselves. The route middleware already wraps
// every request, so in production this only re-wraps the same limit; it keeps a
// handler mounted without that middleware (tests, embedded use) from doing an
// unbounded io.ReadAll. The ceiling comes from the request context so a raised
// operator limit is never silently shrunk back to the default.
func CapBody(w http.ResponseWriter, r *http.Request) {
	limit := int64(DefaultMaxBodySize)
	if ctxLimit, ok := BodyLimitFromContext(r.Context()); ok && ctxLimit > 0 {
		limit = ctxLimit
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
}

// BodyLimitForPath resolves the ceiling for a path: the default unless a rule
// suffix matches and asks for more.
func BodyLimitForPath(path string, defaultBytes int64, rules []BodyLimitRule) int64 {
	if len(rules) == 0 {
		return defaultBytes
	}
	trimmed := strings.TrimRight(path, "/")
	for _, rule := range rules {
		if strings.HasSuffix(trimmed, rule.Suffix) && rule.MaxBytes > defaultBytes {
			return rule.MaxBytes
		}
	}
	return defaultBytes
}

// ResolveMaxBodyBytes maps a configured JSON body ceiling to the value the
// gateway applies. A zero or negative value means unset — the operator never
// touched the knob — and resolves to the 10MB default, keeping an unconfigured
// gateway byte-identical to before. A positive value is used verbatim.
func ResolveMaxBodyBytes(configured int64) int64 {
	if configured <= 0 {
		return DefaultMaxBodySize
	}
	return configured
}

// MaxRequestBodyBytesFromEnv reads the operator's global JSON body ceiling from
// the 9ROUTERX_MAX_REQUEST_BODY_BYTES env var (the same env-override convention
// as 9ROUTERX_SEMANTIC_CACHE_MAX_BYTES). Unset or unparseable keeps the 10MB
// default via ResolveMaxBodyBytes, so an unconfigured gateway is unchanged.
func MaxRequestBodyBytesFromEnv() int64 {
	var configured int64
	if v := os.Getenv("9ROUTERX_MAX_REQUEST_BODY_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			configured = n
		}
	}
	return ResolveMaxBodyBytes(configured)
}

type bodyLimitKey struct{}

// WithBodyLimit records the ceiling MaxBodyByPath applied to a request.
func WithBodyLimit(ctx context.Context, limit int64) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, bodyLimitKey{}, limit)
}

// BodyLimitFromContext returns the ceiling applied to this request, or
// (0, false) when no limit middleware ran (unit tests that call a handler
// directly, for instance).
func BodyLimitFromContext(ctx context.Context) (int64, bool) {
	if ctx == nil {
		return 0, false
	}
	limit, ok := ctx.Value(bodyLimitKey{}).(int64)
	return limit, ok
}

// WriteBodyReadError turns a failed r.Body read into a response and reports
// whether it wrote one. A body that tripped http.MaxBytesReader is a 413 naming
// the ceiling; anything else (a corrupt body, a dropped connection) stays a
// 400. Without the split the two were indistinguishable, so a 25MB video upload
// was answered "failed to read request body" — which reads as "your request is
// malformed", not "your file is too large" (#125).
func WriteBodyReadError(w http.ResponseWriter, r *http.Request, err error) {
	if r != nil && r.Body != nil {
		defer func() { _ = r.Body.Close() }()
	}

	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		limit := maxErr.Limit
		if ctxLimit, ok := BodyLimitFromContext(requestContext(r)); ok && ctxLimit > 0 {
			limit = ctxLimit
		}
		handlerutil.WriteJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf(
			"request body too large: this endpoint accepts up to %s", HumanBytes(limit)))
		return
	}

	handlerutil.WriteJSONError(w, http.StatusBadRequest, "failed to read request body")
}

func requestContext(r *http.Request) context.Context {
	if r == nil {
		return nil
	}
	return r.Context()
}

// HumanBytes renders a byte ceiling the way the limit constants are declared,
// so the message says "10MB" rather than "10485760 bytes".
func HumanBytes(n int64) string {
	const (
		mb = 1024 * 1024
		kb = 1024
	)
	switch {
	case n >= mb && n%mb == 0:
		return fmt.Sprintf("%dMB", n/mb)
	case n >= kb && n%kb == 0:
		return fmt.Sprintf("%dKB", n/kb)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}
