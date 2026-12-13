// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"regexp"
	"strings"
)

// RedactionPreset selects which sensitive fields a stored requestDetail payload
// has masked before it is persisted. Default Off keeps the payload complete.
type RedactionPreset string

const (
	// RedactionOff stores the full payload (the historical default).
	RedactionOff RedactionPreset = ""
	// RedactionBearer masks Authorization bearer tokens.
	RedactionBearer RedactionPreset = "bearer"
	// RedactionAPIKey masks api key / api-key values.
	RedactionAPIKey RedactionPreset = "api-key"
	// RedactionEmail masks email addresses.
	RedactionEmail RedactionPreset = "email"
)

// redactMask is what replaces a matched sensitive value.
const redactMask = "[REDACTED]"

// redactBearer matches a bearer token in a JSON value.
var redactBearer = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._-]{4,}`)

// redactAPIKey matches "api_key"/"api-key" JSON string values.
var redactAPIKey = regexp.MustCompile(`(?i)("api[-_]?key"\s*:\s*")[^"]+(")`)

// redactEmail matches email addresses.
var redactEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// RedactRequestDetail masks sensitive values in a stored requestDetail payload
// according to the preset, returning the (possibly modified) string to persist
// and whether the preset is enabled. Off keeps the payload complete so an
// unconfigured gateway is byte-identical to before.
func RedactRequestDetail(payload string, preset RedactionPreset) string {
	switch strings.ToLower(strings.TrimSpace(string(preset))) {
	case string(RedactionBearer):
		return redactBearer.ReplaceAllString(payload, "$1"+redactMask)
	case string(RedactionAPIKey):
		return redactAPIKey.ReplaceAllString(payload, "$1"+redactMask+"$2")
	case string(RedactionEmail):
		return redactEmail.ReplaceAllString(payload, redactMask)
	default:
		return payload
	}
}

// Patterns for credential material an upstream may echo in an error body.
var (
	// redactURLUserInfo drops user:password from a URL, keeping scheme and host.
	redactURLUserInfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@"]+@`)
	// redactAuthHeader masks an Authorization/Basic credential.
	redactAuthHeader = regexp.MustCompile(`(?i)\b(Bearer|Basic)(\s+)[A-Za-z0-9._~+/=-]{8,}`)
	// redactCredentialField masks the value of a credential-named JSON or query
	// field, quoted or bare. Authorization is handled above, where the scheme
	// word stays visible.
	redactCredentialField = regexp.MustCompile(`(?i)\b((?:api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|cookie|password|secret|token)"?\s*[:=]\s*"?)([^"\s,;&}]+)`)
	// redactKnownToken masks a value carrying a well-known key prefix.
	redactKnownToken = regexp.MustCompile(`\b(?:sk-|gsk_|xai-|hf_|r8_|tok_|gh[pousr]_|xox[baprs]-|AIza|ya29\.)[A-Za-z0-9._-]{6,}\b`)
)

// RedactUpstreamErrorBody scrubs credential material from an upstream error
// body before it is relayed to a /v1 client. secrets are values the gateway
// already knows are credentials (the connection's key); the patterns catch
// keys the upstream echoes back in a recognizable shape.
func RedactUpstreamErrorBody(body []byte, secrets ...string) []byte {
	s := string(body)
	for _, secret := range secrets {
		if len(secret) >= 6 {
			s = strings.ReplaceAll(s, secret, redactMask)
		}
	}
	s = redactURLUserInfo.ReplaceAllString(s, "$1")
	s = redactAuthHeader.ReplaceAllString(s, "${1}${2}"+redactMask)
	s = redactCredentialField.ReplaceAllString(s, "${1}"+redactMask)
	s = redactKnownToken.ReplaceAllString(s, redactMask)
	return []byte(s)
}

// redactionPresetFromEnv reads the operator's redaction preset from
// 9ROUTERX_REQUEST_REDACTION (the same env convention as
// 9ROUTERX_SEMANTIC_CACHE_MAX_BYTES). Empty keeps the payload complete.
func redactionPresetFromEnv(v string) RedactionPreset {
	switch RedactionPreset(v) {
	case RedactionBearer, RedactionAPIKey, RedactionEmail:
		return RedactionPreset(v)
	}
	return RedactionOff
}
