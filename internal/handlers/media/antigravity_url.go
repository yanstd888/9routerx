// 9RouterX — fork fix: media lanes share the chat lane's URL rule.
package media

import "strings"

// antigravityGenerateContentURL builds the Cloud Code generateContent URL
// for the Antigravity media lanes (image, STT, search). A stored
// per-connection baseUrl may still carry the /v1internal suffix the
// registry used to ship; the builder appends it itself, so strip it here
// or the URL doubles — the same rule the chat path applies in
// internal/proxy/gemini.go.
func antigravityGenerateContentURL(baseURL string) string {
	baseURL = strings.TrimRight(baseURL, "/")
	baseURL = strings.TrimSuffix(baseURL, "/v1internal")
	if baseURL == "" {
		baseURL = "https://daily-cloudcode-pa.googleapis.com"
	}
	return baseURL + "/v1internal:generateContent"
}
