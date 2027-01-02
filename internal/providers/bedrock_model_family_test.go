package providers

import "testing"

func TestBedrockModelFamily(t *testing.T) {
	tests := []struct {
		name       string
		providerID string
		model      string
		wantOK     bool
	}{
		{"bare anthropic id", "bedrock", "anthropic.claude-3-5-sonnet-20240620-v1:0", true},
		{"bare xai id", "bedrock-xai", "xai.grok-4", true},
		{"regional anthropic profile", "bedrock", "us.anthropic.claude-sonnet-5", true},
		{"global xai profile", "bedrock-xai", "global.xai.grok-4.6", true},
		{"xai id on anthropic provider", "bedrock", "xai.grok-4", false},
		{"anthropic id on xai provider", "bedrock-xai", "us.anthropic.claude-sonnet-5", false},
		{"unrelated provider accepts anything", "bedrock-other", "whatever", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, hint := BedrockModelFamily(tt.providerID, tt.model)
			if ok != tt.wantOK {
				t.Errorf("BedrockModelFamily(%q, %q) ok = %v, want %v (hint %q)",
					tt.providerID, tt.model, ok, tt.wantOK, hint)
			}
		})
	}
}
