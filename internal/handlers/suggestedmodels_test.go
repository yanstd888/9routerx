// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestSuggestedModelsVercelFree covers the Vercel AI Gateway free-tier filter.
// The feed is the real /v1/models shape, which differs from openrouter's in the
// two fields this filter reads: the price keys are input/output rather than
// prompt/completion, and the window is context_window rather than
// context_length. The four baseten/convai rows are the live evaluation tier —
// zero-priced at 8k–16k context — and are exactly what the 200k floor exists
// to exclude.
func TestSuggestedModelsVercelFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "node" {
			t.Errorf("catalogue User-Agent = %q, want node", r.UserAgent())
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"object":"list","data":[
			{"id":"nvidia/nemotron-3.5-lightning-free","name":"Nemotron 3.5 Lightning","context_window":1000000,"pricing":{"input":"0","output":"0"}},
			{"id":"poolside/laguna-s-2.1-free","name":"Laguna S 2.1","context_window":256000,"pricing":{"input":"0","output":"0"}},
			{"id":"reflection/beam","name":"Beam 1.0","context_window":1048576,"pricing":{"input":"0","output":"0"}},
			{"id":"stealth/glyph-cluster","name":"Glyph Cluster","context_window":256000,"pricing":{"input":"0","output":"0"}},
			{"id":"baseten/elephant-1","name":"Elephant 1","context_window":16384,"pricing":{"input":"0","output":"0"}},
			{"id":"convaiinnovations/laya","name":"Laya","context_window":8192,"pricing":{"input":"0","output":"0"}},
			{"id":"openai/gpt-5.5","name":"GPT-5.5","context_window":400000,"pricing":{"input":"0.0000012","output":"0.0000096"}},
			{"id":"anthropic/claude-sonnet-5","name":"Claude Sonnet 5","context_window":1000000,"pricing":{"input":"0.000003","output":"0.000015"}}
		]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=vercel-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	want := []string{
		"nvidia/nemotron-3.5-lightning-free",
		"poolside/laguna-s-2.1-free",
		"reflection/beam",
		"stealth/glyph-cluster",
	}
	got := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		got = append(got, m.ID)
	}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
	// The window is read from context_window, not context_length: beam is the
	// widest row and proves the field name is the one this filter reads.
	if out.Data[2].ContextLength == nil || *out.Data[2].ContextLength != 1048576 {
		t.Fatalf("expected beam contextLength 1048576, got %v", out.Data[2].ContextLength)
	}
}

// TestSuggestedModelsCommandCodeFree covers the Command Code free-tier filter.
// The feed is the real /provider/v1/models shape: a flat `data` array whose
// entries carry `context_length` but no pricing block, so the ":free"/"-free"
// id suffix is the only signal. beam:free is the one the operator noticed
// missing; the paid minimax rows prove the filter is not a passthrough.
func TestSuggestedModelsCommandCodeFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"object":"list","data":[
			{"id":"reflection/beam:free","name":"Beam 1.0","context_length":1048576,"supported_endpoints":["/chat/completions"]},
			{"id":"stealth/glyph-cluster:free","name":"Glyph Cluster","context_length":262144},
			{"id":"poolside/laguna-s-2.1-free","name":"Laguna S 2.1","context_length":262144},
			{"id":"minimax/minimax-m3.1-flash","name":"MiniMax M3.1 Flash","context_length":1000000},
			{"id":"MiniMaxAI/MiniMax-M3","name":"MiniMax M3","context_length":1000000},
			{"id":"claude-sonnet-5-5","name":"Claude Sonnet 5.5","context_length":1000000}
		]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=commandcode-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	want := []string{"poolside/laguna-s-2.1-free", "reflection/beam:free", "stealth/glyph-cluster:free"}
	got := make([]string, 0, len(out.Data))
	for _, m := range out.Data {
		got = append(got, m.ID)
	}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
	// Sorted by id, so the second row carries beam's context window.
	if out.Data[1].ContextLength == nil || *out.Data[1].ContextLength != 1048576 {
		t.Fatalf("expected beam contextLength 1048576, got %v", out.Data[1].ContextLength)
	}
}

func TestSuggestedModelsOpencodeFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[
			{"id":"muse-spark-free"},
			{"id":"big-pickle"},
			{"id":"deepseek-v4-flash-free"},
			{"id":"gpt-paid"}
		]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=opencode-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	ids := map[string]bool{}
	for _, m := range out.Data {
		ids[m.ID] = true
	}
	if !ids["muse-spark-free"] || !ids["big-pickle"] {
		t.Fatalf("expected free models, got %v", out.Data)
	}
	if ids["deepseek-v4-flash-free"] || ids["gpt-paid"] {
		t.Fatalf("dead/paid models should be filtered, got %v", out.Data)
	}
}

func TestSuggestedModelsOpenRouterFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[
			{"id":"a-free","name":"A","pricing":{"prompt":"0","completion":"0"},"context_length":250000},
			{"id":"b-paid","name":"B","pricing":{"prompt":"0.01","completion":"0"},"context_length":300000},
			{"id":"c-short","name":"C","pricing":{"prompt":"0","completion":"0"},"context_length":32000}
		]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=openrouter-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if len(out.Data) != 1 || out.Data[0].ID != "a-free" {
		t.Fatalf("expected only a-free, got %v", out.Data)
	}
	if out.Data[0].ContextLength == nil || *out.Data[0].ContextLength != 250000 {
		t.Fatalf("expected contextLength 250000, got %v", out.Data[0])
	}
}

// The url parameter is caller-controlled; with the operator's private-network
// opt-in off, a loopback feed must not be fetched at all.
func TestSuggestedModelsFeedURLIsGuarded(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits int
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"id":"a-free","pricing":{"prompt":"0","completion":"0"},"context_length":250000}]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=openrouter-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if hits != 0 {
		t.Fatalf("loopback feed was fetched %d times", hits)
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Data) != 0 {
		t.Fatalf("expected empty data, got %s (%v)", rec.Body.String(), err)
	}
}

func TestSuggestedModelsBadRequests(t *testing.T) {
	for _, target := range []string{
		"/api/providers/suggested-models",
		"/api/providers/suggested-models?url=http://x&type=nope",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		HandleSuggestedModels(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", target, rec.Code)
		}
	}

	// Unreachable feed → 200 with empty data (upstream parity).
	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url=http://127.0.0.1:1/nope&type=mimo-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unreachable feed: expected 200, got %d", rec.Code)
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if out.Data == nil || len(out.Data) != 0 {
		t.Fatalf("expected empty data, got %v", out.Data)
	}
}

func TestSuggestedModelsNousFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[
			{"id":"vendor/free-chat","name":"Free Chat","context_length":262144,"pricing":{"prompt":"0","completion":"0"},"architecture":{"output_modalities":["text"]}},
			{"id":"vendor/paid-chat","context_length":262144,"pricing":{"prompt":"0.01","completion":"0"},"architecture":{"output_modalities":["text"]}},
			{"id":"vendor/short-chat","context_length":131072,"pricing":{"prompt":"0","completion":"0"},"architecture":{"output_modalities":["text"]}},
			{"id":"vendor/embedding","context_length":262144,"pricing":{"prompt":"0","completion":"0"},"architecture":{"output_modalities":["embeddings"]}}
		]}`))
	}))
	defer feed.Close()

	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=nous-free", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if len(out.Data) != 1 || out.Data[0].ID != "vendor/free-chat" {
		t.Fatalf("expected only vendor/free-chat, got %v", out.Data)
	}
	if out.Data[0].ContextLength == nil || *out.Data[0].ContextLength != 262144 {
		t.Fatalf("expected contextLength 262144, got %v", out.Data[0])
	}
}

// TestSuggestedModelsFreepiFree pins X-1: the freepi registry ships a
// ModelsFetcher of Type "freepi" pointing at /client-version, but
// HandleSuggestedModels had no case for it, so the dashboard's freepi
// "suggested models" silently returned []. The live shape is
// {min,latest,default_model,models:[{id,free},...]}; only the free==true rows
// belong in the free lane, and a payload with no models array fails soft to an
// empty list rather than a 400.
func TestSuggestedModelsFreepiFree(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"min":"1.0.0","latest":"1.4.2","default_model":"gpt-5.4",
			"models":[
				{"id":"gpt-5.4","free":true},
				{"id":"claude-sonnet-4.5","free":true},
				{"id":"gpt-5.4-pro","free":false},
				{"id":"gemini-3-pro","free":false}
			]}`))
	}))
	defer feed.Close()
	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=freepi", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	var got []string
	for _, m := range out.Data {
		got = append(got, m.ID)
	}
	want := []string{"gpt-5.4", "claude-sonnet-4.5"}
	if len(got) != len(want) {
		t.Fatalf("freepi free models = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("freepi free models[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

// TestSuggestedModelsFreepiNoModelsFailsSoft pins the fail-soft half of X-1: a
// client-version payload without a models array (or with models:null) yields an
// empty list, not an error.
func TestSuggestedModelsFreepiNoModelsFailsSoft(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"min":"1.0.0","latest":"1.4.2","default_model":"gpt-5.4","models":null}`))
	}))
	defer feed.Close()
	req := httptest.NewRequest(http.MethodGet,
		"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL)+"&type=freepi", nil)
	rec := httptest.NewRecorder()
	HandleSuggestedModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data []suggestedModel `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if len(out.Data) != 0 {
		t.Errorf("models:null produced %d rows, want 0", len(out.Data))
	}
}

// TestSuggestedModelsRedirectIsGuarded pins triage 203: the URL guard judged
// only the first URL, and behind an egress proxy the dialer sees only the
// proxy's address, so a 302 Location pointed the fetch at an internal target
// unchecked. Every hop must pass the same guards as the initial URL.
func TestSuggestedModelsRedirectIsGuarded(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")

	var targetHits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[]}`))
	}))
	defer target.Close()

	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metadata" {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		// Loopback is permitted above, so the dialer would follow this hop;
		// only the URL guard (embedded credentials) refuses it. Without the
		// CheckRedirect hook the target below is fetched.
		http.Redirect(w, r, strings.Replace(target.URL, "http://", "http://user:pass@", 1)+"/", http.StatusFound)
	}))
	defer feed.Close()

	for _, tc := range []struct{ name, path string }{
		{"metadata", "/metadata"},
		{"credentials", "/feed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet,
				"/api/providers/suggested-models?url="+url.QueryEscape(feed.URL+tc.path)+"&type=opencode-free", nil)
			rec := httptest.NewRecorder()
			HandleSuggestedModels(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			var out struct {
				Data []suggestedModel `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Data) != 0 {
				t.Fatalf("expected empty data, got %s (%v)", rec.Body.String(), err)
			}
		})
	}
	if targetHits != 0 {
		t.Fatalf("redirect target fetched %d times, want 0", targetHits)
	}
}
