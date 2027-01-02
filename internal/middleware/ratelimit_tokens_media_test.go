// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"strings"
	"testing"
)

// TestEstimatePromptTokensChargesMediaFlat pins that inline media is charged
// per block, not per base64 character: a 4 MB attachment must not read as a
// million text tokens.
func TestEstimatePromptTokensChargesMediaFlat(t *testing.T) {
	huge := strings.Repeat("A", 4<<20)
	bodies := map[string]string{
		"openai data url":         `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + huge + `"}}]}]}`,
		"anthropic base64 source": `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + huge + `"}}]}]}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			got := estimatePromptTokens([]byte(body))
			if got == 0 {
				t.Fatal("media request estimated as free")
			}
			if got > 2048 {
				t.Fatalf("estimatePromptTokens = %d, want a flat media charge, not one per base64 character", got)
			}
		})
	}
}
