// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"9routerx/proxy/internal/providers"
)

// NewStandardRefresher creates a refresher for a standard OAuth2 refresh_token grant.
func NewStandardRefresher(tokenURL, clientID, clientSecret string) Refresher {
	return func(ctx context.Context, p *Params) (*TokenResult, error) {
		vals := url.Values{
			"grant_type":    {"refresh_token"},
			"client_id":     {clientID},
			"refresh_token": {p.RefreshToken},
		}
		if clientSecret != "" {
			vals.Set("client_secret", clientSecret)
		}

		return doFormRefresh(ctx, p.Client, tokenURL, vals)
	}
}

// truncateBody caps an upstream body used in error messages so credentials
// echoed back by a token endpoint cannot leak into logs.
func truncateBody(b []byte) string {
	if len(b) > 200 {
		return string(b[:200])
	}
	return string(b)
}

// maxTokenBodyBytes caps a token endpoint response. The body is a small JSON
// document, and the endpoint is untrusted for it, so a peer streaming more is
// rejected rather than buffered.
const maxTokenBodyBytes = 1 << 20

// readTokenBody reads at most maxTokenBodyBytes, rejecting an oversized body
// instead of decoding a truncated one.
func readTokenBody(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, maxTokenBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxTokenBodyBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxTokenBodyBytes)
	}
	return raw, nil
}

// doFormRefresh performs a standard form-urlencoded POST to a token endpoint
// and returns the parsed TokenResult.
func doFormRefresh(ctx context.Context, client *http.Client, tokenURL string, vals url.Values) (*TokenResult, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", tokenURL, strings.NewReader(vals.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST: %w", err)
	}
	defer resp.Body.Close()

	body, err := readTokenBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// Truncate the body so a token endpoint that echoes the request
		// (including refresh_token/client_secret) cannot leak it into logs.
		return nil, &providers.OAuthRefreshError{Status: resp.StatusCode, Body: truncateBody(body)}
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token,omitempty"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope,omitempty"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if result.AccessToken == "" {
		return nil, fmt.Errorf("empty access token")
	}

	return &TokenResult{
		AccessToken:  result.AccessToken,
		RefreshToken: result.RefreshToken,
		ExpiresIn:    result.ExpiresIn,
		Scope:        result.Scope,
	}, nil
}
