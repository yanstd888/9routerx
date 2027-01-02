// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package securitylog

import (
	"regexp"
	"strings"
)

// ProbeSignature pairs a scanner regex with a descriptive label.
type ProbeSignature struct {
	Pattern *regexp.Regexp
	Label   string
}

// ProbeSignatures matches suspicious patterns in request paths and query/body details,
// ported directly from serenhope PROBE_SIGNATURES in securityLogRepo.js.
var ProbeSignatures = []ProbeSignature{
	{Pattern: regexp.MustCompile(`(?i)\b(select|insert|drop|union|or\s+1\s*=\s*1|sleep\(|benchmark\()`), Label: "SQL injection attempt"},
	{Pattern: regexp.MustCompile(`(?i)<script|javascript:|onerror\s*=|onload\s*=`), Label: "Script injection attempt"},
	{Pattern: regexp.MustCompile(`(?i)\.\./|%2e%2e|%252e|/etc/passwd|/proc/self|win\.ini`), Label: "Path traversal attempt"},
	{Pattern: regexp.MustCompile(`(?i)\.\.(?:git|env|aws|ssh)|id_rsa|\.npmrc`), Label: "Secret file probe"},
	{Pattern: regexp.MustCompile(`(?i)(?:^|/)\.env\b`), Label: "Secret file probe"},
	{Pattern: regexp.MustCompile(`(?i)authorization|x-api-key|cookie|passwd|password`), Label: "Auth material probe"},
}

var (
	authFlowRe        = regexp.MustCompile(`^(login|apikey_login|apikey_logout|logout)`)
	defaultPasswordRe = regexp.MustCompile(`(?i)default password|mustChangePassword`)
)

// Verdict is the classification result for a security event.
type Verdict struct {
	Level          string `json:"level"`          // "info", "warn", "critical"
	Classification string `json:"classification"` // "normal", "suspicious", "breach"
	Label          string `json:"label"`
}

// maxProbeDecodes bounds repeated percent-decoding so a deeply encoded scope
// cannot turn into unbounded regex work.
const maxProbeDecodes = 3

// lenientQueryUnescape is url.QueryUnescape that never fails: a '%' not
// followed by two hex digits is kept literally and '+' becomes a space.
func lenientQueryUnescape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '+':
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// probeVariants returns scope plus each successful decode pass, so malformed
// escapes (e.g. "%zz") and double encoding (e.g. "%2575nion") are both covered.
func probeVariants(scope string) []string {
	variants := []string{scope}
	cur := scope
	for i := 0; i < maxProbeDecodes; i++ {
		next := lenientQueryUnescape(cur)
		if next == cur {
			break
		}
		variants = append(variants, next)
		cur = next
	}
	return variants
}

// MatchProbe reports if a path or detail matches any known probe signature.
// It checks the raw scope and its percent-decoded variants so percent-encoded
// attacks (e.g. %20OR%201=1) cannot evade detection, even when the encoding is
// malformed or applied more than once.
func MatchProbe(scope string) (bool, string) {
	variants := probeVariants(scope)
	for _, sig := range ProbeSignatures {
		for _, v := range variants {
			if sig.Pattern.MatchString(v) {
				return true, sig.Label
			}
		}
	}
	return false, ""
}

// Classify scores a security event into normal, suspicious, or breach.
// Parity with serenhope classify() in securityLogRepo.js.
func Classify(e Entry) Verdict {
	isAuthFlow := authFlowRe.MatchString(e.Type)
	probeScope := strings.TrimSpace(e.Path + " " + e.Detail)
	if isAuthFlow {
		probeScope = e.Path
	}

	if match, label := MatchProbe(probeScope); match {
		return Verdict{Level: "critical", Classification: "breach", Label: label}
	}

	if e.Severity == "critical" {
		lbl := e.Detail
		if lbl == "" {
			lbl = "Security-critical action"
		}
		return Verdict{Level: "critical", Classification: "breach", Label: lbl}
	}

	if e.Type == "login_failed" || e.Status == 401 || e.Status == 403 {
		lbl := "Refused request"
		if e.Type == "login_failed" {
			lbl = "Failed sign-in"
		}
		return Verdict{Level: "warn", Classification: "suspicious", Label: lbl}
	}

	if e.Type == "login_default_password" || defaultPasswordRe.MatchString(e.Detail) {
		return Verdict{Level: "critical", Classification: "breach", Label: "Signed in with the published default password"}
	}

	if e.Type == "login_success" || e.Type == "apikey_login_success" {
		lbl := "Password sign-in"
		if e.Type == "apikey_login_success" {
			lbl = "Signed in with an API key"
		}
		return Verdict{Level: "info", Classification: "normal", Label: lbl}
	}

	if e.Type == "logout" || e.Type == "apikey_logout" {
		return Verdict{Level: "info", Classification: "normal", Label: "Signed out"}
	}

	if e.Type == "permission_denied" {
		return Verdict{Level: "warn", Classification: "suspicious", Label: "Refused request"}
	}

	if e.Type == "key_created" || e.Type == "key_deleted" || e.Type == "settings_changed" {
		lbl := e.Detail
		if lbl == "" {
			lbl = "Administrative change"
		}
		return Verdict{Level: "info", Classification: "normal", Label: lbl}
	}

	lbl := e.Detail
	if lbl == "" {
		lbl = e.Type
	}
	return Verdict{Level: "info", Classification: "normal", Label: lbl}
}
