// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package pricing

import "testing"

// TestPatternPricingDoesNotShadowFullSizeModels pins that the mini globs stay
// narrow: a dated full-size id must not be billed at the mini rate.
func TestPatternPricingDoesNotShadowFullSizeModels(t *testing.T) {
	tests := []struct {
		model     string
		input     float64
		output    float64
		reasoning float64
	}{
		{model: "gpt-4o-2024-08-06", input: 2.5, output: 10, reasoning: 15},
		{model: "gpt-4o-mini-2024-07-18", input: 0.15, output: 0.6, reasoning: 0.9},
		{model: "o1-preview", input: 15, output: 60, reasoning: 90},
		{model: "o1-mini", input: 3, output: 12, reasoning: 18},
	}
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			p, ok := GetPricingForModel("x", tt.model)
			if !ok {
				t.Fatalf("%s is not priced", tt.model)
			}
			if p.InputPer1M != tt.input || p.OutputPer1M != tt.output || p.ReasoningPer1M != tt.reasoning {
				t.Errorf("pricing = %v/%v/%v, want %v/%v/%v", p.InputPer1M, p.OutputPer1M, p.ReasoningPer1M, tt.input, tt.output, tt.reasoning)
			}
		})
	}
}
