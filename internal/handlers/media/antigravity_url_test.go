// 9RouterX — fork regression tests.
package media

import "testing"

// TestAntigravityGenerateContentURLNotDoubled pins the final media URL:
// exactly one /v1internal segment whether the stored baseUrl carries the
// legacy suffix or not, matching the chat lane.
func TestAntigravityGenerateContentURLNotDoubled(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		want    string
	}{
		{
			name:    "registry without suffix",
			baseURL: "https://daily-cloudcode-pa.googleapis.com",
			want:    "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
		},
		{
			name:    "stored baseUrl with legacy suffix",
			baseURL: "https://daily-cloudcode-pa.googleapis.com/v1internal",
			want:    "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
		},
		{
			name:    "stored baseUrl with legacy suffix and trailing slash",
			baseURL: "https://daily-cloudcode-pa.googleapis.com/v1internal/",
			want:    "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
		},
		{
			name:    "empty falls back to daily host",
			baseURL: "",
			want:    "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := antigravityGenerateContentURL(tt.baseURL); got != tt.want {
				t.Errorf("antigravityGenerateContentURL(%q) = %q, want %q", tt.baseURL, got, tt.want)
			}
		})
	}
}
