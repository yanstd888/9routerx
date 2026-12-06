// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package auth

import (
	"testing"
	"time"
)

// TestVerify_MissingExpFailsClosed pins the F-J3 fix: a token whose exp claim is
// absent or zero must NOT validate as a forever-valid session. The old guard
// `claims.Exp > 0 &&` let an exp==0 token through.
func TestVerify_MissingExpFailsClosed(t *testing.T) {
	secret := "test-secret"
	tok, _ := signClaims(secret, SessionClaims{Authenticated: true, Exp: 0, Iat: time.Now().Unix()})
	if Verify(tok, secret) {
		t.Fatal("Verify accepted a token with exp==0; must fail closed")
	}
}

// TestVerify_ExpiredTokenRejected pins the normal expiry path: a token whose exp
// is in the past is rejected.
func TestVerify_ExpiredTokenRejected(t *testing.T) {
	secret := "test-secret"
	past := time.Now().Add(-2 * time.Hour)
	tok, _ := signClaims(secret, SessionClaims{Authenticated: true, Exp: past.Add(time.Hour).Unix(), Iat: past.Unix()})
	if Verify(tok, secret) {
		t.Fatal("Verify accepted an expired token")
	}
}

// TestVerify_ValidTokenAccepted pins that a healthy, non-expired, authenticated
// token still validates — the fix must not break the happy path.
func TestVerify_ValidTokenAccepted(t *testing.T) {
	now := time.Now()
	tok, _ := signClaims("test-secret", SessionClaims{Authenticated: true, Exp: now.Add(time.Hour).Unix(), Iat: now.Unix()})
	if !Verify(tok, "test-secret") {
		t.Fatal("Verify rejected a valid, non-expired, authenticated token")
	}
}
