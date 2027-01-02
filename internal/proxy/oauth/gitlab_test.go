// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// countingRoundTripper answers any token request and counts it, so a test can
// prove the refresher refused a URL before issuing a request.
type countingRoundTripper struct{ hits atomic.Int32 }

func (c *countingRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	c.hits.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(`{"access_token":"leaked","expires_in":3600}`)),
		Request:    r,
	}, nil
}

func TestGitlabRefreshUsesStoredInstanceAndClient(t *testing.T) {
	client := &http.Client{Transport: amazonQRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://gitlab.fixture.example/oauth/token" || r.Method != http.MethodPost {
			t.Errorf("unexpected refresh: %s %s", r.Method, r.URL)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("client_id") != "fixture-client" || r.Form.Get("client_secret") != "fixture-secret" || r.Form.Get("refresh_token") != "fixture-refresh" {
			t.Errorf("account-specific grant was lost: %v", r.Form)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"access_token":"new-access","refresh_token":"new-refresh","expires_in":3600}`))}, nil
	})}
	refresh := Get("gitlab")
	if refresh == nil {
		t.Fatal("GitLab refresher is not registered")
	}
	result, err := refresh(t.Context(), &Params{Client: client, Provider: "gitlab", RefreshToken: "fixture-refresh", ProviderSpecificData: map[string]string{"baseUrl": "https://gitlab.fixture.example", "clientId": "fixture-client", "clientSecret": "fixture-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.AccessToken != "new-access" || result.RefreshToken != "new-refresh" {
		t.Fatalf("result = %+v", result)
	}
}

// TestGitlabRefreshRefusesInternalInstanceURL pins the SSRF gate on the
// connection-supplied baseUrl: the token request carries the client secret and
// the refresh token, so a loopback/LAN target must be refused before any dial.
func TestGitlabRefreshRefusesInternalInstanceURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	transport := &countingRoundTripper{}
	refresh := Get("gitlab")
	if refresh == nil {
		t.Fatal("GitLab refresher is not registered")
	}
	_, err := refresh(t.Context(), &Params{
		Client:       &http.Client{Transport: transport},
		Provider:     "gitlab",
		RefreshToken: "fixture-refresh",
		ProviderSpecificData: map[string]string{
			"baseUrl": "https://127.0.0.1:8443", "clientId": "fixture-client", "clientSecret": "fixture-secret",
		},
	})
	if err == nil {
		t.Fatal("refresh accepted a loopback instance URL")
	}
	if n := transport.hits.Load(); n != 0 {
		t.Fatalf("loopback instance was dialed %d time(s)", n)
	}
}

// TestGitlabRefreshRefusesMetadataInstanceURL pins that the cloud metadata
// endpoint stays refused even when the operator opted into private networking.
func TestGitlabRefreshRefusesMetadataInstanceURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	transport := &countingRoundTripper{}
	refresh := Get("gitlab")
	if refresh == nil {
		t.Fatal("GitLab refresher is not registered")
	}
	_, err := refresh(t.Context(), &Params{
		Client:       &http.Client{Transport: transport},
		Provider:     "gitlab",
		RefreshToken: "fixture-refresh",
		ProviderSpecificData: map[string]string{
			"baseUrl": "https://169.254.169.254", "clientId": "fixture-client", "clientSecret": "fixture-secret",
		},
	})
	if err == nil {
		t.Fatal("refresh accepted a cloud metadata instance URL")
	}
	if n := transport.hits.Load(); n != 0 {
		t.Fatalf("metadata instance was dialed %d time(s)", n)
	}
}
