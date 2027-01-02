// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"errors"
	"testing"
)

// TestRunRefreshDeferredNoRefreshKeepsCallerCredential pins that the deferred
// path never hands a caller a token it did not obtain itself. When needsFn
// reports false it must return an empty token, exactly like RunRefresh's
// leader path, so the caller keeps its own credential (iFlow/Kiro sign with an
// apiKey-style secret and must never be handed the stored access token).
func TestRunRefreshDeferredNoRefreshKeepsCallerCredential(t *testing.T) {
	t.Setenv("9ROUTERX_REFRESH_DEFERRAL", "1")
	cases := []struct {
		name      string
		slotToken string
		slotErr   error
	}{
		{name: "token_from_earlier_flight", slotToken: "earlier-flight-token"},
		{name: "token_from_failed_flight", slotToken: "rotated-but-unpersisted", slotErr: errors.New("persist failed")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ResetRefreshSlots()
			slot := SlotFor("conn-noop")
			slot.Token = tc.slotToken
			slot.Err = tc.slotErr

			out := RunRefreshDeferred("conn-noop", true,
				func() (bool, error) { return false, nil },
				func() (string, error) {
					t.Fatal("refreshFn must not run when needsFn reports false")
					return "", nil
				},
			)
			if out.Token != "" {
				t.Fatalf("Token = %q, want empty so the caller keeps its own credential", out.Token)
			}
			if !out.Led {
				t.Error("Led = false, want true (this caller held the lock)")
			}
		})
	}
}
