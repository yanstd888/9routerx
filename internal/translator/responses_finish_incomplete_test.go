// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import "testing"

// A turn the output limit cut or a safety filter stopped is not a completed
// turn: finish_reason decides response.incomplete and its reason.
func TestTranslateOpenAIToResponses_FinishReasonMapsToIncomplete(t *testing.T) {
	cases := []struct {
		name       string
		finish     string
		wantEvent  string
		wantReason string
	}{
		{"length is max_output_tokens", "length", "response.incomplete", responsesIncompleteMaxOutputTokens},
		{"content_filter is content_filter", "content_filter", "response.incomplete", responsesIncompleteContentFilter},
		{"stop is a completion", "stop", "response.completed", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := respState()
			finish := tc.finish
			TranslateOpenAIToResponses(&OpenAIChunk{Choices: []OpenAIChoice{{
				Delta:        OpenAIDelta{Content: "hi"},
				FinishReason: &finish,
			}}}, s)
			events := FlushResponses(s)
			terminal := findEvent(t, events, tc.wantEvent)
			response := terminal["response"].(map[string]any)
			if tc.wantReason == "" {
				if details, ok := response["incomplete_details"]; ok && details != nil {
					t.Errorf("incomplete_details = %v on a complete turn", details)
				}
				return
			}
			details, ok := response["incomplete_details"].(map[string]any)
			if !ok {
				t.Fatalf("no incomplete_details on %s: %v", tc.wantEvent, response)
			}
			if details["reason"] != tc.wantReason {
				t.Errorf("incomplete_details.reason = %v, want %v", details["reason"], tc.wantReason)
			}
		})
	}
}
