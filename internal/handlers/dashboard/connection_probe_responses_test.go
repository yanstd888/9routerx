// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"strings"
	"testing"
)

// An openai-compatible node with apiType "responses" must be probed with
// POST /responses (the OpenAI Responses API shape), not GET /models.
// The /models endpoint is optional on Responses-only gateways and a 2xx
// there says nothing about whether /responses accepts a valid key.
func TestTestConnection_OpenAICompatibleResponsesNode(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()

	const id = "openai-compatible-responses-probe1"
	data := `{"apiKey":"sk-live","providerSpecificData":{"baseUrl":"https://node.example.com/v1","apiType":"responses"}}`
	if err := repo.CreateProviderConnectionFull(id, id, "apikey", "Node", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}

	var gotURL string
	var gotMethod string
	stubProbeDo(t, func(method, rawURL string) (int, []byte) {
		gotURL = rawURL
		gotMethod = method
		return http.StatusOK, []byte(`{"id":"resp_1","output":[]}`)
	})

	status, body := postTestConnection(t, repo, id)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST (Responses API probe)", gotMethod)
	}
	if gotURL != "https://node.example.com/v1/responses" {
		t.Errorf("probed %q, want the /responses endpoint", gotURL)
	}
}

// A rejected key on a Responses node must still fail, and the probe must
// accept 400/404 as proof the key itself was accepted (model-or-endpoint
// fault, not a key fault) — same contract as the Anthropic probe.
func TestTestConnection_OpenAICompatibleResponsesNodeBadKey(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()

	const id = "openai-compatible-responses-probe2"
	data := `{"apiKey":"sk-bad","providerSpecificData":{"baseUrl":"https://node.example.com/v1","apiType":"responses"}}`
	if err := repo.CreateProviderConnectionFull(id, id, "apikey", "Node", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	stubProbeDo(t, func(string, string) (int, []byte) { return http.StatusUnauthorized, nil })

	_, body := postTestConnection(t, repo, id)
	if body["valid"] != false || body["error"] != "Invalid API key or base URL" {
		t.Errorf("expected invalid key result, got %v", body)
	}
}

// A 404 from /responses still proves the key was accepted: an endpoint that
// is not live is not a credential fault. (400 on a missing model, 404 on a
// missing endpoint — both pass, only 401/403 are key faults.)
func TestTestConnection_OpenAICompatibleResponsesNode404Passes(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()

	const id = "openai-compatible-responses-probe3"
	data := `{"apiKey":"sk-live","providerSpecificData":{"baseUrl":"https://node.example.com/v1","apiType":"responses"}}`
	if err := repo.CreateProviderConnectionFull(id, id, "apikey", "Node", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	stubProbeDo(t, func(string, string) (int, []byte) { return http.StatusNotFound, nil })

	_, body := postTestConnection(t, repo, id)
	if body["valid"] != true {
		t.Errorf("404 should pass (key accepted), got %v", body)
	}
}

// The probe URL suffix logic: a base URL already ending in /responses must
// not double up.
func TestTestConnection_OpenAICompatibleResponsesNodeURLSuffix(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()

	const id = "openai-compatible-responses-probe4"
	data := `{"apiKey":"sk-live","providerSpecificData":{"baseUrl":"https://node.example.com/v1/responses","apiType":"responses"}}`
	if err := repo.CreateProviderConnectionFull(id, id, "apikey", "Node", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}

	var gotURL string
	stubProbeDo(t, func(method, rawURL string) (int, []byte) {
		gotURL = rawURL
		return http.StatusOK, []byte(`{"id":"resp_1"}`)
	})

	postTestConnection(t, repo, id)
	if !strings.HasSuffix(gotURL, "/responses") || strings.HasSuffix(gotURL, "/responses/responses") {
		t.Errorf("probed %q, want a single /responses suffix", gotURL)
	}
}
