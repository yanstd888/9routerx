// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxypool_daemon

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/proxy"
)

// NetDialer is the production TCPDialer.
type NetDialer struct{}

// Dial reports whether addr accepts a TCP connection within timeout.
func (NetDialer) Dial(ctx context.Context, addr string, timeout time.Duration) bool {
	// Feed lines name arbitrary host:port, so the dial goes through the same
	// guarded dialer as every other outbound connection: private/reserved
	// addresses are refused after DNS resolution unless the operator opted in.
	d := proxy.NewSafeDialer()
	d.Timeout = timeout
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// HTTPFetcher is the production FeedFetcher: a plain GET capped at maxBytes.
type HTTPFetcher struct {
	Client *http.Client
}

// Fetch GETs feedURL and returns at most maxBytes of the body.
func (f HTTPFetcher) Fetch(ctx context.Context, feedURL string, maxBytes int64) ([]byte, error) {
	client := f.Client
	if client == nil {
		client = &http.Client{
			Timeout:   15 * time.Second,
			Transport: proxy.NewSafeTransport(),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return fmt.Errorf("stopped after 10 redirects")
				}
				return assertHarvestRedirectAllowed(req.URL.String())
			},
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "9routerx-proxy-harvester/1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("feed %s: status %d", feedURL, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

// DualProber is the production HTTPProber: it dials the proxy and asks two
// public endpoints (the same defaults the pool test uses) before calling it
// alive.
type DualProber struct {
	Client       *http.Client
	PrimaryURL   string
	SecondaryURL string
}

// Probe reports whether the proxy forwards a request to either target.
func (p DualProber) Probe(ctx context.Context, proxyURL string) bool {
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		return false
	}
	tr := &http.Transport{
		Proxy:             http.ProxyURL(parsed),
		DisableKeepAlives: true,
		// The proxy address comes from the feed, so it is guarded like any
		// other outbound dial.
		DialContext: proxy.NewSafeDialer().DialContext,
	}
	defer tr.CloseIdleConnections()
	client := p.Client
	if client == nil {
		client = &http.Client{Transport: tr, Timeout: 5 * time.Second}
	} else {
		c := *client
		c.Transport = tr
		client = &c
	}
	primary := p.PrimaryURL
	if primary == "" {
		primary = "https://www.google.com/generate_204"
	}
	secondary := p.SecondaryURL
	if secondary == "" {
		secondary = "https://cloudflare.com/cdn-cgi/trace"
	}
	if httpProbe(ctx, client, primary) {
		return true
	}
	return httpProbe(ctx, client, secondary)
}

func httpProbe(ctx context.Context, client *http.Client, target string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	return err == nil && resp != nil && resp.StatusCode < 400
}

// assertHarvestRedirectAllowed judges one redirect target of a feed fetch.
// Feed content and the feed server are untrusted, so a 30x must not aim the
// fetch at loopback, LAN or metadata endpoints. No opt-in applies here: the
// operator enabled harvesting of public proxy lists, not of internal hosts.
func assertHarvestRedirectAllowed(rawURL string) error {
	if handlerutil.IsCloudMetadataURLLiterals(rawURL) {
		return fmt.Errorf("proxy harvester: cloud metadata endpoint refused")
	}
	if err := handlerutil.AssertPublicURLLiterals(rawURL); err != nil {
		return fmt.Errorf("proxy harvester: redirect refused: %w", err)
	}
	return nil
}

// RunLoop runs Cycle every interval until ctx ends. spawned once by the caller
// via a sync.Once; a nil/disabled config keeps it inert.
func RunLoop(ctx context.Context, cfg Config, interval time.Duration, fetcher FeedFetcher, dialer TCPDialer, prober HTTPProber, sink Sink) {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	// First cycle runs immediately so an operator who enabled it sees effect.
	Cycle(ctx, cfg, fetcher, dialer, prober, sink)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			Cycle(ctx, cfg, fetcher, dialer, prober, sink)
		}
	}
}

// harvestFeeds is the default feed set. Entries are recency-sensitive public
// proxy lists; a feed that stops answering is skipped by Cycle, and an entry
// that dead-ends permanently should be removed here when noticed.
var harvestFeeds = []string{
	"https://raw.githubusercontent.com/TheSpeedX/PROXY-List/master/http.txt",
	"https://raw.githubusercontent.com/clarketm/proxy-list/master/proxy-list-raw.txt",
	"https://raw.githubusercontent.com/monosans/proxy-list/main/proxies/http.txt",
	"https://raw.githubusercontent.com/ShiftyTR/Proxy-List/master/http.txt",
}

var startOnce sync.Once

// Start wires the production dependencies and runs the harvester until ctx
// ends. Guarded so repeated calls (e.g. from several init sites) spawn once.
func Start(ctx context.Context, repo PoolRepo, cfg Config, interval time.Duration) {
	startOnce.Do(func() {
		if cfg.Feeds == nil {
			cfg.Feeds = harvestFeeds
		}
		go RunLoop(ctx, cfg, interval,
			HTTPFetcher{},
			NetDialer{},
			DualProber{},
			RepoPoolSink{Repo: repo, PoolID: "harvested"},
		)
	})
}
