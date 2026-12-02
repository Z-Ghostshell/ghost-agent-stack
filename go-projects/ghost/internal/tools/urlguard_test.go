package tools

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIsPublicIP(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ip   string
		want bool
	}{
		// Routable public addresses.
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"93.184.216.34", true},
		{"2606:4700:4700::1111", true},
		// Boundaries around CGNAT 100.64.0.0/10.
		{"100.63.255.255", true},
		{"100.64.0.0", false},
		{"100.64.0.1", false},
		{"100.127.255.255", false},
		{"100.128.0.0", true},
		// Loopback and unspecified.
		{"127.0.0.1", false},
		{"127.1.2.3", false},
		{"0.0.0.0", false},
		{"::1", false},
		{"::", false},
		// RFC1918 private — the cluster's own services live here.
		{"10.0.0.5", false},
		{"172.16.0.1", false},
		{"172.31.255.255", false},
		{"192.168.1.1", false},
		// Link-local: 169.254.169.254 is the cloud metadata endpoint.
		{"169.254.169.254", false},
		{"169.254.0.1", false},
		{"fe80::1", false},
		// Multicast and reserved.
		{"224.0.0.1", false},
		{"239.255.255.250", false},
		{"240.0.0.1", false},
		{"255.255.255.255", false},
		{"192.0.0.1", false},
		{"198.18.0.1", false},
		{"198.19.255.255", false},
		// IPv6 ULA and NAT64.
		{"fd00::1", false},
		{"fc00::1", false},
		{"64:ff9b::808:808", false},
		// A v4-mapped v6 address must not smuggle loopback past the check.
		{"::ffff:127.0.0.1", false},
		{"::ffff:10.0.0.1", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("test bug: %q is not a parseable IP", tc.ip)
		}
		if got := isPublicIP(ip); got != tc.want {
			t.Errorf("isPublicIP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestIsPublicIPNil(t *testing.T) {
	t.Parallel()
	if isPublicIP(nil) {
		t.Error("isPublicIP(nil) = true, want false")
	}
}

// Regression: a v6 address that EMBEDS a v4 address must be judged on the address it
// actually reaches. Go's To4() only unwraps ::ffff:0:0/96, so every other embedding
// form previously read as "public" and was stopped only by routing luck — on a host
// with different connectivity, ::10.0.0.1 would have reached 10.0.0.1.
func TestIsPublicIPRejectsEmbeddedV4(t *testing.T) {
	t.Parallel()
	cases := []string{
		// ::a.b.c.d — IPv4-compatible.
		"::127.0.0.1", "::10.0.0.1", "::169.254.169.254", "::192.168.0.1",
		// ::ffff:0:a.b.c.d — IPv4-translated (RFC 2765).
		"::ffff:0:127.0.0.1", "::ffff:0:10.0.0.1",
		// 2002:a.b.c.d::/16 — 6to4.
		"2002:7f00:1::1", "2002:a00:1::", "2002:a9fe:a9fe::1",
		// 64:ff9b::/96 — NAT64, refused wholesale.
		"64:ff9b::7f00:1", "64:ff9b::808:808",
	}
	for _, s := range cases {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("test bug: %q unparseable", s)
		}
		if isPublicIP(ip) {
			t.Errorf("isPublicIP(%s) = true — an embedded internal v4 address slipped through", s)
		}
	}
}

// A 6to4 address wrapping a genuinely public v4 address is still reachable and should
// not be refused, so the embedding check must delegate rather than blanket-deny.
func TestIsPublicIPAllowsEmbeddedPublicV4(t *testing.T) {
	t.Parallel()
	ip := net.ParseIP("2002:808:808::1") // 6to4 of 8.8.8.8
	if !isPublicIP(ip) {
		t.Error("isPublicIP(2002:808:808::1) = false, want true (embeds public 8.8.8.8)")
	}
}

func TestIsPublicIPRejectsDeprecatedAndSpecialRanges(t *testing.T) {
	t.Parallel()
	cases := []string{
		"fec0::1",         // deprecated site-local
		"100::1",          // discard prefix
		"2001:0:7f00:1::", // Teredo
		"0.0.0.1",         // 0.0.0.0/8 "this network"
		"0.1.2.3",
		"192.0.2.1",    // TEST-NET-1
		"198.51.100.1", // TEST-NET-2
		"203.0.113.1",  // TEST-NET-3
		"192.88.99.1",  // deprecated 6to4 relay anycast
	}
	for _, s := range cases {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("test bug: %q unparseable", s)
		}
		if isPublicIP(ip) {
			t.Errorf("isPublicIP(%s) = true, want false", s)
		}
	}
}

// The parse-time layer must refuse these too, so the model gets an actionable
// "not a public address" message instead of an opaque dial error.
func TestValidateOutboundURLRejectsEmbeddedV4Literals(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"http://[::127.0.0.1]/",
		"http://[::10.0.0.1]/",
		"http://[::ffff:0:127.0.0.1]/",
		"http://[2002:a00:1::]/",
		"http://[fec0::1]/",
	} {
		_, err := validateOutboundURL(raw)
		if err == nil {
			t.Errorf("validateOutboundURL(%q) = nil error, want rejection", raw)
			continue
		}
		if !strings.Contains(err.Error(), "public") {
			t.Errorf("validateOutboundURL(%q) error = %q, want it to mention the address", raw, err)
		}
	}
}

func TestValidateOutboundURLSchemeRejected(t *testing.T) {
	t.Parallel()
	cases := []string{
		"file:///etc/passwd",
		"gopher://example.com/",
		"data:text/html,<script>alert(1)</script>",
		"ftp://example.com/x",
		"ws://example.com/",
	}
	for _, raw := range cases {
		if _, err := validateOutboundURL(raw); err == nil {
			t.Errorf("validateOutboundURL(%q) = nil error, want rejection", raw)
		}
	}
}

func TestValidateOutboundURLMissingScheme(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"example.com", "example.com/path", "//example.com"} {
		_, err := validateOutboundURL(raw)
		if err == nil {
			t.Fatalf("validateOutboundURL(%q) = nil error, want rejection", raw)
		}
		if !strings.Contains(err.Error(), "scheme") {
			t.Errorf("validateOutboundURL(%q) error = %q, want it to mention the scheme", raw, err)
		}
	}
}

func TestValidateOutboundURLEmpty(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "   "} {
		if _, err := validateOutboundURL(raw); err == nil {
			t.Errorf("validateOutboundURL(%q) = nil error, want rejection", raw)
		}
	}
}

func TestValidateOutboundURLPortRejected(t *testing.T) {
	t.Parallel()
	// These are the in-cluster services an agent must not be able to reach.
	cases := []string{
		"http://ghostvault:8080/v1/collections",
		"http://localhost:5432",
		"http://toolbox-devtools:9090/health",
		"http://example.com:22",
		"http://example.com:2368",
		"https://example.com:6379",
	}
	for _, raw := range cases {
		_, err := validateOutboundURL(raw)
		if err == nil {
			t.Errorf("validateOutboundURL(%q) = nil error, want port rejection", raw)
			continue
		}
		if !strings.Contains(err.Error(), "port") {
			t.Errorf("validateOutboundURL(%q) error = %q, want it to mention the port", raw, err)
		}
	}
}

func TestValidateOutboundURLPortAccepted(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"http://example.com",
		"http://example.com/path?q=1",
		"http://example.com:80/",
		"https://example.com:443/",
		"https://example.com:8443/",
		"HTTPS://Example.COM/Mixed",
	} {
		if _, err := validateOutboundURL(raw); err != nil {
			t.Errorf("validateOutboundURL(%q) = %v, want accepted", raw, err)
		}
	}
}

func TestValidateOutboundURLUserinfoRejected(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"http://user:pw@example.com/",
		"https://token@example.com/",
	} {
		_, err := validateOutboundURL(raw)
		if err == nil {
			t.Fatalf("validateOutboundURL(%q) = nil error, want rejection", raw)
		}
		if !strings.Contains(err.Error(), "redential") {
			t.Errorf("validateOutboundURL(%q) error = %q, want it to mention credentials", raw, err)
		}
	}
}

func TestValidateOutboundURLLiteralIPRejected(t *testing.T) {
	t.Parallel()
	cases := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://127.0.0.1/",
		"http://[::1]/",
		"http://10.0.0.1/",
		"http://[fd00::1]/",
	}
	for _, raw := range cases {
		if _, err := validateOutboundURL(raw); err == nil {
			t.Errorf("validateOutboundURL(%q) = nil error, want rejection", raw)
		}
	}
}

func TestValidateOutboundURLPublicLiteralIPAccepted(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"http://8.8.8.8/", "https://[2606:4700:4700::1111]/"} {
		if _, err := validateOutboundURL(raw); err != nil {
			t.Errorf("validateOutboundURL(%q) = %v, want accepted", raw, err)
		}
	}
}

func TestValidateOutboundURLMissingHost(t *testing.T) {
	t.Parallel()
	if _, err := validateOutboundURL("http:///path"); err == nil {
		t.Error("validateOutboundURL with empty host = nil error, want rejection")
	}
}

// A public page redirecting to an internal address is the classic SSRF bypass, and it
// cannot be staged with httptest (which is itself loopback), so CheckRedirect is
// exercised directly.
func TestGuardedClientCheckRedirect(t *testing.T) {
	t.Parallel()
	client := newGuardedHTTPClient(10*time.Second, false)
	if client.CheckRedirect == nil {
		t.Fatal("guarded client has no CheckRedirect policy")
	}

	blocked := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://127.0.0.1/admin",
		"http://10.0.0.1/",
		"http://ghostvault:8080/v1",
		"file:///etc/passwd",
	}
	for _, raw := range blocked {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatalf("test bug: %v", err)
		}
		err = client.CheckRedirect(req, []*http.Request{{}})
		if err == nil {
			t.Errorf("redirect to %q was allowed, want blocked", raw)
			continue
		}
		if !strings.Contains(err.Error(), "redirect") {
			t.Errorf("redirect to %q error = %q, want it to mention the redirect", raw, err)
		}
	}

	req, err := http.NewRequest(http.MethodGet, "https://example.com/ok", nil)
	if err != nil {
		t.Fatalf("test bug: %v", err)
	}
	if err := client.CheckRedirect(req, []*http.Request{{}}); err != nil {
		t.Errorf("redirect to a public URL = %v, want allowed", err)
	}
}

func TestGuardedClientRedirectHopLimit(t *testing.T) {
	t.Parallel()
	client := newGuardedHTTPClient(10*time.Second, false)
	req, err := http.NewRequest(http.MethodGet, "https://example.com/ok", nil)
	if err != nil {
		t.Fatalf("test bug: %v", err)
	}

	via := make([]*http.Request, maxOutboundRedirects)
	err = client.CheckRedirect(req, via)
	if err == nil {
		t.Fatalf("redirect chain of %d was allowed, want blocked", maxOutboundRedirects)
	}
	if !strings.Contains(err.Error(), "too many redirects") {
		t.Errorf("error = %q, want a hop-limit message", err)
	}
}

func TestGuardedClientTimeoutSet(t *testing.T) {
	t.Parallel()
	// A missing timeout would let a slow server hold an activation open indefinitely.
	if got := newGuardedHTTPClient(7*time.Second, false).Timeout; got != 7*time.Second {
		t.Errorf("Timeout = %v, want 7s", got)
	}
}
