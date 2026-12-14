// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"net/http"
	"regexp"
	"strings"

	json "9routerx/proxy/internal/fastjson"
	"9routerx/proxy/internal/providers"
)

// A key-wide refusal may also echo the model the client tried to use.
const accountSubject = `(?:account|(?:api[ _-]?)?key|organization|project|workspace)`

var accountLimit = regexp.MustCompile(`\ball models\b|\b` + accountSubject + `[ _-](?:wide|level|rate[ _-]?limit|quota|limit|credits|budget)\b` +
	`|\b(?:limit|quota) (?:exceeded |reached )?for (?:this |the |your )?` + accountSubject + `\b`)

// Read structured signals separately from the message used for the dashboard.
// A generic message such as "Slow down" can accompany a precise model code.
func upstreamErrorScope(body []byte, model string, status int) providers.ErrorScope {
	var parsed struct {
		Error struct {
			Scope providers.ErrorScope `json:"scope"`
			Code  any                  `json:"code"` // numeric HTTP status or vendor string
			Type  string               `json:"type"`
			Model string               `json:"model"`
		} `json:"error"`
	}
	if len(body) == 0 || json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	switch parsed.Error.Scope {
	case "key", "api_key":
		return providers.ScopeAccount
	case providers.ScopeModel, providers.ScopeAccount, providers.ScopeProvider:
		return parsed.Error.Scope
	}
	stringCode, _ := parsed.Error.Code.(string)
	for _, code := range []string{stringCode, parsed.Error.Type} {
		switch strings.ToLower(code) {
		case "invalid_api_key", "account_quota_exceeded", "key_rate_limit_exceeded":
			return providers.ScopeAccount
		case "model_rate_limit_exceeded", "model_quota_exceeded", "model_capacity_exhausted",
			"model_not_in_plan", "model_not_supported", "model_not_found", "model_access_denied":
			return providers.ScopeModel
		}
	}
	if status == http.StatusTooManyRequests && strings.EqualFold(parsed.Error.Model, model) {
		return providers.ScopeModel
	}
	return ""
}

// Compare whole model IDs, including the unqualified spelling an upstream
// may return. A limit for model-abc says nothing about model-a.
func namesRequestedModel(lower, model string) bool {
	full := strings.ToLower(model)
	short := full[strings.LastIndexByte(full, '/')+1:]
	for word := range strings.FieldsFuncSeq(lower, func(r rune) bool {
		return strings.ContainsRune(" \t\r\n\"'`,;=()[]{}", r)
	}) {
		word = strings.TrimRight(word, ".:")
		if word == full || (short != "" && word == short) {
			return true
		}
	}
	return false
}

var modelLimit = regexp.MustCompile(`\b(?:per[ -]model|model[ _-](?:specific|quota|rate[ _-]?limit|limit|capacity)|for (?:this |the |requested )model)\b`)

func modelErrorText(status int, lower, model string) bool {
	named := namesRequestedModel(lower, model)
	switch status {
	case http.StatusTooManyRequests:
		return named || modelLimit.MatchString(lower) || isModelQuotaText(lower)
	case http.StatusServiceUnavailable:
		return named || isModelQuotaText(lower)
	case http.StatusForbidden, http.StatusPaymentRequired:
		if modelLimit.MatchString(lower) || isModelQuotaText(lower) || (named && providers.LooksLikeQuotaExhausted(lower)) {
			return true
		}
		if status == http.StatusPaymentRequired && paidModelRefusal(lower) {
			return true
		}
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnauthorized:
		// A model gate can also arrive as a request or authorization error.
	default:
		return status >= 500 && named
	}
	return (named && mentionsGate(lower)) || strings.Contains(lower, "model is not supported") ||
		strings.Contains(lower, "model_not_in_plan") || strings.Contains(lower, "invalid model") ||
		strings.Contains(lower, "model not found") || strings.Contains(lower, "unknown model")
}

// Tiered providers can still serve free models after a paid-model refusal.
func paidModelRefusal(lower string) bool {
	return (strings.Contains(lower, "insufficient account funds") || strings.Contains(lower, "insufficient funds")) &&
		!strings.Contains(lower, "credits are exhausted") && !strings.Contains(lower, "spending limit")
}
