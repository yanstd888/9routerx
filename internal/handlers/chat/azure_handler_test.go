// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/providers"
	"9routerx/proxy/internal/proxy/executor"
)

func TestForwardAzureRequest_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "sk-azure" {
			t.Errorf("expected api-key header, got %q", r.Header.Get("api-key"))
		}
		if !strings.Contains(r.URL.String(), "deployments/gpt-4/chat/completions") {
			t.Errorf("expected deployments path, got %s", r.URL.String())
		}
		if !strings.Contains(r.URL.String(), "api-version=2024-10-01-preview") {
			t.Errorf("expected api-version, got %s", r.URL.String())
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"test","choices":[{"message":{"content":"azure ok"}}],"usage":{}}`))
	}))
	defer srv.Close()

	cfg := &providers.ProviderConfig{}
	body := []byte(`{"model":"gpt-4","messages":[{"role":"user","content":"hi"}]}`)
	rec := httptest.NewRecorder()

	t.Setenv("AZURE_ENDPOINT", srv.URL)
	t.Setenv("AZURE_DEPLOYMENT", "gpt-4")
	t.Setenv("AZURE_API_VERSION", "2024-10-01-preview")

	err := executor.ForwardAzure(rec, &executor.Request{
		Client:   srv.Client(),
		Config:   cfg,
		APIKey:   "sk-azure",
		Body:     body,
		IsStream: false,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "azure ok") {
		t.Errorf("expected content in response, got %s", rec.Body.String())
	}
}

func TestForwardAzureRequest_Stream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("expected SSE accept header")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	cfg := &providers.ProviderConfig{}
	body := []byte(`{"model":"gpt-4","messages":[]}`)
	rec := httptest.NewRecorder()

	t.Setenv("AZURE_ENDPOINT", srv.URL)

	err := executor.ForwardAzure(rec, &executor.Request{
		Client:   srv.Client(),
		Config:   cfg,
		APIKey:   "sk-azure",
		Body:     body,
		IsStream: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "hi") {
		t.Errorf("expected stream content, got %s", rec.Body.String())
	}
}

// TestForwardAzureRequest_RejectsModelPathInjection proves the client-chosen
// model id is one escaped path segment, not URL syntax (F-06bd8f3b71).
//
// With AZURE_DEPLOYMENT unset the model is the deployment, and it is
// interpolated into the URL while the operator's Azure api-key header is
// attached. A traversal id must be refused, and a '/', '?' or '#' must not
// become extra segments or an injected query.
func TestForwardAzureRequest_RejectsModelPathInjection(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.RequestURI
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"test","choices":[{"message":{"content":"ok"}}],"usage":{}}`))
	}))
	defer srv.Close()

	t.Setenv("AZURE_ENDPOINT", srv.URL)
	t.Setenv("AZURE_DEPLOYMENT", "")
	forward := func(model string) error {
		return executor.ForwardAzure(httptest.NewRecorder(), &executor.Request{
			Client: srv.Client(),
			Config: &providers.ProviderConfig{},
			APIKey: "sk-azure",
			Body:   []byte(`{"model":"` + model + `","messages":[]}`),
		})
	}

	// A bare traversal segment is refused before anything is dialed.
	err := forward("..")
	var ue *upstreamError
	if err == nil || !errors.As(err, &ue) || ue.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("ForwardAzure(model %q) error = %v, want a 422 upstream error", "..", err)
	}

	// Separators stay inside the segment, so the only query is api-version.
	gotURI = ""
	if err := forward("../other/deployment?x=1"); err != nil {
		t.Fatalf("ForwardAzure(escaped model) error = %v", err)
	}
	if !strings.Contains(gotURI, "deployments/..%2Fother%2Fdeployment%3Fx=1/chat/completions") {
		t.Errorf("deployment was not one escaped segment: %q", gotURI)
	}
	if strings.Contains(gotURI, "?x=1") {
		t.Errorf("model id injected a query: %q", gotURI)
	}
}

func TestForwardAzureRequest_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()

	cfg := &providers.ProviderConfig{}
	body := []byte(`{"model":"x","messages":[]}`)
	rec := httptest.NewRecorder()

	t.Setenv("AZURE_ENDPOINT", srv.URL)

	err := executor.ForwardAzure(rec, &executor.Request{
		Client:   srv.Client(),
		Config:   cfg,
		APIKey:   "bad-key",
		Body:     body,
		IsStream: false,
	})
	if err == nil {
		t.Fatal("expected error for 401")
	}
	var ue *upstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("expected *upstreamError, got %T", err)
	}
	if ue.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", ue.StatusCode)
	}
}
