package passwordbook

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrCredentialTransport = errors.New("credential operation failed; submission may have occurred; do not retry automatically")

// ValidateCredentialHTTP deliberately supports a small, reviewable transport:
// one HTTPS request, no body, no caller headers, no redirects and status only.
// Existing named connections do not inherit or silently change to this policy.
func ValidateCredentialHTTP(r CredentialRequest) error {
	u, err := url.Parse(r.Destination)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" ||
		len(r.Destination) > 2048 || strings.ContainsAny(r.Destination, "\r\n\\") ||
		(u.Port() != "" && u.Port() != "443") {
		return ErrInvalidOperation
	}
	switch r.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
	default:
		return ErrInvalidOperation
	}
	if r.Header != "Authorization" && r.Header != "X-API-Key" {
		return ErrInvalidOperation
	}
	if r.Scheme != "bearer" && r.Scheme != "raw" {
		return ErrInvalidOperation
	}
	if r.Header == "X-API-Key" && r.Scheme != "raw" {
		return ErrInvalidOperation
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || !strings.Contains(host, ".") {
		return ErrInvalidOperation
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !publicCredentialIP(ip) {
			return ErrInvalidOperation
		}
	} else {
		// Reject alternate numeric IPv4 spellings (127.1, octal, hex) rather
		// than depending on differing URL/DNS parsers to normalize them.
		label := host[strings.LastIndex(host, ".")+1:]
		if label == "" || (label[0] >= '0' && label[0] <= '9') {
			return ErrInvalidOperation
		}
	}
	return nil
}

func publicCredentialIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	// Shared, reserved, documentation and transition ranges are not credential
	// destinations. In particular, exclude cloud metadata and IPv6 translation.
	for _, prefix := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16",
	} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return false
		}
	}
	return true
}

func credentialDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, ErrCredentialTransport
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, ErrCredentialTransport
	}
	for _, ip := range ips {
		if !publicCredentialIP(ip) {
			return nil, ErrCredentialTransport
		}
	}
	// Dial the validated literal, not the hostname again (DNS rebinding). TLS
	// still verifies the original request hostname. Environment proxies are off.
	dialer := net.Dialer{Timeout: 10 * time.Second}
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, ErrCredentialTransport
}

// ExecuteCredentialHTTP intentionally discards upstream headers/body/errors;
// echoed credentials, cookies and newly minted tokens must not reach the model.
func ExecuteCredentialHTTP(ctx context.Context, operation CredentialRequest, secret []byte) (int, error) {
	if err := ValidateCredentialHTTP(operation); err != nil {
		return 0, err
	}
	client := newCredentialHTTPClient()
	defer client.CloseIdleConnections()
	return executeCredentialHTTP(ctx, client, operation, secret)
}

func newCredentialHTTPClient() *http.Client {
	transport := &http.Transport{
		DialContext:            credentialDial,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  15 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives:      true,
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func executeCredentialHTTP(ctx context.Context, client *http.Client, operation CredentialRequest, secret []byte) (int, error) {
	if len(secret) == 0 || len(secret) > 16<<10 || strings.ContainsAny(string(secret), "\r\n\x00") {
		return 0, ErrCredentialTransport
	}
	req, err := http.NewRequestWithContext(ctx, operation.Method, operation.Destination, nil)
	if err != nil {
		return 0, ErrCredentialTransport
	}
	value := string(secret)
	if operation.Scheme == "bearer" {
		value = "Bearer " + value
	}
	req.Header.Set(operation.Header, value)
	response, err := client.Do(req)
	if err != nil {
		return 0, ErrCredentialTransport
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}
