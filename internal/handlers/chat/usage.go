// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"database/sql"
	"github.com/yanstd888/9routerx/internal/constants"
	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/detection"
	"github.com/yanstd888/9routerx/internal/fairshare"
	"github.com/yanstd888/9routerx/internal/handlers/shared"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
	"github.com/yanstd888/9routerx/internal/observ"
	"github.com/yanstd888/9routerx/internal/pricing"
	"github.com/yanstd888/9routerx/internal/translator"
	"github.com/yanstd888/9routerx/internal/usagetracker"
)

// requestDetailSeq disambiguates ids minted within one millisecond.
var requestDetailSeq atomic.Uint64

// requestDetailID names one requestDetails row. The millisecond timestamp and
// model repeat under concurrent traffic, and InsertRequestDetail is INSERT OR
// IGNORE against id TEXT PRIMARY KEY, so a collision would silently drop the
// later audit row; the monotonic suffix keeps every request distinct.
func requestDetailID(model string, now time.Time) string {
	return fmt.Sprintf("%d-%s-%d", now.UnixMilli(), model, requestDetailSeq.Add(1))
}

// requestDetailPolicy decides whether a request-detail row is recorded and,
// when it is, whether its payload skips the capture-time truncation limits.
// DisablePayloadTruncation defaults false; an unreadable or missing settings
// row keeps logging on with truncation on.
func requestDetailPolicy(repo *db.Repo, isError bool) (logDetail, fullPayload bool) {
	if repo == nil {
		return true, false
	}
	settings, err := repo.GetSettings()
	if err != nil || settings == nil {
		return true, false
	}
	fullPayload = settings.DisablePayloadTruncation
	if settings.ObservabilityMode == "off" {
		return false, fullPayload
	}
	if settings.ObservabilityMode == "errors_only" && !isError {
		return false, fullPayload
	}
	return true, fullPayload
}

var dailyUsageMu sync.Mutex

const maxPersistedErrorLen = 512

// LogFailure persists a bounded, credential-free diagnostic for a failed or
// aborted request, and (F-17) a usageHistory row with status "error" when the
// attempt had already consumed upstream tokens — cost 0 and no client
// attribution, so the operator sees the cost while the client is not charged.
//
// ctx is the request context, and it is not optional: the abort verdict is
// taken from it, so a call site that passes a nil context records a client
// abort as an ordinary 502 while the response says 499. The same context and
// the same classifier decide both, so the row and the response agree.
func (h *ChatHandler) LogFailure(
	ctx context.Context,
	info *UsageLogInfo,
	usage *translator.OpenAIUsage,
	err error,
	latencyMs int64,
	requestBody []byte,
	metrics *streamMetrics,
) {
	if info == nil || h.Repo == nil || err == nil {
		return
	}
	if usage == nil {
		usage = &translator.OpenAIUsage{}
	}
	now := time.Now().UTC()
	reqID := requestDetailID(info.Model, now)
	logDetail, fullPayload := requestDetailPolicy(h.Repo, true)
	// F-17: an attempt that failed after the upstream had already generated
	// tokens is still a generation the operator paid for. Record it as an
	// error-status ledger row (tokens kept, cost 0, no client attribution) so
	// it is visible in usage history without charging the client's budget —
	// the client pays for the attempt that answered.
	if usage.PromptTokens+usage.CompletionTokens+usage.ReasoningTokens() > 0 {
		failRepo := h.Repo
		failProvider, failModel := info.Provider, info.Model
		failConn, failKey, failEndpoint := info.ConnectionID, maskAPIKey(info.APIKey), info.Endpoint
		failPrompt := usage.PromptTokens
		failReasoning := usage.ReasoningTokens()
		// Same contract as the success ledger: the column is
		// reasoning-inclusive for aggregate readers, the JSON keeps the
		// pricing split.
		failCompletion := usage.CompletionTokens + failReasoning
		failTotal := failPrompt + failCompletion
		failTokensJSON := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"cached_tokens":%d,"cache_creation_input_tokens":%d,"reasoning_tokens":%d}`,
			failPrompt, usage.CompletionTokens, failTotal, usage.GetCachedTokens(), usage.CacheCreationInputTokens, failReasoning)
		enqueueCriticalUsageWrite(func() {
			if err := failRepo.InsertUsageHistory(failProvider, failModel, failConn, failKey, failEndpoint,
				failPrompt, failCompletion, 0, "error", failTotal, "{}", failTokensJSON, "", "", ""); err != nil {
				log.Error("usage", "insert failed-attempt usage row failed", "error", err)
			}
		})
	}
	tokens := map[string]int{
		"prompt_tokens":               usage.PromptTokens,
		"completion_tokens":           usage.CompletionTokens,
		"cached_tokens":               usage.GetCachedTokens(),
		"cache_creation_input_tokens": usage.CacheCreationInputTokens,
	}
	if info.SavedTokens > 0 {
		tokens["original_input_tokens"] = info.OriginalInputTokens
		tokens["compressed_input_tokens"] = info.OriginalInputTokens - info.SavedTokens
		tokens["saved_tokens"] = info.SavedTokens
		tokens["saved_percent"] = info.SavedPercent
	}
	statusCode := http.StatusBadGateway
	var upstreamErr *upstreamError
	if errors.As(err, &upstreamErr) && upstreamErr.StatusCode > 0 {
		statusCode = upstreamErr.StatusCode
	}
	if isClientCanceled(ctx, err) {
		statusCode = StatusClientClosedRequest
	}
	message := extractErrorText([]byte(err.Error()))
	if message == "" {
		var upstreamErr *upstreamError
		if errors.As(err, &upstreamErr) {
			message = extractErrorText(upstreamErr.Body)
		}
	}
	if message == "" {
		message = "request failed"
	}
	message = sanitizeDetailError(message)
	var responseContent string
	if metrics != nil {
		responseContent = boundResponseContent(metrics.ResponseBuf.String(), fullPayload)
	}
	startedAt := info.StartedAt
	if startedAt.IsZero() {
		startedAt = now.Add(-time.Duration(latencyMs) * time.Millisecond)
	}

	status := "error"
	if isClientCanceled(ctx, err) || statusCode == StatusClientClosedRequest {
		status = "canceled"
	}

	var openaiReq translator.OpenAIRequest
	_ = json.Unmarshal(requestBody, &openaiReq)
	tools := detection.ExtractToolCallsFromOpenAIMessages(openaiReq.Messages)
	findings := detection.DetectLoops(tools, message)
	var loopWarning string

	failurePayload := map[string]any{
		"id":             reqID,
		"provider":       info.Provider,
		"model":          info.Model,
		"requestedModel": info.RequestedModel,
		"connectionId":   info.ConnectionID,
		"connName":       info.ConnName,
		"connEmail":      info.ConnEmail,
		"account":        info.AccountLabel(),
		"apiKey":         maskAPIKey(info.APIKey),
		"combo":          info.ComboName,
		"protocol":       info.Protocol,
		"cacheSource":    info.CacheSource,
		"status":         status,
		"timestamp":      now.Format("2006-01-02T15:04:05.000Z"),
		"startedAt":      startedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
		"endedAt":        now.Format("2006-01-02T15:04:05.000Z"),
		"latency": map[string]int64{
			"ttft":  metricsTTFT(metrics),
			"total": latencyMs,
		},
		"tokens":   tokens,
		"request":  map[string]any{"messages": extractMessagesForLogging(openaiReq.Messages, fullPayload)},
		"response": map[string]any{"error": message, "status": statusCode, "content": responseContent},
	}
	if len(findings) > 0 {
		failurePayload["anomalies"] = findings
		loopWarning = findings[0].Message
	}

	if rec := FallbackAttemptRecorderFrom(ctx); rec != nil {
		if attempts := rec.Snapshot(); len(attempts) > 0 {
			failurePayload["attempts"] = attempts
		}
	}
	reqData, marshalErr := json.Marshal(failurePayload)
	if marshalErr != nil {
		return
	}

	isProxyBlocked := upstreamErr != nil && strings.Contains(string(upstreamErr.Body), `"proxy_error"`)

	failureRepo := h.Repo
	failureID, failureProvider := reqID, info.Provider
	failureModel, failureConn := info.Model, info.ConnectionID
	failureData := RedactRequestDetail(string(reqData), redactionPresetFromEnv(os.Getenv("9ROUTERX_REQUEST_REDACTION")))
	failureAPIKey, failureEndpoint := info.APIKey, info.Endpoint
	// A failed request still counts as a request against the caller's
	// per-interval cap (port(serenhope): upstream increments usedRequests once
	// per logged usage row, failures included), while cost is never bumped —
	// a failed request prices nothing.
	failureCallerID := ""
	if caller := middleware.AuthenticatedApiKeyFromContext(ctx); caller != nil {
		failureCallerID = caller.ID
	}

	enqueueUsageWrite(func() {
		if logDetail {
			if insertErr := failureRepo.InsertRequestDetail(
				failureID,
				failureProvider,
				failureModel,
				failureConn,
				"error",
				failureData,
			); insertErr != nil {
				log.Error("usage", "insert failed request detail failed", "error", insertErr)
			}
		}
		if !isProxyBlocked {
			h.upsertDailyUsageError(failureProvider, failureModel, failureEndpoint, failureConn, failureAPIKey, status)
		}
	})
	// The request cap reads usedRequests, so this bump is enforcement state and
	// must not be dropped with the analytics job above.
	if failureCallerID != "" {
		enqueueCriticalUsageWrite(func() {
			if err := failureRepo.BumpApiKeyRequests(failureCallerID, time.Now()); err != nil {
				log.Error("usage", "key request bump failed", "error", err, "key", failureCallerID)
			}
		})
	}

	usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
		Timestamp:        now.Format(time.RFC3339),
		Model:            info.Model,
		Provider:         info.Provider,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens + usage.ReasoningTokens(),
		CachedTokens:     usage.GetCachedTokens(),
		Status:           status,
		RequestedModel:   info.RequestedModel,
		ComboName:        info.ComboName,
		LatencyMs:        latencyMs,
		LoopWarning:      loopWarning,
	}, h.Repo)

	observ.RecordRequest(info.Provider, info.Model, info.Endpoint, statusCode)
	observ.RecordDuration(info.Provider, info.Model, time.Duration(latencyMs)*time.Millisecond)
}

func metricsTTFT(metrics *streamMetrics) int64 {
	if metrics == nil {
		return 0
	}
	return metrics.TTFT
}

// clampUsageCounts returns usage with every token counter floored at zero. It
// copies rather than mutating the caller's struct, and returns the same pointer
// when nothing is negative so the common path stays allocation-free.
func clampUsageCounts(u *translator.OpenAIUsage) *translator.OpenAIUsage {
	if u == nil {
		return &translator.OpenAIUsage{}
	}
	negative := func(v int) bool { return v < 0 }
	bad := negative(u.PromptTokens) || negative(u.CompletionTokens) ||
		negative(u.CachedTokens) || negative(u.CacheCreationInputTokens) ||
		(u.PromptTokensDetails != nil && negative(u.PromptTokensDetails.CachedTokens)) ||
		(u.CompletionTokensDetails != nil && negative(u.CompletionTokensDetails.ReasoningTokens))
	if !bad {
		return u
	}
	nonNeg := func(v int) int {
		if v < 0 {
			return 0
		}
		return v
	}
	out := *u
	out.PromptTokens = nonNeg(u.PromptTokens)
	out.CompletionTokens = nonNeg(u.CompletionTokens)
	out.CachedTokens = nonNeg(u.CachedTokens)
	out.CacheCreationInputTokens = nonNeg(u.CacheCreationInputTokens)
	if u.PromptTokensDetails != nil {
		d := *u.PromptTokensDetails
		d.CachedTokens = nonNeg(d.CachedTokens)
		out.PromptTokensDetails = &d
	}
	if u.CompletionTokensDetails != nil {
		d := *u.CompletionTokensDetails
		d.ReasoningTokens = nonNeg(d.ReasoningTokens)
		out.CompletionTokensDetails = &d
	}
	return &out
}

func sanitizeDetailError(message string) string {
	return truncateDetailText(message, maxPersistedErrorLen, "...[truncated]")
}

// truncateDetailText bounds text stored in a request-detail row.
//
// The cut is by byte, so it can land inside a multi-byte rune and leave a
// fragment that is no longer valid UTF-8. encoding/json/v2 — the marshaler
// used for these rows — rejects such a string outright instead of replacing
// the bad bytes as encoding/json v1 did, so one CJK or emoji character
// straddling the limit used to fail the whole marshal and silently drop the
// row, the daily aggregate and the recent-requests entry with it.
//
// Invalid bytes are scrubbed on the untruncated path too: a value that
// arrived already malformed is just as fatal to the marshal as one this
// function damaged. The ContainsFunc guard keeps that path free — measured
// at 0 allocs/op — by returning the original string when nothing needs
// fixing. The truncated path allocates once for the concatenated result,
// which is what the bare s[:max] + suffix did as well.
func truncateDetailText(s string, max int, suffix string) string {
	if len(s) > max {
		if !strings.ContainsFunc(s[:max], isInvalidRune) {
			return s[:max] + suffix
		}
		return strings.ToValidUTF8(s[:max], "") + suffix
	}
	if !strings.ContainsFunc(s, isInvalidRune) {
		return s
	}
	return strings.ToValidUTF8(s, "")
}

// isInvalidRune reports whether r is a byte sequence Go could not decode.
func isInvalidRune(r rune) bool { return r == utf8.RuneError }

// boundResponseContent applies the stored response-content limit. With
// fullPayload on, the text is kept whole but still passed through the UTF-8
// scrubber; with it off, the historical truncation path runs unchanged.
func boundResponseContent(content string, fullPayload bool) string {
	if fullPayload {
		return truncateDetailText(content, len(content), "...[truncated]")
	}
	if len(content) > constants.MaxResponseContentLen {
		return truncateDetailText(content, constants.MaxResponseContentLen, "...[truncated]")
	}
	return content
}

// estimateCompletionTokens is the fallback when the upstream reported no
// completion count: chars/4 of the BOUNDED response view. Measuring the full
// payload would let a debug setting inflate the estimate and the cost derived
// from it, so the estimate is the same whether truncation is on or off.
func estimateCompletionTokens(responseContent string) int {
	n := CountValueChars(boundResponseContent(responseContent, false)) / 4
	if n == 0 {
		return 1
	}
	return n
}

// fallbackReasonFromAttempts names why earlier members did not serve: the
// failed attempts before the serving provider/model, as
// "provider/model=status;...". Empty when the first member served.
func fallbackReasonFromAttempts(ctx context.Context, info *UsageLogInfo) string {
	rec := FallbackAttemptRecorderFrom(ctx)
	if rec == nil || info == nil {
		return ""
	}
	var parts []string
	for _, a := range rec.Snapshot() {
		if a.StatusCode >= 200 && a.StatusCode < 300 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s/%s=%d", a.Provider, a.Model, a.StatusCode))
	}
	return strings.Join(parts, ";")
}

// fallbackReasonForUsage decides the fallbackReason a usage row carries.
// It is a combo-only field: a non-combo request that retried internally
// must not leak a combo fallback story into its row. "none" is evidence,
// not a default — it is written only when combo dispatch installed the
// attempt recorder and no earlier member failed. The recorder may still
// be empty at this point: usage is logged inside the forward, before the
// combo loop records the serving attempt, so an empty recorder on a
// serving row means the first tried member served. A combo row with no
// recorder at all omits the field rather than guessing the head served.
func fallbackReasonForUsage(ctx context.Context, info *UsageLogInfo, combo string) (string, bool) {
	if combo == "" {
		return "", false
	}
	if reason := fallbackReasonFromAttempts(ctx, info); reason != "" {
		return reason, true
	}
	if FallbackAttemptRecorderFrom(ctx) != nil {
		return "none", true
	}
	return "", false
}

// usageMetaJSON is the usageHistory meta column: serving provider+model+
// connection always, plus requested model, combo, served member and the
// fallback reason when earlier members failed — so a tail-served row can
// never masquerade as the combo head.
func usageMetaJSON(ctx context.Context, info *UsageLogInfo) string {
	meta := map[string]any{
		"provider":     info.Provider,
		"model":        info.Model,
		"connectionId": info.ConnectionID,
		"servedMember": info.Provider + "/" + info.Model,
	}
	if info.RequestedModel != "" {
		meta["requestedModel"] = info.RequestedModel
	}
	combo := comboDispatchFrom(ctx)
	if combo == "" {
		combo = info.ComboName
	}
	if combo != "" {
		meta["combo"] = combo
	}
	if reason, present := fallbackReasonForUsage(ctx, info, combo); present {
		meta["fallbackReason"] = reason
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

// LogUsage is the exported method to persist a usage record and update connection metadata.
func (h *ChatHandler) LogUsage(ctx context.Context, info *UsageLogInfo, usage *translator.OpenAIUsage, latencyMs int64, requestBody []byte, metrics *streamMetrics) {
	h.logUsage(ctx, info, usage, latencyMs, requestBody, metrics)
}

// logUsage persists a usage record and updates connection metadata.
func (h *ChatHandler) logUsage(ctx context.Context, info *UsageLogInfo, usage *translator.OpenAIUsage, latencyMs int64, requestBody []byte, metrics *streamMetrics) {
	if usage == nil {
		usage = &translator.OpenAIUsage{}
	}
	logDetail, fullPayload := requestDetailPolicy(h.Repo, false)
	// The upstream response is untrusted: a negative counter would flow into
	// the cost formula, the stored ledger row and the daily totals, understating
	// what the turn cost.
	usage = clampUsageCounts(usage)

	var ttftMs int64
	var respContent string
	if metrics != nil {
		ttftMs = metrics.TTFT
		respContent = boundResponseContent(metrics.ResponseBuf.String(), fullPayload)
	}

	// Fallback token estimation if upstream emitted zero tokens
	if usage.PromptTokens == 0 && len(requestBody) > 0 {
		usage.PromptTokens = CountValueChars(requestBody) / 4
		if usage.PromptTokens == 0 {
			usage.PromptTokens = 1
		}
	}
	// A reported reasoning count means completion usage was reported too:
	// an all-reasoning turn legitimately has zero visible completion
	// tokens, and estimating from the buffer would invent some.
	if usage.CompletionTokens == 0 && usage.ReasoningTokens() == 0 && len(respContent) > 0 {
		usage.CompletionTokens = estimateCompletionTokens(respContent)
	}

	// CompletionTokens excludes reasoning (pricing charges it separately),
	// but aggregate accounting — TPM settlement, fair-share, the ledger
	// total — must count every token the turn actually used.
	totalTokens := usage.PromptTokens + usage.CompletionTokens + usage.ReasoningTokens()
	cachedTokens := usage.GetCachedTokens()
	cacheCreationTokens := usage.CacheCreationInputTokens

	// prompt_tokens is cache-inclusive, so the cached and cache-creation counts
	// are handed over too: the formula takes them out of the input rate and
	// charges them at their own, cheaper rate. The provider matters because
	// gateways can price the same model differently.
	cost := pricing.EstimateCost(info.Provider, info.Model, pricing.TokenCounts{
		PromptTokens:        usage.PromptTokens,
		CompletionTokens:    usage.CompletionTokens,
		CachedTokens:        cachedTokens,
		CacheCreationTokens: cacheCreationTokens,
		ReasoningTokens:     usage.ReasoningTokens(),
	})
	metaJSON := usageMetaJSON(ctx, info)

	usageKVs := []any{
		"provider", info.Provider, "model", info.Model,
		"prompt", usage.PromptTokens, "completion", usage.CompletionTokens, "cached", cachedTokens,
		"cache_creation", cacheCreationTokens, "ttft_ms", ttftMs, "latency_ms", latencyMs, "cost", cost,
	}
	if combo := comboDispatchFrom(ctx); combo != "" {
		usageKVs = append(usageKVs, "combo", combo, "served_member", info.Provider+"/"+info.Model)
	}
	comboName := comboDispatchFrom(ctx)
	if comboName == "" {
		comboName = info.ComboName
	}
	if reason, present := fallbackReasonForUsage(ctx, info, comboName); present {
		usageKVs = append(usageKVs, "fallback_reason", reason)
	}
	if info.SavedTokens > 0 {
		usageKVs = append(usageKVs, "compressed", fmt.Sprintf("%d->%d (%d%% saved)", info.OriginalInputTokens, info.OriginalInputTokens-info.SavedTokens, info.SavedPercent))
	}
	log.Info("usage", "logged", append(usageKVs, info.ConnIdentityKV()...)...)

	// Reconcile the limiter's TPM reservation against what the turn actually
	// cost. Without this the bucket is charged an estimate forever: a key whose
	// prompts are consistently under-estimated spends past the limit that
	// exists to bound exactly that.
	//
	// The reservation was taken before dispatch, from a body the gateway may
	// since have rewritten, so the real total is the only honest number to
	// settle against.
	middleware.SettleTokenUsageFromContext(ctx, totalTokens)

	// reasoning_tokens belongs here for the same reason as the cache figures:
	// the stored row is what the dashboard bills and charts from, so omitting
	// it makes every reasoning turn look cheaper than it was.
	tokensJSON := fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d,"cached_tokens":%d,"cache_creation_input_tokens":%d,"reasoning_tokens":%d}`, usage.PromptTokens, usage.CompletionTokens, totalTokens, cachedTokens, cacheCreationTokens, usage.ReasoningTokens())
	// The caller is recorded beside the upstream credential (#365). A per-key
	// token budget is measured from what THAT client spent, and
	// usageHistory.apiKey holds the provider credential — which attributed every
	// request to a backend account and left the budget reading zero forever.
	clientKey := ""
	callerID := ""
	billingTeamID := ""
	if caller := middleware.AuthenticatedApiKeyFromContext(ctx); caller != nil {
		clientKey = db.LedgerMask(caller)
		callerID = caller.ID
		// N4 fair-share: the tokens this response served count toward the
		// key's rolling share, which the account semaphore's admission reads
		// under contention. Failures serve nothing and are not credited.
		fairshare.Add(clientKey, int64(totalTokens))
		// Tenant cost centers (FASE 7): the row is stamped with the team the
		// key belonged to AT REQUEST TIME — re-pointing a key to another team
		// must never rewrite history. Best-effort by the read's own contract:
		// an attribution failure degrades to an unattributed row.
		billingTeamID = h.Repo.BillingTeamIDForKey(callerID)
	}
	// The three persistence units below leave the response goroutine: the row,
	// the detail payload and the daily aggregate are booked by the usage
	// writer in the order they are enqueued here. Everything the client or the
	// limiter can observe (metrics, TPM settlement, the recent-requests ring)
	// stays synchronous.
	repo := h.Repo
	usageProvider, usageModel := info.Provider, info.Model
	usageConnID, usageAPIKey, usageEndpoint := info.ConnectionID, info.APIKey, info.Endpoint
	usagePrompt := usage.PromptTokens
	// The ledger completionTokens column carries visible completion plus
	// reasoning: quota, budget and chart readers sum prompt+completion
	// columns, so storing the pricing split there would under-count every
	// reasoning turn. The tokens JSON keeps the split.
	usageCompletion := usage.CompletionTokens + usage.ReasoningTokens()
	usageTotal := totalTokens
	// N3: the combo the request walked, stamped on the ledger row so the
	// combo budget's spend read sees it. Read before the enqueue: the
	// closure must not depend on the request context outliving the response.
	usageCombo := comboDispatchFrom(ctx)
	// F-18: the usageHistory row is the ledger the periodic budget, combo
	// budget and lifetime quota read. It goes through the non-droppable enqueue
	// (inline when the queue is full) — only request-detail and the daily
	// aggregate stay on the dropping path below.
	enqueueCriticalUsageWrite(func() {
		if repo == nil {
			return
		}
		if err := repo.InsertUsageHistory(usageProvider, usageModel, usageConnID, maskAPIKey(usageAPIKey), usageEndpoint, usagePrompt, usageCompletion, cost, "success", usageTotal, metaJSON, tokensJSON, clientKey, billingTeamID, usageCombo); err != nil {
			log.Error("usage", "insert failed", "error", err)
		}
		// FASE 10.1 free-tier tracking: the same tokens the ledger row books are
		// charged to the provider's free-tier counter when one exists. The
		// increment is a no-op UPDATE for every provider without a
		// freeTierBudget row, so the common case pays one indexed statement and
		// a failed bump never fails the request.
		if err := repo.IncrementFreeTierUsage(usageProvider, int64(usageTotal)); err != nil {
			log.Error("usage", "free tier usage bump failed", "error", err, "provider", usageProvider)
		}
	})
	// serenhope per-key accounting (port(serenhope)): the realized cost and
	// the request itself land on the caller's own row — costSpent/costDay
	// with the lazy daily reset, usedRequests with its interval window — so
	// the per-key caps the middleware enforces read counters written for
	// exactly that purpose, not a query over the prunable usage ledger.
	//
	// These are enforcement state, not analytics: they go through the
	// non-droppable enqueue so a full writer queue cannot let a key spend past
	// its budget or request cap. A failed bump never fails the request.
	if callerID != "" {
		day := time.Now().UTC().Format("2006-01-02")
		enqueueCriticalUsageWrite(func() {
			if repo == nil {
				return
			}
			if err := repo.BumpApiKeyCostSpent(callerID, cost, day); err != nil {
				log.Error("usage", "key cost bump failed", "error", err, "key", callerID)
			}
			if err := repo.BumpApiKeyRequests(callerID, time.Now()); err != nil {
				log.Error("usage", "key request bump failed", "error", err, "key", callerID)
			}
		})
	}

	// Prometheus mirrors the row that was just inserted: a request is counted
	// once, labelled with the provider/model the usage row names, and never
	// with the caller's API key.
	observ.RecordUsage(
		info.Provider, info.Model, info.Endpoint, http.StatusOK,
		time.Duration(latencyMs)*time.Millisecond,
		usage.PromptTokens, usage.CompletionTokens+usage.ReasoningTokens(),
		cost*1_000_000, ttftMs,
	)

	now := time.Now().UTC()
	reqID := requestDetailID(info.Model, now)

	if h.Repo != nil && (info.SavedTokens > 0 || info.OriginalInputTokens > 0) {
		mode := resolveCompressionMode(h.TokenSaver, info.SavedTokens)
		skipReason := ""
		if info.SavedTokens == 0 {
			skipReason = "no_savings"
		}
		compressionRec := db.CompressionAnalyticsRecord{
			Timestamp:              now.Format(time.RFC3339),
			Provider:               info.Provider,
			Model:                  info.Model,
			Mode:                   mode,
			OriginalTokens:         info.OriginalInputTokens,
			CompressedTokens:       info.OriginalInputTokens - info.SavedTokens,
			TokensSaved:            info.SavedTokens,
			DurationMs:             int(latencyMs),
			RequestID:              reqID,
			ActualPromptTokens:     usage.PromptTokens,
			ActualCompletionTokens: usage.CompletionTokens,
			ActualTotalTokens:      totalTokens,
			ActualCacheReadTokens:  cachedTokens,
			ActualCacheWriteTokens: cacheCreationTokens,
			SkipReason:             skipReason,
		}
		compressionRepo := h.Repo
		enqueueUsageWrite(func() {
			_ = compressionRepo.InsertCompressionAnalytics(context.Background(), compressionRec)
		})
	}
	var openaiReq translator.OpenAIRequest
	_ = json.Unmarshal(requestBody, &openaiReq)
	tools := detection.ExtractToolCallsFromOpenAIMessages(openaiReq.Messages)
	findings := detection.DetectLoops(tools, "")
	var loopWarning string
	reqMsgs := extractMessagesForLogging(openaiReq.Messages, fullPayload)

	tokensMap := map[string]int{
		"prompt_tokens":               usage.PromptTokens,
		"completion_tokens":           usage.CompletionTokens,
		"cached_tokens":               cachedTokens,
		"cache_creation_input_tokens": cacheCreationTokens,
		"reasoning_tokens":            usage.ReasoningTokens(),
	}
	if info.SavedTokens > 0 {
		tokensMap["original_input_tokens"] = info.OriginalInputTokens
		tokensMap["compressed_input_tokens"] = info.OriginalInputTokens - info.SavedTokens
		tokensMap["saved_tokens"] = info.SavedTokens
		tokensMap["saved_percent"] = info.SavedPercent
	}

	startedAtUsage := info.StartedAt
	if startedAtUsage.IsZero() {
		startedAtUsage = now.Add(-time.Duration(latencyMs) * time.Millisecond)
	}

	detailPayload := map[string]any{
		"id":             reqID,
		"provider":       info.Provider,
		"model":          info.Model,
		"requestedModel": info.RequestedModel,
		"connectionId":   info.ConnectionID,
		"connName":       info.ConnName,
		"connEmail":      info.ConnEmail,
		"account":        info.AccountLabel(),
		"apiKey":         maskAPIKey(info.APIKey),
		"combo":          info.ComboName,
		"protocol":       info.Protocol,
		"cacheSource":    info.CacheSource,
		"status":         "success",
		"timestamp":      now.Format("2006-01-02T15:04:05.000Z"),
		"startedAt":      startedAtUsage.UTC().Format("2006-01-02T15:04:05.000Z"),
		"endedAt":        now.Format("2006-01-02T15:04:05.000Z"),
		"latency":        map[string]int64{"ttft": ttftMs, "total": latencyMs},
		"tokens":         tokensMap,
		"cost":           cost,
		"request":        map[string]any{"messages": reqMsgs},
		"response":       map[string]any{"content": respContent},
	}
	if len(findings) > 0 {
		detailPayload["anomalies"] = findings
		loopWarning = findings[0].Message
	}
	if rec := FallbackAttemptRecorderFrom(ctx); rec != nil {
		if attempts := rec.Snapshot(); len(attempts) > 0 {
			detailPayload["attempts"] = attempts
		}
	}
	reqData, err := json.Marshal(detailPayload)
	if err != nil {
		log.Error("usage", "marshal request detail failed", "error", err)
		return
	}
	// The policy read at the top decided the row's fate; only the write leaves.
	if logDetail {
		detailRepo := h.Repo
		detailID, detailProvider := reqID, info.Provider
		detailModel, detailConn := info.Model, info.ConnectionID
		detailData := RedactRequestDetail(string(reqData), redactionPresetFromEnv(os.Getenv("9ROUTERX_REQUEST_REDACTION")))
		enqueueUsageWrite(func() {
			if err := detailRepo.InsertRequestDetail(detailID, detailProvider, detailModel, detailConn, "success", detailData); err != nil {
				log.Error("usage", "insert request detail failed", "error", err)
			}
		})
	}

	dailyProvider, dailyModel, dailyEndpoint := info.Provider, info.Model, info.Endpoint
	dailyConn, dailyAPIKey := info.ConnectionID, info.APIKey
	dailyPrompt, dailyCached := usage.PromptTokens, cachedTokens
	dailyCompletion := usage.CompletionTokens + usage.ReasoningTokens() // same ledger-column contract as usageCompletion
	enqueueUsageWrite(func() {
		h.upsertDailyUsage(dailyProvider, dailyModel, dailyEndpoint, dailyConn, dailyAPIKey, dailyPrompt, dailyCompletion, dailyCached, cost)
	})

	usagetracker.GetTracker().PushRecent(usagetracker.RecentRequest{
		Timestamp:        now.Format(time.RFC3339),
		Model:            info.Model,
		Provider:         info.Provider,
		RequestedModel:   info.RequestedModel,
		ComboName:        info.ComboName,
		LatencyMs:        latencyMs,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens + usage.ReasoningTokens(),
		CachedTokens:     cachedTokens,
		Status:           "ok",
		LoopWarning:      loopWarning,
	}, h.Repo)
}

// extractRequestMessages extracts truncated messages from the request body for logging.
func extractRequestMessages(body []byte) []map[string]string {
	var req translator.OpenAIRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil
	}
	return extractMessagesForLogging(req.Messages, false)
}

func extractMessagesForLogging(messages []translator.OpenAIMessage, fullPayload bool) []map[string]string {
	if len(messages) == 0 {
		return nil
	}
	msgs := make([]map[string]string, 0, len(messages))
	for _, m := range messages {
		content := extractContent(m.Content)
		maxLen := constants.MaxMessageContentLen
		if fullPayload {
			maxLen = len(content)
		}
		content = truncateDetailText(content, maxLen, "...")
		entry := map[string]string{"role": m.Role, "content": content}
		if len(m.ToolCalls) > 0 {
			names := make([]string, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				names = append(names, toolCallSignature(tc.Function.Name, tc.Function.Arguments))
			}
			entry["tool_calls"] = strings.Join(names, ",")
		}
		msgs = append(msgs, entry)
	}
	if !fullPayload && len(msgs) > constants.MaxLoggedMessages {
		msgs = msgs[len(msgs)-constants.MaxLoggedMessages:]
	}
	return msgs
}

// toolCallSignature renders one tool call as "name#hash8" for request-detail logs.
// The full arguments can be large, secret-laden or schema-quirked, so the log
// keeps only the name (what the loop detector actually reports) plus a short
// hash of the arguments (enough to prove in the detail modal whether the
// flagged calls were really identical, which is the stuck-loop definition).
func toolCallSignature(name, args string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(args)))
	return fmt.Sprintf("%s#%08x", name, h.Sum32())
}

// extractContent handles content that is either a string or array of content blocks.
func extractContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, block := range v {
			if m, ok := block.(map[string]any); ok {
				if text, ok := m["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, " ")
	default:
		return fmt.Sprintf("%v", content)
	}
}

// upsertDailyUsage reads the existing daily aggregate, merges new tokens, and upserts.
func (h *ChatHandler) upsertDailyUsage(provider, model, endpoint, connectionID, apiKey string, promptTokens, completionTokens, cachedTokens int, cost float64) {
	dailyUsageMu.Lock()
	defer dailyUsageMu.Unlock()

	dateKey := time.Now().UTC().Format("2006-01-02")
	// CCE-04: only a missing row is a fresh day. Any other read failure (busy,
	// closed DB, I/O) must skip the update — writing an aggregate built from an
	// empty map would overwrite the whole day with one request.
	existing, err := h.Repo.GetUsageDaily(dateKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Warn("usage", "daily usage read failed, skipping aggregate update", "date", dateKey, "error", err)
		return
	}
	data, perr := parseDailyData(existing)
	if perr != nil {
		log.Warn("usage", "daily usage aggregate corrupt, skipping update", "date", dateKey, "error", perr)
		return
	}

	data["requests"] = getJSONInt(data, "requests") + 1
	data["promptTokens"] = getJSONInt(data, "promptTokens") + promptTokens
	data["completionTokens"] = getJSONInt(data, "completionTokens") + completionTokens
	data["cachedTokens"] = getJSONInt(data, "cachedTokens") + cachedTokens
	data["cost"] = getJSONFloat(data, "cost") + cost

	data["totalPromptTokens"] = getJSONInt(data, "totalPromptTokens") + promptTokens
	data["totalCompletionTokens"] = getJSONInt(data, "totalCompletionTokens") + completionTokens
	data["totalRequests"] = getJSONInt(data, "totalRequests") + 1

	// byProvider
	byProvider := getJSONMap(data, "byProvider")
	pp := getJSONMap(byProvider, provider)
	pp["requests"] = getJSONInt(pp, "requests") + 1
	pp["promptTokens"] = getJSONInt(pp, "promptTokens") + promptTokens
	pp["completionTokens"] = getJSONInt(pp, "completionTokens") + completionTokens
	pp["cachedTokens"] = getJSONInt(pp, "cachedTokens") + cachedTokens
	pp["cost"] = getJSONFloat(pp, "cost") + cost
	byProvider[provider] = pp
	data["byProvider"] = byProvider

	// byModel
	modelKey := model + "|" + provider
	byModel := getJSONMap(data, "byModel")
	mm := getJSONMap(byModel, modelKey)
	mm["requests"] = getJSONInt(mm, "requests") + 1
	mm["promptTokens"] = getJSONInt(mm, "promptTokens") + promptTokens
	mm["completionTokens"] = getJSONInt(mm, "completionTokens") + completionTokens
	mm["cachedTokens"] = getJSONInt(mm, "cachedTokens") + cachedTokens
	mm["cost"] = getJSONFloat(mm, "cost") + cost
	if mm["rawModel"] == nil {
		mm["rawModel"] = model
	}
	if mm["provider"] == nil {
		mm["provider"] = provider
	}
	byModel[modelKey] = mm
	data["byModel"] = byModel

	// byApiKey
	apiKeyVal := maskAPIKey(apiKey)
	if apiKeyVal == "" {
		apiKeyVal = "local-no-key"
	}
	akKey := apiKeyVal + "|" + model + "|" + provider
	byApiKey := getJSONMap(data, "byApiKey")
	ak := getJSONMap(byApiKey, akKey)
	ak["requests"] = getJSONInt(ak, "requests") + 1
	ak["promptTokens"] = getJSONInt(ak, "promptTokens") + promptTokens
	ak["completionTokens"] = getJSONInt(ak, "completionTokens") + completionTokens
	ak["cachedTokens"] = getJSONInt(ak, "cachedTokens") + cachedTokens
	ak["cost"] = getJSONFloat(ak, "cost") + cost
	ak["rawModel"] = model
	ak["provider"] = provider
	ak["apiKey"] = apiKeyVal
	byApiKey[akKey] = ak
	data["byApiKey"] = byApiKey

	// byEndpoint
	epKey := endpoint + "|" + model + "|" + provider
	byEndpoint := getJSONMap(data, "byEndpoint")
	ep := getJSONMap(byEndpoint, epKey)
	ep["requests"] = getJSONInt(ep, "requests") + 1
	ep["promptTokens"] = getJSONInt(ep, "promptTokens") + promptTokens
	ep["completionTokens"] = getJSONInt(ep, "completionTokens") + completionTokens
	ep["cachedTokens"] = getJSONInt(ep, "cachedTokens") + cachedTokens
	ep["cost"] = getJSONFloat(ep, "cost") + cost
	if ep["endpoint"] == nil {
		ep["endpoint"] = endpoint
	}
	if ep["rawModel"] == nil {
		ep["rawModel"] = model
	}
	if ep["provider"] == nil {
		ep["provider"] = provider
	}
	byEndpoint[epKey] = ep
	data["byEndpoint"] = byEndpoint

	// byAccount
	if connectionID != "" {
		byAccount := getJSONMap(data, "byAccount")
		acc := getJSONMap(byAccount, connectionID)
		acc["requests"] = getJSONInt(acc, "requests") + 1
		acc["promptTokens"] = getJSONInt(acc, "promptTokens") + promptTokens
		acc["completionTokens"] = getJSONInt(acc, "completionTokens") + completionTokens
		acc["cachedTokens"] = getJSONInt(acc, "cachedTokens") + cachedTokens
		acc["cost"] = getJSONFloat(acc, "cost") + cost
		if acc["rawModel"] == nil {
			acc["rawModel"] = model
		}
		if acc["provider"] == nil {
			acc["provider"] = provider
		}
		byAccount[connectionID] = acc
		data["byAccount"] = byAccount
	}

	// providers (legacy nested format)
	providers := getJSONMap(data, "providers")
	pd := getJSONMap(providers, provider)
	pd["promptTokens"] = getJSONInt(pd, "promptTokens") + promptTokens
	pd["completionTokens"] = getJSONInt(pd, "completionTokens") + completionTokens
	pd["requests"] = getJSONInt(pd, "requests") + 1

	models := getJSONMap(pd, "models")
	md := getJSONMap(models, model)
	md["promptTokens"] = getJSONInt(md, "promptTokens") + promptTokens
	md["completionTokens"] = getJSONInt(md, "completionTokens") + completionTokens
	md["requests"] = getJSONInt(md, "requests") + 1
	models[model] = md
	pd["models"] = models
	providers[provider] = pd
	data["providers"] = providers

	dataJSON, err := json.Marshal(data)
	if err != nil {
		log.Error("usage", "marshal daily usage failed", "error", err)
		return
	}
	if err := h.Repo.UpsertUsageDaily(dateKey, string(dataJSON)); err != nil {
		log.Error("usage", "upsert daily usage failed", "error", err)
	}
}

// parseDailyData parses an existing daily JSON string into a mutable map. An
// empty string is a fresh day; a non-empty value that does not parse as a JSON
// object is an error (CCE-04) — the old code silently returned an empty map,
// which turned a corrupt aggregate into a fresh one on the next upsert.
func parseDailyData(raw string) (map[string]any, error) {
	if raw == "" {
		return make(map[string]any), nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("daily usage aggregate is not valid JSON: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("daily usage aggregate is JSON null, want an object")
	}
	return m, nil
}

// getJSONInt extracts an int from a JSON map (stored as float64 after unmarshal).
func getJSONInt(m map[string]any, key string) int {
	if v, ok := m[key]; ok {
		if n, ok := v.(float64); ok {
			return int(n)
		}
	}
	return 0
}

func getJSONFloat(m map[string]any, key string) float64 {
	if v, ok := m[key]; ok {
		if n, ok := v.(float64); ok {
			return n
		}
	}
	return 0
}

// getJSONMap extracts or creates a nested map from a JSON map.
func getJSONMap(m map[string]any, key string) map[string]any {
	if v, ok := m[key]; ok {
		if sub, ok := v.(map[string]any); ok {
			return sub
		}
	}
	return make(map[string]any)
}

// maskAPIKey returns a masked version of an API key for storage. The canonical
// implementation lives in handlerutil so the usage-stats reader can derive the
// same mask from a stored row to recover the key's name.
func maskAPIKey(key string) string {
	return handlerutil.MaskAPIKey(key)
}

func resolveCompressionMode(ts *shared.TokenSaverConfig, savedTokens int) string {
	hasRTK := savedTokens > 0
	hasCaveman := false
	hasPonytail := false
	hasADHD := false

	if ts != nil {
		if ts.RTKEnabled() {
			hasRTK = true
		}
		hasCaveman = ts.CavemanEnabled()
		hasPonytail = ts.PonytailEnabled()
		hasADHD = ts.ADHDEnabled()
	}

	personaCount := 0
	if hasCaveman {
		personaCount++
	}
	if hasPonytail {
		personaCount++
	}
	if hasADHD {
		personaCount++
	}

	if (hasRTK && personaCount > 0) || personaCount > 1 {
		return "stacked"
	}
	if hasRTK {
		return "rtk"
	}
	if hasCaveman {
		return "caveman"
	}
	if hasADHD {
		return "adhd"
	}
	if hasPonytail {
		return "ponytail"
	}
	return "rtk"
}

func (h *ChatHandler) upsertDailyUsageError(provider, model, endpoint, connectionID, apiKey, status string) {
	if status == "canceled" {
		return
	}
	dailyUsageMu.Lock()
	defer dailyUsageMu.Unlock()
	dateKey := time.Now().UTC().Format("2006-01-02")
	existing, err := h.Repo.GetUsageDaily(dateKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Warn("usage", "daily error aggregate read failed, skipping update", "date", dateKey, "error", err)
		return
	}
	data, perr := parseDailyData(existing)
	if perr != nil {
		log.Warn("usage", "daily error aggregate corrupt, skipping update", "date", dateKey, "error", perr)
		return
	}
	data["requests"] = getJSONInt(data, "requests") + 1
	data["totalRequests"] = getJSONInt(data, "totalRequests") + 1
	data["errors"] = getJSONInt(data, "errors") + 1

	byProvider := getJSONMap(data, "byProvider")
	pp := getJSONMap(byProvider, provider)
	pp["requests"] = getJSONInt(pp, "requests") + 1
	pp["errors"] = getJSONInt(pp, "errors") + 1
	byProvider[provider] = pp
	data["byProvider"] = byProvider

	modelKey := model + "|" + provider
	byModel := getJSONMap(data, "byModel")
	mm := getJSONMap(byModel, modelKey)
	mm["requests"] = getJSONInt(mm, "requests") + 1
	mm["errors"] = getJSONInt(mm, "errors") + 1
	if mm["rawModel"] == nil {
		mm["rawModel"] = model
	}
	if mm["provider"] == nil {
		mm["provider"] = provider
	}
	byModel[modelKey] = mm
	data["byModel"] = byModel

	updatedJSON, err := json.Marshal(data)
	if err != nil {
		return
	}
	if err := h.Repo.UpsertUsageDaily(dateKey, string(updatedJSON)); err != nil {
		log.Warn("usage", "daily error aggregate upsert failed", "date", dateKey, "error", err)
	}
}
