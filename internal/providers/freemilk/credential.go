// Package freemilk implements the account and catalog contracts described by
// caigee-cmd/cli2api at bdbb1a0b (MIT). See LICENSE in this directory.
package freemilk

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"time"
)

const CredentialFormat = "freemilk-oauth-v1"

type Credential struct {
	Format       string    `json:"format"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	DeviceID     string    `json:"device_id,omitempty"`
	UserID       string    `json:"user_id,omitempty"`
	Email        string    `json:"email,omitempty"`
	Name         string    `json:"name,omitempty"`
}

func (c Credential) NeedsRefresh(now time.Time) bool {
	if strings.TrimSpace(c.AccessToken) == "" {
		return strings.TrimSpace(c.RefreshToken) != ""
	}
	return !c.ExpiresAt.IsZero() && !now.Add(time.Minute).Before(c.ExpiresAt)
}

func (c *Credential) normalize() error {
	c.Format = CredentialFormat
	c.AccessToken = strings.TrimSpace(c.AccessToken)
	c.RefreshToken = strings.TrimSpace(c.RefreshToken)
	c.DeviceID = strings.TrimSpace(c.DeviceID)
	if c.AccessToken == "" && c.RefreshToken == "" {
		return errors.New("freemilk credentials missing")
	}
	return nil
}

func (c Credential) Encode() ([]byte, error) {
	if err := c.normalize(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("encode freemilk credential: %w", err)
	}
	return raw, nil
}

func DecodeCredential(raw []byte) (Credential, error) {
	var c Credential
	if err := json.Unmarshal(raw, &c); err != nil {
		return Credential{}, errors.New("invalid freemilk credential")
	}
	if err := c.normalize(); err != nil {
		return Credential{}, err
	}
	return c, nil
}
