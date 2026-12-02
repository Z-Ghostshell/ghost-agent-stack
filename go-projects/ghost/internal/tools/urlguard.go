package tools

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Outbound URL policy for tools that fetch a model-supplied URL (tool.web_read).
//
// Ghost runs inside the cluster with direct net/http and no NetworkPolicy, so an
// unguarded fetch lets the LLM reach ghostvault, postgres, the toolbox sidecar, or
// the cloud metadata endpoint. Three layers enforce "public internet only":
//
//  1. validateOutboundURL — parse-time scheme/port/userinfo/literal-IP checks. Cheap
//     and produces a legible message the model can act on.
//  2. net.Dialer.Control in newGuardedTransport — checks the IP the socket is about
//     to connect to, i.e. after DNS resolution. This is what actually closes the
//     DNS-rebinding window that a resolve-then-check-then-dial design leaves open,
//     and it covers every redirect hop for free.
//  3. CheckRedirect in newGuardedHTTPClient — bounds the hop count and re-runs layer
//     1 on each target so a blocked redirect reads as a redirect error rather than an
//     opaque dial failure.
//
// Operator-supplied base URLs (e.g. SERPAPI_BASE_URL) deliberately do NOT go through
// this: pointing a search backend at an in-cluster SearXNG is legitimate config, not
// SSRF. Only model-supplied URLs are guarded.

const maxOutboundRedirects = 5

// allowedOutboundPorts are the ports a model-supplied URL may target. Restricting to
// the web ports is what keeps ghostvault (8080), postgres (5432), and the toolbox
// sidecar (9090) unreachable at the cheapest possible layer.
var allowedOutboundPorts = map[string]struct{}{
	"":     {}, // scheme default (80/443)
	"80":   {},
	"443":  {},
	"8443": {},
}

// validateOutboundURL parses raw and rejects anything that is not a plain public-web
// http(s) URL. It returns the parsed URL so callers do not re-parse.
func validateOutboundURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("empty URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("not a valid URL: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "":
		return nil, fmt.Errorf("missing scheme: URL must start with http:// or https://")
	default:
		return nil, fmt.Errorf("scheme %q is not allowed: only http and https", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("missing host")
	}
	// user:password@host smuggles credentials past the header-injection guards and is
	// never needed for a public page read.
	if u.User != nil {
		return nil, fmt.Errorf("credentials in the URL are not allowed")
	}
	if port := u.Port(); port != "" {
		if _, ok := allowedOutboundPorts[port]; !ok {
			return nil, fmt.Errorf("port %s is not allowed: only 80, 443, and 8443 are reachable", port)
		}
	}
	// A literal IP is checkable now; a hostname is checked at dial time (layer 2).
	if ip := net.ParseIP(strings.Trim(u.Hostname(), "[]")); ip != nil && !isPublicIP(ip) {
		return nil, fmt.Errorf("address %s is not a public internet address", ip)
	}
	return u, nil
}

// isPublicIP reports whether ip is a routable public address safe for an
// agent-supplied fetch. Everything else is refused so an agent cannot reach cluster
// services, the kubelet, or cloud metadata.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	// IsLinkLocalUnicast already covers 169.254.0.0/16, i.e. the 169.254.169.254
	// cloud metadata endpoint. IsPrivate covers 10/8, 172.16/12, 192.168/16, fc00::/7.
	if v4 := ip.To4(); v4 != nil {
		switch {
		// 100.64.0.0/10 CGNAT. Note this also covers Tailscale's range, so a Ghost
		// deployment on a tailnet cannot reach its peers via web_read — the correct
		// default for a model-supplied URL, but it will surprise someone.
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
			return false
		// 0.0.0.0/8 "this network" — 0.x can address the local host on some stacks.
		case v4[0] == 0:
			return false
		// 192.0.0.0/24 IETF protocol assignments.
		case v4[0] == 192 && v4[1] == 0 && v4[2] == 0:
			return false
		// 192.0.2.0/24 TEST-NET-1 (and 198.51.100/24, 203.0.113/24 below).
		case v4[0] == 192 && v4[1] == 0 && v4[2] == 2:
			return false
		// 192.88.99.0/24 deprecated 6to4 relay anycast.
		case v4[0] == 192 && v4[1] == 88 && v4[2] == 99:
			return false
		// 198.51.100.0/24 TEST-NET-2, 203.0.113.0/24 TEST-NET-3.
		case v4[0] == 198 && v4[1] == 51 && v4[2] == 100:
			return false
		case v4[0] == 203 && v4[1] == 0 && v4[2] == 113:
			return false
		// 198.18.0.0/15 benchmarking.
		case v4[0] == 198 && (v4[1] == 18 || v4[1] == 19):
			return false
		// 240.0.0.0/4 reserved, which also catches 255.255.255.255.
		case v4[0] >= 240:
			return false
		}
		return true
	}
	if len(ip) != net.IPv6len {
		return false
	}
	// fc00::/7 unique-local. IsPrivate covers this too; kept explicit because a
	// hand-built net.IP can reach here without going through ParseIP.
	if ip[0]&0xfe == 0xfc {
		return false
	}
	// fec0::/10 deprecated site-local. Still routed by some stacks.
	if ip[0] == 0xfe && ip[1]&0xc0 == 0xc0 {
		return false
	}
	// 64:ff9b::/96 NAT64 — translates to an arbitrary v4 target, so the whole prefix is
	// refused even when the embedded payload looks public. Checked BEFORE the embedding
	// unwrap below, which would otherwise delegate to the payload and allow it.
	if ip[0] == 0x00 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b {
		return false
	}
	// Addresses that EMBED a v4 address must be judged on the address they reach,
	// not on their v6 form — otherwise ::10.0.0.1 and 2002:a00:1:: are "public" while
	// resolving to an internal host. Go's To4() only unwraps ::ffff:0:0/96, so the
	// other embeddings have to be unwrapped by hand.
	//
	//   ::a.b.c.d           IPv4-compatible (deprecated, still routable on some stacks)
	//   ::ffff:0:a.b.c.d    IPv4-translated (RFC 2765)
	//   2002:a.b.c.d::/16   6to4
	if embedded := embeddedIPv4(ip); embedded != nil {
		return isPublicIP(embedded)
	}
	// 100::/64 discard prefix, and 2001:0::/32 Teredo (tunnels to an arbitrary peer).
	if ip[0] == 0x01 && ip[1] == 0x00 && allZero(ip[2:8]) {
		return false
	}
	if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x00 && ip[3] == 0x00 {
		return false
	}
	return true
}

// embeddedIPv4 extracts the IPv4 address embedded in a v6 address, or nil when there
// is none. Handles the forms Go's To4() does not unwrap.
func embeddedIPv4(ip net.IP) net.IP {
	if len(ip) != net.IPv6len {
		return nil
	}
	// 2002::/16 6to4: the v4 address is bytes 2-5.
	if ip[0] == 0x20 && ip[1] == 0x02 {
		return net.IPv4(ip[2], ip[3], ip[4], ip[5])
	}
	// Forms carrying the v4 address in the low 32 bits. Excludes :: and ::1, which
	// the loopback/unspecified checks already handled.
	//   ::a.b.c.d        IPv4-compatible  — first 12 bytes zero
	//   ::ffff:0:a.b.c.d IPv4-translated  — 0*8, ff ff, 00 00
	//   64:ff9b::a.b.c.d NAT64
	nat64 := ip[0] == 0x00 && ip[1] == 0x64 && ip[2] == 0xff && ip[3] == 0x9b && allZero(ip[4:12])
	translated := allZero(ip[:8]) && ip[8] == 0xff && ip[9] == 0xff && ip[10] == 0x00 && ip[11] == 0x00
	if allZero(ip[:12]) || translated || nat64 {
		v4 := net.IPv4(ip[12], ip[13], ip[14], ip[15])
		if v4.IsUnspecified() {
			return nil
		}
		return v4
	}
	return nil
}

func allZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// newGuardedTransport builds a transport whose dialer refuses non-public addresses.
// The transport is tool-owned rather than http.DefaultTransport so its connection
// pool is not shared with Ghost's other outbound HTTP traffic.
//
// allowPrivate is a test-only escape hatch: httptest servers listen on 127.0.0.1, so
// the success-path tests cannot run against the production predicate.
func newGuardedTransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		// Control runs after DNS resolution on the exact address about to be dialed.
		// Note it fires once per connection, not once per request: a keep-alive reuse
		// skips it, which is fine because that socket's IP was already validated.
		Control: func(_, address string, _ syscall.RawConn) error {
			// Tests point at httptest servers on ephemeral loopback ports, which both
			// checks below correctly refuse.
			if allowPrivate {
				return nil
			}
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("blocked: cannot parse dial address %q", address)
			}
			// Redundant with the parse-time and redirect checks, kept as a backstop on
			// the one path that sees the real socket.
			if _, ok := allowedOutboundPorts[port]; !ok {
				return fmt.Errorf("blocked: port %s is not allowed", port)
			}
			ip := net.ParseIP(host)
			if ip == nil || !isPublicIP(ip) {
				return fmt.Errorf("blocked: %s is not a public internet address", host)
			}
			return nil
		},
	}
	return &http.Transport{
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// newGuardedHTTPClient returns a client that only reaches public web addresses,
// including across redirects.
func newGuardedHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: newGuardedTransport(allowPrivate),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxOutboundRedirects {
				return fmt.Errorf("too many redirects (%d)", len(via))
			}
			if allowPrivate {
				return nil
			}
			if _, err := validateOutboundURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect to %s blocked: %w", req.URL.Redacted(), err)
			}
			return nil
		},
	}
}
