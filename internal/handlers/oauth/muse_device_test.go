// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package oauth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMusePendingMintGet_roundtrip(t *testing.T) {
	const code = "test-device-code-roundtrip"
	musePendingMints.Delete(code)
	musePendingMints.Store(code, musePendingMint{accountToken: "tok123", createdAt: time.Now()})
	defer musePendingMints.Delete(code)

	pm, ok := musePendingMintGet(code)
	if !ok {
		t.Fatal("expected stored entry to be found")
	}
	if pm.accountToken != "tok123" {
		t.Fatalf("expected accountToken tok123, got %q", pm.accountToken)
	}
}

func TestMusePendingMintGet_expired(t *testing.T) {
	const code = "test-device-code-expired"
	musePendingMints.Store(code, musePendingMint{
		accountToken: "tok",
		createdAt:    time.Now().Add(-musePendingMintTTL - time.Minute),
	})

	if _, ok := musePendingMintGet(code); ok {
		t.Fatal("expected expired entry to be dropped")
	}
	if _, ok := musePendingMints.Load(code); ok {
		t.Fatal("expected expired entry to be deleted on read")
	}
}

func TestMusePendingMintGet_missing(t *testing.T) {
	if _, ok := musePendingMintGet("test-device-code-no-such"); ok {
		t.Fatal("expected miss for unknown code")
	}
}

func TestMusePendingMintClaim_oneMintAtCap(t *testing.T) {
	const code = "test-device-code-claim-cap"
	musePendingMints.Store(code, musePendingMint{
		accountToken: "tok",
		mintTries:    musePendingMintMaxTries - 1,
		createdAt:    time.Now(),
	})
	defer musePendingMints.Delete(code)

	var wg sync.WaitGroup
	var claimed atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := musePendingMintClaim(code, "tok", true); ok {
				claimed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := claimed.Load(); got != 1 {
		t.Fatalf("expected exactly one mint claim at the retry cap, got %d", got)
	}
}

func TestMusePendingMintClaim_noResurrect(t *testing.T) {
	const code = "test-device-code-no-resurrect"
	musePendingMints.Delete(code)
	defer musePendingMints.Delete(code)

	// A poll reusing a remembered token must not recreate an entry another
	// poll already deleted (exhausted or expired).
	if _, ok := musePendingMintClaim(code, "tok", true); ok {
		t.Fatal("expected a reused-token claim against a deleted entry to be refused")
	}
	if _, ok := musePendingMints.Load(code); ok {
		t.Fatal("expected no entry to be stored")
	}
}

func TestMusePendingMintClaim_countsFreshExchange(t *testing.T) {
	const code = "test-device-code-claim-fresh"
	musePendingMints.Delete(code)
	defer musePendingMints.Delete(code)

	pm, ok := musePendingMintClaim(code, "tok", false)
	if !ok || pm.mintTries != 1 {
		t.Fatalf("expected first claim with 1 try, got %+v ok=%v", pm, ok)
	}
	next, ok := musePendingMintClaim(code, "tok", true)
	if !ok || next.mintTries != 2 {
		t.Fatalf("expected second claim with 2 tries, got %+v ok=%v", next, ok)
	}
}

func TestMuseAccountEmail_prefersMintResponse(t *testing.T) {
	key := map[string]any{"user_email": "User@Example.COM"}
	if got := museAccountEmail(context.Background(), key, "not-a-jwt"); got != "user@example.com" {
		t.Fatalf("expected mint user_email, got %q", got)
	}
}

func TestMuseAccountEmail_fallsBackToAccountTokenClaims(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"Fallback@Example.com"}`))
	token := "header." + payload + ".sig"
	if got := museAccountEmail(context.Background(), map[string]any{}, token); got != "fallback@example.com" {
		t.Fatalf("expected JWT claim email, got %q", got)
	}
}

func TestMuseAccountEmail_empty(t *testing.T) {
	if got := museAccountEmail(context.Background(), map[string]any{}, "not-a-jwt"); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestErrMuseMintTransient_wrapping(t *testing.T) {
	wrapped := fmt.Errorf("Muse Code key mint failed (%w): boom", errMuseMintTransient)
	if !errors.Is(wrapped, errMuseMintTransient) {
		t.Fatal("expected errors.Is to match the transient sentinel")
	}
	if errors.Is(errors.New("plain failure"), errMuseMintTransient) {
		t.Fatal("plain error must not match the transient sentinel")
	}
}
