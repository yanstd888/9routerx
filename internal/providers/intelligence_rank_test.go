// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import (
	"reflect"
	"testing"
)

// TestGetIntelligenceRankTopFive pins the head of the ported ranking table:
// rank 1 is the smartest model and every entry keeps its exact upstream rank.
func TestGetIntelligenceRankTopFive(t *testing.T) {
	tests := []struct {
		name  string
		model string
		want  int
	}{
		{name: "fable 5.2 is rank 1", model: "claude-fable-5.2", want: 1},
		{name: "gpt 6.3 astra is rank 2", model: "gpt-6.3-astra", want: 2},
		{name: "gemini 4 neon is rank 3", model: "gemini-4-neon", want: 3},
		{name: "opus 5.5 is rank 4", model: "claude-opus-5.5", want: 4},
		{name: "gemini 4 carbon is rank 5", model: "gemini-4-carbon", want: 5},
		{name: "provider prefix is ignored", model: "ag/claude-fable-5.2", want: 1},
		{name: "case is ignored", model: "CLAUDE-FABLE-5.2", want: 1},
		{name: "effort decoration is ignored", model: "claude-fable-5.2-max", want: 1},
		{name: "colon free suffix is ignored", model: "gemini-4-neon:free", want: 3},
		{name: "date decoration is stripped", model: "claude-fable-5.2-2026-12-14", want: 1},
		{name: "eight digit snapshot date is stripped", model: "cc/claude-haiku-4-5-20251001", want: 151},
		{name: "snapshot suffix is exact", model: "deepseek-v4.1-flash-1214", want: 25},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetIntelligenceRank(tt.model); got != tt.want {
				t.Errorf("GetIntelligenceRank(%q) = %d, want %d", tt.model, got, tt.want)
			}
		})
	}
}

// TestSortByIntelligenceTopFive pins the strongest-first order produced by the
// stable sort, with the unknown member kept behind every known one.
func TestSortByIntelligenceTopFive(t *testing.T) {
	tests := []struct {
		name  string
		input []string
		want  []string
	}{
		{
			name:  "top five strongest first",
			input: []string{"gemini-4-carbon", "claude-fable-5.2", "gemini-4-neon", "claude-opus-5.5", "gpt-6.3-astra"},
			want:  []string{"claude-fable-5.2", "gpt-6.3-astra", "gemini-4-neon", "claude-opus-5.5", "gemini-4-carbon"},
		},
		{
			name:  "unknown models last and stable",
			input: []string{"zzz/unknown-b", "gemini-4-carbon", "zzz/unknown-a", "claude-fable-5.2"},
			want:  []string{"claude-fable-5.2", "gemini-4-carbon", "zzz/unknown-b", "zzz/unknown-a"},
		},
		{
			name:  "tied ranks keep their relative order",
			input: []string{"gemini-4-carbon", "gemini-helium", "claude-fable-5.2"},
			want:  []string{"claude-fable-5.2", "gemini-4-carbon", "gemini-helium"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := append([]string(nil), tt.input...)
			got := SortByIntelligence(tt.input)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("SortByIntelligence(%v) = %v, want %v", tt.input, got, tt.want)
			}
			if !reflect.DeepEqual(tt.input, original) {
				t.Fatalf("SortByIntelligence mutated its input: got %v, want %v", tt.input, original)
			}
		})
	}
}

// TestGetIntelligenceRankUnknown pins the sentinel used for models absent from
// the ranking table, including empty and whitespace-only input.
func TestGetIntelligenceRankUnknown(t *testing.T) {
	tests := []struct {
		name  string
		model string
	}{
		{name: "empty", model: ""},
		{name: "whitespace", model: "   "},
		{name: "unlisted", model: "zzz/not-in-the-table"},
		{name: "provider-prefixed unknown", model: "oc/space-bunny-free"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetIntelligenceRank(tt.model); got != UnknownModelRank {
				t.Errorf("GetIntelligenceRank(%q) = %d, want %d", tt.model, got, UnknownModelRank)
			}
		})
	}
}
