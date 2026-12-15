package freemilk

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	APIBase        = "https://api.milq.ai"
	ChatBase       = "https://ai.milq.ai"
	GoogleTokenURL = "https://oauth2.googleapis.com/token"
	// Registrasi OAuth publik klien FreeMilk, disalin persis dari cli2api
	// constants.go v0.8.15. Redirect memakai custom scheme milik klien itu.
	GoogleClientID    = "311745113120-qptt8h4kcsb3p2tbd8bpg3n9etvjf3km.apps.googleusercontent.com"
	GoogleRedirectURI = "com.googleusercontent.apps.311745113120-qptt8h4kcsb3p2tbd8bpg3n9etvjf3km:/oauth2callback"
)

// ExchangeGoogle uses only the ID token returned for the FreeMilk client's
// OAuth registration. Google access and refresh tokens are never stored.
func (c Client) ExchangeGoogle(ctx context.Context, tokenURL string, form url.Values, device string) (Credential, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Credential{}, fmt.Errorf("prepare google exchange: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		return Credential{}, fmt.Errorf("google exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var result struct {
		Identity string `json:"id_token"`
	}
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 1<<20), &result); err != nil || result.Identity == "" {
		return Credential{}, errors.New("google identity unavailable")
	}
	payload := struct {
		Token string `json:"identity_token"`
	}{result.Identity}
	cred, err := c.tokens(ctx, "/auth/google", Credential{DeviceID: device}, payload)
	if err != nil {
		return Credential{}, fmt.Errorf("freemilk sign in: %w", err)
	}
	if profile, err := c.Profile(ctx, cred); err == nil {
		cred.UserID, cred.Email, cred.Name = profile.ID, profile.Email, profile.Name
	}
	return cred, nil
}
