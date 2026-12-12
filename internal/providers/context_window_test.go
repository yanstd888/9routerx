package providers

import "testing"

// The context guard resolves windows through this helper; pin the
// provider-qualified rows so a refactor back to the basename-only lookup
// re-introduces the glm-5.4 skip regression the guard used to have.
func TestProviderContextWindowResolvesProviderQualifiedRows(t *testing.T) {
	if got := ProviderContextWindow("zcode", "glm-5.4"); got != 1000000 {
		t.Errorf("zcode/glm-5.4 window = %d, want 1000000 (provider-qualified row)", got)
	}
	if got := ProviderContextWindow("zcode", "glm-5.3"); got != 1000000 {
		t.Errorf("zcode/glm-5.3 window = %d, want 1000000 (providerCapabilities row)", got)
	}
	if got := ProviderContextWindow("", "gpt-4o"); got != 128000 {
		t.Errorf("gpt-4o window = %d, want 128000 (substring table)", got)
	}
}
