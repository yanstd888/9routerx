package ghecopilot

import (
	"context"
	"errors"
	"net"
	"testing"

	"9routerx/proxy/internal/handlerutil"
)

// A hostname that passes the literal checks can still resolve to an internal
// address. When the request rides an egress proxy the safe dialer only sees the
// proxy, so Guard has to refuse the name itself.
func TestGuardRefusesHostnameResolvingPrivate(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "")
	t.Setenv("ALLOW_PRIVATE_PROVIDER_URLS", "")
	prev := handlerutil.ResolvePublicAddrs
	handlerutil.ResolvePublicAddrs = func(ctx context.Context, host string) ([]net.IP, error) {
		if host == "rebind.enterprise.example" {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { handlerutil.ResolvePublicAddrs = prev })

	if _, err := Guard(context.Background(), "https://rebind.enterprise.example"); err == nil {
		t.Fatal("a hostname resolving to loopback must be refused")
	}
}

// The literal checks still apply to public-resolving names, and the operator's
// opt-in is what admits a private target.
func TestGuardPublicHostnamePasses(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "")
	t.Setenv("ALLOW_PRIVATE_PROVIDER_URLS", "")
	prev := handlerutil.ResolvePublicAddrs
	handlerutil.ResolvePublicAddrs = func(ctx context.Context, host string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	t.Cleanup(func() { handlerutil.ResolvePublicAddrs = prev })

	if _, err := Guard(context.Background(), "https://api.enterprise.example"); err != nil {
		t.Fatalf("public hostname refused: %v", err)
	}
}
