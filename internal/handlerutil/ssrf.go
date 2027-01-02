// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlerutil

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// blockedHostnames are exact-match hostnames that are never allowed.
var blockedHostnames = map[string]bool{
	"localhost":     true,
	"ip6-localhost": true,
	"ip6-loopback":  true,
}

// blockedSuffixes are hostname suffixes that are never allowed.
var blockedSuffixes = []string{".internal", ".local", ".localhost"}

// blockedIPv4Ranges defines private/reserved IPv4 ranges in CIDR-like form.
// Each entry is (network_int, maskBits).
var blockedIPv4Ranges = []struct {
	network uint32
	mask    uint8
}{
	{ip4(0, 0, 0, 0), 8},      // Current network (0.0.0.0/8)
	{ip4(10, 0, 0, 0), 8},     // RFC 1918
	{ip4(100, 64, 0, 0), 10},  // CGNAT (RFC 6598) — also used by some cloud metadata proxies
	{ip4(127, 0, 0, 0), 8},    // Loopback
	{ip4(169, 254, 0, 0), 16}, // Link-local (includes 169.254.169.254 cloud metadata)
	{ip4(172, 16, 0, 0), 12},  // RFC 1918
	{ip4(192, 168, 0, 0), 16}, // RFC 1918
}

func ip4(a, b, c, d byte) uint32 {
	return (uint32(a) << 24) | (uint32(b) << 16) | (uint32(c) << 8) | uint32(d)
}

func ipv4ToInt(host string) *uint32 {
	parts := strings.Split(host, ".")
	if len(parts) != 4 {
		return nil
	}
	var ip uint32
	for _, p := range parts {
		if p == "" {
			return nil
		}
		// Reject leading zeros? Keep simple: allow decimal only (upstream ipv4ToInt does strict)
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return nil
		}
		// Prevent octal/hex bypass: ensure canonical decimal without leading zeros unless "0"
		if len(p) > 1 && p[0] == '0' {
			return nil
		}
		ip = (ip << 8) | uint32(n)
	}
	return &ip
}

func isBlockedIpv4Int(ip uint32) bool {
	for _, r := range blockedIPv4Ranges {
		mask := uint32(0xFFFFFFFF << (32 - r.mask))
		if (ip & mask) == (r.network & mask) {
			return true
		}
	}
	return false
}

func isBlockedIpv4(host string) bool {
	v := ipv4ToInt(host)
	if v == nil {
		return false
	}
	return isBlockedIpv4Int(*v)
}

func parseHextets(s string) ([]int, bool) {
	if s == "" {
		return []int{}, true
	}
	segs := strings.Split(s, ":")
	out := make([]int, 0, len(segs))
	for _, seg := range segs {
		if seg == "" {
			return nil, false
		}
		if len(seg) > 4 {
			return nil, false
		}
		for _, c := range seg {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return nil, false
			}
		}
		v, err := strconv.ParseInt(seg, 16, 32)
		if err != nil {
			return nil, false
		}
		out = append(out, int(v))
	}
	return out, true
}

var ipv4TailRegexp = regexp.MustCompile(`(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})$`)

// parseIPv6ToGroups parses any textual IPv6 representation (including embedded dotted-IPv4 tail,
// "::" compression, full/partial forms) into 8 16-bit groups. Returns nil if not valid IPv6.
// Reasoning about numeric groups rather than string pattern makes it immune to textual-form bypasses
// ("::ffff:127.0.0.1" vs "::ffff:7f00:1").
func parseIPv6ToGroups(rawHost string) []int {
	host := strings.ToLower(rawHost)
	// Handle embedded dotted IPv4 tail
	var v4Groups []int
	if m := ipv4TailRegexp.FindString(host); m != "" {
		v4Int := ipv4ToInt(m)
		if v4Int == nil {
			return nil
		}
		v4Groups = []int{int((*v4Int >> 16) & 0xFFFF), int(*v4Int & 0xFFFF)}
		host = host[:len(host)-len(m)]
		if strings.HasSuffix(host, "::") {
			// "::" compression marker itself — leave both colons
		} else if strings.HasSuffix(host, ":") {
			host = host[:len(host)-1]
		}
	}
	parts := strings.Split(host, "::")
	if len(parts) > 2 {
		return nil
	}
	var groups []int
	if len(parts) == 2 {
		head, ok1 := parseHextets(parts[0])
		tail, ok2 := parseHextets(parts[1])
		if !ok1 || !ok2 {
			return nil
		}
		v4Len := len(v4Groups)
		missing := 8 - len(head) - len(tail) - v4Len
		if missing < 0 {
			return nil
		}
		groups = append(groups, head...)
		for i := 0; i < missing; i++ {
			groups = append(groups, 0)
		}
		groups = append(groups, tail...)
		groups = append(groups, v4Groups...)
	} else {
		all, ok := parseHextets(host)
		if !ok {
			return nil
		}
		groups = append(all, v4Groups...)
	}
	if len(groups) != 8 {
		return nil
	}
	return groups
}

func isBlockedIpv6Groups(g []int) bool {
	if len(g) != 8 {
		return false
	}
	isZero := func(n int) bool { return g[n] == 0 }
	// loopback ::1
	if isZero(0) && isZero(1) && isZero(2) && isZero(3) && isZero(4) && isZero(5) && isZero(6) && g[7] == 1 {
		return true
	}
	// unspecified ::
	if g[0] == 0 && g[1] == 0 && g[2] == 0 && g[3] == 0 && g[4] == 0 && g[5] == 0 && g[6] == 0 && g[7] == 0 {
		return true
	}
	// link-local fe80::/10
	if (g[0] & 0xFFC0) == 0xFE80 {
		return true
	}
	// unique local fc00::/7
	if (g[0] & 0xFE00) == 0xFC00 {
		return true
	}
	low32 := uint32(g[6])<<16 | uint32(g[7])
	// IPv4-mapped ::ffff:0:0/96
	if isZero(0) && isZero(1) && isZero(2) && isZero(3) && isZero(4) && g[5] == 0xFFFF {
		return isBlockedIpv4Int(low32)
	}
	// NAT64 well-known prefix 64:ff9b::/96
	if g[0] == 0x0064 && g[1] == 0xFF9B && isZero(2) && isZero(3) && isZero(4) && isZero(5) {
		return isBlockedIpv4Int(low32)
	}
	// IPv4-compatible ::a.b.c.d/96 (deprecated)
	if isZero(0) && isZero(1) && isZero(2) && isZero(3) && isZero(4) && isZero(5) && low32 != 0 && low32 != 1 {
		return isBlockedIpv4Int(low32)
	}
	return false
}

func normalizeHost(hostname string) string {
	host := strings.ToLower(strings.TrimRight(hostname, "."))
	// An IPv6 zone scopes a literal to an interface ("fe80::1%eth0", or
	// "::1%25lo" in a URL, which url.Parse decodes to "::1%lo"). The zone is
	// not part of the address, and net.ParseIP rejects it, so leaving it in
	// makes the literal look like a DNS name and skips every address check.
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return host
}

// looksLikeAddressLiteral reports whether host is shaped like an IP address
// rather than a DNS name: it carries a colon (IPv6, including a zone) or only
// digits, dots, hex digits and the "x" of an inet_aton form ("127.1",
// "0x7f000001", "2130706433"). The literal parsers reject several of those
// spellings, so a failed resolution of such a host must not be read as safe.
func looksLikeAddressLiteral(host string) bool {
	if strings.Contains(host, ":") {
		return true
	}
	if host == "" {
		return false
	}
	for _, c := range host {
		if (c < '0' || c > '9') && c != '.' && c != 'x' && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isBlockedHost(host string) bool {
	if blockedHostnames[host] {
		return true
	}
	for _, s := range blockedSuffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	if isBlockedIpv4(host) {
		return true
	}
	if strings.Contains(host, ":") {
		trimmed := strings.Trim(host, "[]")
		if groups := parseIPv6ToGroups(trimmed); groups != nil {
			if isBlockedIpv6Groups(groups) {
				return true
			}
		}
	}
	return false
}

// ResolvePublicAddrs resolves a hostname to its addresses for the DNS-level
// half of the SSRF checks (AssertPublicURL, IsCloudMetadataURL). Package
// variable so the offline test suite can inject a resolver; production leaves
// it on the default resolver. The dispatch hot path must not call this at all
// — it judges literals only and defers resolution to the socket dialer, which
// sees every resolved address at connect time.
var ResolvePublicAddrs = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// IsCloudMetadataURLLiterals reports whether rawURL names a cloud
// instance-metadata endpoint by literal address or by a name the static table
// knows (metadata.google.internal, a nip.io/sslip.io wildcard spelling of the
// address). It never resolves a hostname, so it is safe on the dispatch hot
// path; IsCloudMetadataURL adds the resolving tail for callers that can pay
// for it (dashboard probes).
func IsCloudMetadataURLLiterals(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := normalizeHost(parsed.Hostname())
	if host == "" {
		return false
	}
	trimmed := strings.Trim(host, "[]")
	if ip := net.ParseIP(trimmed); ip != nil {
		return isCloudMetadataIP(ip)
	}
	// 169.254.169.254 written as one decimal integer. inet_aton accepts it and
	// so does the dialer, but net.ParseIP does not — so the literal branch above
	// never sees it, and the request would reach the metadata service.
	if n, err := strconv.ParseUint(trimmed, 10, 32); err == nil {
		return isCloudMetadataIP(net.IPv4(byte(n>>24), byte(n>>16), byte(n>>8), byte(n)))
	}
	// A hostname reaches the same service just as directly: on GCP the
	// documented name is metadata.google.internal, and a wildcard-DNS name
	// (169.254.169.254.nip.io) resolves to the address from anywhere. Static
	// handling keeps both refused when resolution is unavailable, which is the
	// normal case for the offline test suite.
	if host == "metadata.google.internal" || strings.HasSuffix(host, ".metadata.google.internal") {
		return true
	}
	for _, suffix := range []string{".nip.io", ".sslip.io"} {
		if !strings.HasSuffix(host, suffix) {
			continue
		}
		// nip.io takes the address with dots, sslip.io with dashes; normalise
		// both and let the literal check decide.
		prefix := strings.ReplaceAll(strings.TrimSuffix(host, suffix), "-", ".")
		if ip := net.ParseIP(prefix); ip != nil && isCloudMetadataIP(ip) {
			return true
		}
	}
	return false
}

// IsCloudMetadataURL reports whether rawURL targets a cloud instance-metadata
// service. This is the carve-out the loopback bypass must not cover: a browser
// on the same machine may legitimately point a self-hosted node at
// 127.0.0.1:11434, but nothing legitimate points one at the metadata service,
// which hands out instance credentials to any process that asks from inside
// the VM.
//
// Only the metadata addresses are listed. Loopback, RFC1918 and the rest stay
// the caller's decision, because a self-hosted provider is exactly a request
// to reach those on purpose.
func IsCloudMetadataURL(ctx context.Context, rawURL string) bool {
	if IsCloudMetadataURLLiterals(rawURL) {
		return true
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := normalizeHost(parsed.Hostname())
	if host == "" {
		return false
	}
	// A name that does not resolve cannot reach the service either — the dial
	// fails — so resolution failure is not treated as a signal here. The
	// lookup takes the caller's context so a dashboard request that is already
	// cancelled does not leave a resolver goroutine behind.
	addrs, err := ResolvePublicAddrs(ctx, host)
	if err != nil {
		return false
	}
	for _, ip := range addrs {
		if isCloudMetadataIP(ip) {
			return true
		}
	}
	return false
}

func isCloudMetadataIP(ip net.IP) bool {
	for _, block := range cloudMetadataAddrs {
		if block.Contains(ip) {
			return true
		}
	}
	return false
}

// cloudMetadataAddrs are the published metadata endpoints of the clouds this
// gateway's providers run on, held as single-address networks so the check is
// one Contains loop rather than a chain of comparisons.
var cloudMetadataAddrs = func() []*net.IPNet {
	specs := []string{
		"169.254.0.0/16",     // IPv4 link-local: AWS/GCP/Azure/DigitalOcean IMDS, AWS ECS (169.254.170.2)
		"100.100.100.200/32", // Alibaba Cloud
		"192.0.0.192/32",     // Oracle Cloud
		"168.63.129.16/32",   // Azure WireServer/platform DNS VIP — public address space, so no private-range check can catch it
		"fe80::/10",          // IPv6 link-local, which is where an IPv6 IMDS lives
		"fd00:ec2::254/128",  // AWS IMDS over IPv6
	}
	blocks := make([]*net.IPNet, 0, len(specs))
	for _, spec := range specs {
		if _, block, err := net.ParseCIDR(spec); err == nil {
			blocks = append(blocks, block)
		}
	}
	return blocks
}()

// AssertPublicURLLiterals checks that rawURL does not name an internal or
// private address by literal or by a statically known name: scheme-independent
// host checks only (blocked hostnames, blocked suffixes, private-range IPv4 and
// IPv6 literals). It never resolves a hostname, so it costs no DNS round trip
// and is the form the dispatch hot path (internal/proxy AssertDispatchURLAllowed)
// uses — the socket dialer re-judges every resolved address at connect time,
// which is the layer that closes DNS rebinding. Callers that can pay for a
// lookup (dashboard probes, webhooks, connect-url validation) use the full
// AssertPublicURL.
func AssertPublicURLLiterals(rawURL string) error {
	_, err := assertPublicURLHost(rawURL)
	return err
}

// assertPublicURLHost returns the normalized host of rawURL after the
// literal-only checks pass.
func assertPublicURLHost(rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	host := parsed.Hostname()
	if host == "" {
		return "", fmt.Errorf("blocked URL: empty host")
	}
	normalized := normalizeHost(host)
	if normalized == "" {
		return "", fmt.Errorf("blocked URL: empty host")
	}
	if isBlockedHost(normalized) {
		return "", fmt.Errorf("blocked URL: internal host")
	}
	return normalized, nil
}

// AssertPublicURL checks that rawURL does not point to an internal or private address.
// Returns an error if the URL is blocked (SSRF prevention).
// Matches Next.js assertPublicUrl in src/shared/utils/ssrfGuard.js (hardened #3714).
func AssertPublicURL(rawURL string) error {
	return AssertPublicURLContext(context.Background(), rawURL)
}

// AssertPublicURLContext is AssertPublicURL with a caller context for the DNS
// lookup, so a redirect or probe stops resolving when the request deadline
// expires or the client disconnects.
func AssertPublicURLContext(ctx context.Context, rawURL string) error {
	normalized, err := assertPublicURLHost(rawURL)
	if err != nil {
		return err
	}
	// Literal IPs were already handled by isBlockedHost; skip DNS for them.
	trimmed := strings.Trim(normalized, "[]")
	if ipv4ToInt(trimmed) != nil || net.ParseIP(trimmed) != nil || parseIPv6ToGroups(trimmed) != nil {
		return nil
	}
	// Non-literal hostname: DNS resolve and check all returned addresses so
	// DNS-rebinding / wildcard DNS hostnames pointing at private IPs are
	// rejected too.
	addrs, err := ResolvePublicAddrs(ctx, normalized)
	if err != nil {
		// An address-shaped host that neither parsed as a literal nor
		// resolved cannot be judged by anyone downstream, and a dialer may
		// still accept a spelling the parsers reject, so refuse it. A plain
		// DNS name is different: resolution failure isn't an SSRF signal by
		// itself, and the subsequent fetch fails with a clearer error.
		if looksLikeAddressLiteral(normalized) {
			return fmt.Errorf("blocked URL: address-like host did not resolve")
		}
		return nil
	}
	for _, ip := range addrs {
		// Use Go's built-in checks plus custom ranges
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() {
			return fmt.Errorf("blocked URL: hostname resolves to an internal host")
		}
		// Check private + custom ranges via IsPrivate fallback and explicit range
		if v4 := ip.To4(); v4 != nil {
			ipInt := ip4ToUint32(v4)
			if isBlockedIpv4Int(ipInt) {
				return fmt.Errorf("blocked URL: hostname resolves to an internal host")
			}
			if ip.IsPrivate() {
				return fmt.Errorf("blocked URL: hostname resolves to an internal host")
			}
		} else {
			h := strings.ToLower(ip.String())
			if groups := parseIPv6ToGroups(h); groups != nil {
				if isBlockedIpv6Groups(groups) {
					return fmt.Errorf("blocked URL: hostname resolves to an internal host")
				}
			} else {
				if ip.IsPrivate() {
					return fmt.Errorf("blocked URL: hostname resolves to an internal host")
				}
			}
		}
	}
	return nil
}

func ip4ToUint32(ip net.IP) uint32 {
	return (uint32(ip[0]) << 24) | (uint32(ip[1]) << 16) | (uint32(ip[2]) << 8) | uint32(ip[3])
}
