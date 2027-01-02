package oauth

import (
	"crypto/rand"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/providers/freemilk"
)

var freeMilkHTTP = &http.Client{Timeout: 20 * time.Second}

type freeMilkLogin struct {
	client                       freemilk.Client
	clientID, redirect, tokenURL string
}

// Login memakai registrasi OAuth publik klien FreeMilk (port cli2api MIT),
// bukan registrasi aplikasi lain.
func configuredFreeMilkLogin(w http.ResponseWriter) (freeMilkLogin, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !freemilk.Enabled() {
		handlerutil.WriteJSONErrorCode(w, 403, "freemilk_disabled", freemilk.ErrDisabled.Error())
		return freeMilkLogin{}, false
	}
	return freeMilkLogin{
		client:   freemilk.Client{HTTP: freeMilkHTTP, BaseURL: freemilk.APIBase},
		clientID: freemilk.GoogleClientID,
		redirect: freemilk.GoogleRedirectURI,
		tokenURL: freemilk.GoogleTokenURL,
	}, true
}

func (h *OAuthHandler) HandleFreeMilkAuthorize(w http.ResponseWriter, r *http.Request) {
	if login, ok := configuredFreeMilkLogin(w); ok {
		login.authorize(w)
	}
}

func (login freeMilkLogin) authorize(w http.ResponseWriter) {
	var seed [32]byte
	if _, err := rand.Read(seed[:]); err != nil {
		handlerutil.WriteJSONError(w, 500, "Gagal memulai login.")
		return
	}
	verifier := base64.RawURLEncoding.EncodeToString(seed[:])
	state, err := randomUUID()
	if err != nil {
		handlerutil.WriteJSONError(w, 500, "Gagal memulai login.")
		return
	}
	device, err := randomUUID()
	if err != nil {
		handlerutil.WriteJSONError(w, 500, "Gagal memulai login.")
		return
	}
	params := url.Values{
		"client_id": {login.clientID}, "redirect_uri": {login.redirect},
		"response_type": {"code"}, "scope": {"openid email profile"}, "state": {state},
		"code_challenge": {sha256Base64(verifier)}, "code_challenge_method": {"S256"},
		"access_type": {"offline"}, "prompt": {"select_account"},
	}
	rememberIssuedPKCE("freemilk/"+state, sha256Base64(verifier+"/"+device))
	handlerutil.WriteJSON(w, http.StatusOK, map[string]string{
		"url": "https://accounts.google.com/o/oauth2/v2/auth?" + params.Encode(), "state": state, "deviceId": device, "codeVerifier": verifier,
	})
}

func parseFreeMilkCallback(raw, redirect, state string) (string, error) {
	invalid := errors.New("URL pengalihan atau state tidak valid")
	base, fragment, _ := strings.Cut(strings.TrimSpace(raw), "#")
	target, query, _ := strings.Cut(base, "?")
	if target != redirect || state == "" {
		return "", invalid
	}
	values, err := url.ParseQuery(query + "&" + strings.TrimPrefix(fragment, "?"))
	if err != nil || values.Has("error") || len(values["state"]) != 1 || values.Get("state") != state || len(values["code"]) != 1 {
		return "", invalid
	}
	code := strings.TrimSpace(values.Get("code"))
	if code == "" {
		return "", invalid
	}
	return code, nil
}

func (h *OAuthHandler) HandleFreeMilkExchange(w http.ResponseWriter, r *http.Request) {
	if login, ok := configuredFreeMilkLogin(w); ok {
		login.exchange(h, w, r)
	}
}

func (login freeMilkLogin) exchange(h *OAuthHandler, w http.ResponseWriter, r *http.Request) {
	var body struct {
		Callback string `json:"callbackUrl"`
		Verifier string `json:"codeVerifier"`
		State    string `json:"state"`
		Device   string `json:"deviceId"`
		Name     string `json:"name"`
	}
	if err := json.UnmarshalRead(http.MaxBytesReader(w, r.Body, 64<<10), &body); err != nil {
		handlerutil.WriteJSONError(w, 400, "Data login tidak valid.")
		return
	}
	code, err := parseFreeMilkCallback(body.Callback, login.redirect, body.State)
	if err != nil || !claimIssuedPKCE("freemilk/"+body.State, sha256Base64(body.Verifier+"/"+body.Device)) {
		handlerutil.WriteJSONError(w, 400, "URL pengalihan atau sesi login tidak valid. Mulai login kembali.")
		return
	}
	form := url.Values{"client_id": {login.clientID}, "code": {code}, "code_verifier": {body.Verifier}, "grant_type": {"authorization_code"}, "redirect_uri": {login.redirect}}
	cred, err := login.client.ExchangeGoogle(r.Context(), login.tokenURL, form, body.Device)
	if err != nil {
		var upstream *freemilk.UpstreamError
		if errors.As(err, &upstream) {
			handlerutil.WriteJSONError(w, upstream.Status, upstream.Message)
			return
		}
		handlerutil.WriteJSONError(w, 502, "Login FreeMilk gagal.")
		return
	}
	name := connectionDisplayName("freemilk", body.Name, cred.Email, cred.Name)
	id := "freemilk-" + shortHash(firstNonEmpty(cred.RefreshToken, cred.AccessToken))
	if err := h.saveFreeMilk(id, name, cred); err != nil {
		handlerutil.WriteJSONError(w, 500, "Gagal menyimpan koneksi FreeMilk.")
		return
	}
	handlerutil.WriteJSON(w, 200, map[string]string{"status": "authorized", "id": id, "connectionId": id, "provider": "freemilk", "name": name, "email": cred.Email})
}

func (h *OAuthHandler) saveFreeMilk(id, name string, cred freemilk.Credential) error {
	data := map[string]any{"apiKey": cred.AccessToken, "accessToken": cred.AccessToken, "refreshToken": cred.RefreshToken,
		"providerSpecificData": map[string]string{"authMethod": "oauth", "deviceId": cred.DeviceID}}
	if cred.Email != "" {
		data["email"] = cred.Email
	}
	if !cred.ExpiresAt.IsZero() {
		data["expiresAt"] = cred.ExpiresAt.Format(time.RFC3339)
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode freemilk account: %w", err)
	}
	existing, err := h.Repo.GetProviderConnectionByID(id)
	if err != nil {
		return fmt.Errorf("look up freemilk account: %w", err)
	}
	if existing == nil {
		return h.Repo.CreateProviderConnectionFull(id, "freemilk", "oauth", name, nil, string(encoded))
	}
	if existing.Provider != "freemilk" {
		return errors.New("conflicting connection provider")
	}
	return h.Repo.ReplaceProviderConnectionPayload(id, name, string(encoded))
}
