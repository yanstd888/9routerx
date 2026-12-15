package freemilk

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Konstanta klien FreeMilk, port dari klien MIT cli2api (bdbb1a0b).
// Enam header identitas adalah kontrak klien yang diprobe 16 Des 2026:
// header lengkap sampai validasi token (401), UA saja ditolak gerbang (403).
const (
	ClientType = "phone_code"
	AppVersion = "2.4.0"
	UserAgent  = "FreeMilk/1179 CFNetwork/3860.600.21 Darwin/25.5.0"
)

type Client struct {
	HTTP    *http.Client
	BaseURL string
}

type Profile struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type Balance struct {
	InitialFreeBalance  float64 `json:"initial_free_balance"`
	PeriodicFreeBalance float64 `json:"periodic_free_balance"`
	SubscriptionBalance float64 `json:"subscription_balance"`
	PurchasedBalance    float64 `json:"purchased_balance"`
	DailyAllowance      float64 `json:"daily_allowance"`
	NextRefillAt        string  `json:"next_refill_at"`
}

type Model struct {
	ID        string `json:"id"`
	Mode      string `json:"mode"`
	Format    string `json:"api_format"`
	Reasoning bool   `json:"reasoning"`
}

func applyAccountHeaders(req *http.Request, device, access string) {
	h := req.Header
	h.Set("Accept", "application/json")
	h.Set("Accept-Language", "en-US,en;q=0.9")
	h.Set("User-Agent", UserAgent)
	h.Set("X-Client-Type", ClientType)
	h.Set("X-App-Version", AppVersion)
	if device != "" {
		h.Set("X-Device-Id", device)
	}
	if access != "" {
		h.Set("Authorization", "Bearer "+access)
	}
}

// Do limits an authorized request to its original endpoint and transport.
// The caller owns the body on success. Untrusted error text stays local.
func (c Client) Do(req *http.Request) (*http.Response, error) {
	if !Enabled() {
		return nil, ErrDisabled
	}
	client := *c.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("freemilk request: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, Classify(resp.StatusCode, nil)
	}
	return nil, Classify(resp.StatusCode, body)
}

func (c Client) account(ctx context.Context, path string, cred Credential, payload, out any) error {
	if !Enabled() {
		return ErrDisabled
	}
	var body io.Reader
	method := http.MethodGet
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return errors.New("freemilk: invalid request data")
		}
		body = bytes.NewReader(raw)
		method = http.MethodPost
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return fmt.Errorf("create freemilk request: %w", err)
	}
	applyAccountHeaders(req, cred.DeviceID, cred.AccessToken)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("freemilk %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.UnmarshalRead(io.LimitReader(resp.Body, 2<<20), out); err != nil {
		return errors.New("freemilk: invalid account response")
	}
	return nil
}

func (c Client) Refresh(ctx context.Context, cred Credential) (Credential, error) {
	if !Enabled() {
		return Credential{}, ErrDisabled
	}
	if strings.TrimSpace(cred.RefreshToken) == "" {
		return Credential{}, Classify(http.StatusUnauthorized, nil)
	}
	payload := struct {
		Token string `json:"refresh_token"`
	}{cred.RefreshToken}
	return c.tokens(ctx, "/auth/refresh", cred, payload)
}

func (c Client) tokens(ctx context.Context, path string, previous Credential, payload any) (Credential, error) {
	var token struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
	}
	if err := c.account(ctx, path, Credential{DeviceID: previous.DeviceID}, payload, &token); err != nil {
		return Credential{}, err
	}
	previous.Format = CredentialFormat
	previous.AccessToken = strings.TrimSpace(token.Access)
	if previous.AccessToken == "" {
		return Credential{}, errors.New("freemilk: missing access token")
	}
	if fresh := strings.TrimSpace(token.Refresh); fresh != "" {
		previous.RefreshToken = fresh
	}
	previous.ExpiresAt = time.Time{}
	if token.Expires > 0 {
		previous.ExpiresAt = time.Now().UTC().Add(time.Duration(token.Expires) * time.Second)
	}
	return previous, nil
}

func (c Client) Profile(ctx context.Context, cred Credential) (Profile, error) {
	var profile Profile
	err := c.account(ctx, "/auth/me", cred, nil, &profile)
	return profile, err
}

func (c Client) Balance(ctx context.Context, cred Credential) (Balance, error) {
	var balance Balance
	err := c.account(ctx, "/auth/me/balance", cred, nil, &balance)
	return balance, err
}

func (c Client) HostedCatalog(ctx context.Context, cred Credential) ([]Model, error) {
	var catalog struct {
		Models []struct {
			ID        string `json:"id"`
			Mode      string `json:"mode"`
			Format    string `json:"api_format"`
			Reasoning *bool  `json:"reasoning"`
		} `json:"models"`
	}
	if err := c.account(ctx, "/auth/models", cred, nil, &catalog); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(catalog.Models))
	for _, m := range catalog.Models {
		if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Mode) == "" || m.Format != "chat_completions" {
			continue
		}
		models = append(models, Model{ID: m.ID, Mode: m.Mode, Format: m.Format, Reasoning: m.Reasoning == nil || *m.Reasoning})
	}
	return models, nil
}
