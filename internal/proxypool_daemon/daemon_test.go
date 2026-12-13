// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseFeedLine(t *testing.T) {
	cases := map[string]string{
		"1.2.3.4:8080":           "http://1.2.3.4:8080",
		"user:pass@5.6.7.8:3128": "http://user:pass@5.6.7.8:3128",
		"socks5://9.9.9.9:1080":  "socks5://9.9.9.9:1080",
		"  10.0.0.1:80,  ":       "http://10.0.0.1:80",
		"# a comment":            "",
		"":                       "",
		"not-a-proxy":            "",
		"1.2.3.4":                "", // no port
	}
	for in, want := range cases {
		if got := ParseFeedLine(in); got != want {
			t.Errorf("ParseFeedLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeFetcher serves fixed feed bodies.
type fakeFetcher map[string]string

func (f fakeFetcher) Fetch(_ context.Context, url string, _ int64) ([]byte, error) {
	if body, ok := f[url]; ok {
		return []byte(body), nil
	}
	return nil, errNotFound
}

var errNotFound = &feedErr{"not found"}

type feedErr struct{ s string }

func (e *feedErr) Error() string { return e.s }

// fakeDialer marks specific host:ports as alive.
type fakeDialer map[string]bool

func (d fakeDialer) Dial(_ context.Context, addr string, _ time.Duration) bool { return d[addr] }

// fakeProber marks specific proxy URLs as forwarding.
type fakeProber map[string]bool

func (p fakeProber) Probe(_ context.Context, proxyURL string) bool { return p[proxyURL] }

// fakeSink records added proxies.
type fakeSink struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (s *fakeSink) Add(_ context.Context, addr string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[addr] {
		return false, nil
	}
	s.seen[addr] = true
	return true, nil
}

func TestCycle(t *testing.T) {
	feeds := fakeFetcher{
		"feed-a": "1.1.1.1:80\n2.2.2.2:80\n2.2.2.2:80\n# comment\n",
		"feed-b": "3.3.3.3:80\n1.1.1.1:80\n", // 1.1.1.1 dup across feeds
	}
	// 2.2.2.2 is TCP-dead; the rest are TCP-alive.
	dialer := fakeDialer{"1.1.1.1:80": true, "2.2.2.2:80": false, "3.3.3.3:80": true}
	// 3.3.3.3 fails the HTTP probe.
	prober := fakeProber{"http://1.1.1.1:80": true, "http://3.3.3.3:80": false}
	sink := &fakeSink{seen: map[string]bool{}}

	cfg := Config{Target: 10, Feeds: []string{"feed-a", "feed-b"}}
	added := Cycle(context.Background(), cfg, feeds, dialer, prober, sink)

	if added != 1 {
		t.Errorf("added = %d, want 1 (only 1.1.1.1 survives TCP+HTTP)", added)
	}
	if !sink.seen["http://1.1.1.1:80"] {
		t.Errorf("expected 1.1.1.1 in sink, got %v", sink.seen)
	}
	if sink.seen["http://2.2.2.2:80"] {
		t.Error("TCP-dead 2.2.2.2 must be skipped")
	}
	if sink.seen["http://3.3.3.3:80"] {
		t.Error("HTTP-probe-failed 3.3.3.3 must be skipped")
	}
}

func TestCycleStopsAtTarget(t *testing.T) {
	feeds := fakeFetcher{"f": "1.1.1.1:80\n2.2.2.2:80\n3.3.3.3:80\n"}
	dialer := fakeDialer{"1.1.1.1:80": true, "2.2.2.2:80": true, "3.3.3.3:80": true}
	prober := fakeProber{"http://1.1.1.1:80": true, "http://2.2.2.2:80": true, "http://3.3.3.3:80": true}
	sink := &fakeSink{seen: map[string]bool{}}

	added := Cycle(context.Background(), Config{Target: 2, Feeds: []string{"f"}}, feeds, dialer, prober, sink)
	if added != 2 {
		t.Errorf("added = %d, want 2 (target cap)", added)
	}
}

func TestCycleDisabledIsNoop(t *testing.T) {
	// A half-wired daemon (nil prober) must not panic and must do nothing.
	if got := Cycle(context.Background(), Config{}, nil, nil, nil, nil); got != 0 {
		t.Errorf("nil deps must be a no-op, got %d", got)
	}
}

// TestNetDialerLocalLoopback proves the real dialer with a local listener (no
// internet): an open port is alive, a closed one is not.
func TestNetDialerLocalLoopback(t *testing.T) {
	// The dialer refuses loopback unless the operator opted in; this test is
	// about the dial itself, so it opts in.
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local listener: %v", err)
	}
	addr := ln.Addr().String()
	defer ln.Close()

	d := NetDialer{}
	if !d.Dial(context.Background(), addr, time.Second) {
		t.Errorf("open loopback %s reported dead", addr)
	}
	// Close and re-check: now refused.
	ln.Close()
	if d.Dial(context.Background(), addr, 500*time.Millisecond) {
		t.Errorf("closed loopback %s reported alive", addr)
	}
	_ = strings.TrimSpace("") // keep strings import if trimmed later
}
