package passwordbook

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestValidateCredentialHTTPDestinationAndOperationPolicy(t *testing.T) {
	for _, destination := range []string{
		"https://example.com/login", "https://example.com:443/login", "https://api.example.com/path?nonsecret=1", "https://8.8.8.8/login",
	} {
		request := brokerHTTPRequest("entries/test")
		request.Destination = destination
		if err := ValidateCredentialHTTP(request); err != nil {
			t.Fatalf("supported HTTPS destination rejected: %s: %v", destination, err)
		}
	}
	for _, destination := range []string{
		"http://example.com/login", "https://user:password@example.com/login", "https://example.com:8443/login",
		"https://example.com/path#fragment", "https://example.com\\@attacker.example", "https://example.com/\r\nHeader:value",
		"https://localhost/login", "https://a.localhost/login", "https://localhost./login", "https://internal/login",
		"https://127.0.0.1/login", "https://127.1/login", "https://10.0.0.1/login", "https://172.16.0.1/login", "https://192.168.1.1/login",
		"https://169.254.169.254/computeMetadata/v1/", "https://100.100.100.200/latest/meta-data/", "https://100.64.0.1/login",
		"https://0.0.0.0/login", "https://192.0.2.1/login", "https://198.18.0.1/login", "https://198.51.100.1/login", "https://203.0.113.1/login",
		"https://224.0.0.1/login", "https://240.0.0.1/login", "https://255.255.255.255/login",
		"https://[::1]/login", "https://[::]/login", "https://[fc00::1]/login", "https://[fe80::1]/login", "https://[ff02::1]/login",
		"https://[::ffff:127.0.0.1]/login", "https://[::ffff:169.254.169.254]/login", "https://[::ffff:10.1.2.3]/login",
		"https://[64:ff9b::a00:1]/login", "https://[2002:7f00:1::]/login", "https://[2001:db8::1]/login",
		"https://example.com/" + strings.Repeat("x", 2048), "file:///tmp/passwords", "https:opaque",
	} {
		request := brokerHTTPRequest("entries/test")
		request.Destination = destination
		if err := ValidateCredentialHTTP(request); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("unsafe destination accepted: %s", destination)
		}
	}
	for _, mutate := range []func(*CredentialRequest){
		func(r *CredentialRequest) { r.Method = "CONNECT" },
		func(r *CredentialRequest) { r.Method = "TRACE" },
		func(r *CredentialRequest) { r.Method = "" },
		func(r *CredentialRequest) { r.Header = "Cookie" },
		func(r *CredentialRequest) { r.Header = "Host" },
		func(r *CredentialRequest) { r.Header = "X-Custom-Secret" },
		func(r *CredentialRequest) { r.Scheme = "basic" },
		func(r *CredentialRequest) { r.Header, r.Scheme = "X-API-Key", "bearer" },
	} {
		request := brokerHTTPRequest("entries/test")
		mutate(&request)
		if err := ValidateCredentialHTTP(request); !errors.Is(err, ErrInvalidOperation) {
			t.Fatal("unapproved method/auth injection shape accepted")
		}
	}
}

func TestPublicCredentialIPRejectsPrivateMappedAndTransitionRanges(t *testing.T) {
	for _, value := range []string{
		"0.0.0.0", "10.0.0.1", "100.100.100.200", "127.0.0.1", "169.254.169.254", "172.31.255.255", "192.168.0.1",
		"192.0.0.1", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1",
		"::", "::1", "fc00::1", "fe80::1", "ff02::1", "::ffff:127.0.0.1", "::ffff:169.254.169.254", "::ffff:10.0.0.1",
		"64:ff9b::a00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:db8::1", "2002:7f00:1::",
	} {
		if publicCredentialIP(netip.MustParseAddr(value)) {
			t.Errorf("private/transition/reserved address accepted: %s", value)
		}
	}
	for _, value := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !publicCredentialIP(netip.MustParseAddr(value)) {
			t.Errorf("public address rejected: %s", value)
		}
	}
}

func TestCredentialDialRejectsLiteralPrivateAddressesWithoutConnecting(t *testing.T) {
	for _, address := range []string{"127.0.0.1:443", "169.254.169.254:443", "[::1]:443", "[::ffff:127.0.0.1]:443", "127.0.0.1:80", "invalid"} {
		conn, err := credentialDial(context.Background(), "tcp", address)
		if conn != nil {
			_ = conn.Close()
			t.Fatal("credential dial reached a private target")
		}
		if !errors.Is(err, ErrCredentialTransport) {
			t.Fatalf("private/invalid dial error=%v", err)
		}
	}
}

type credentialRoundTripper func(*http.Request) (*http.Response, error)

func (f credentialRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type trackingSecretBody struct {
	read   bool
	closed bool
	secret string
}

func (b *trackingSecretBody) Read(p []byte) (int, error) {
	b.read = true
	return copy(p, b.secret), io.EOF
}

func (b *trackingSecretBody) Close() error { b.closed = true; return nil }

func TestExecuteCredentialHTTPReturnsStatusOnlyNeverReflectedSecrets(t *testing.T) {
	for _, auth := range []struct{ header, scheme, prefix string }{
		{"Authorization", "bearer", "Bearer "}, {"Authorization", "raw", ""}, {"X-API-Key", "raw", ""},
	} {
		t.Run(auth.header+"/"+auth.scheme, func(t *testing.T) {
			body := &trackingSecretBody{secret: brokerSecretCanary}
			calls := 0
			client := &http.Client{Transport: credentialRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get(auth.header) != auth.prefix+brokerSecretCanary || r.Method != http.MethodPost || r.URL.String() != "https://example.com/login" {
					t.Error("credential transport changed approved injection/destination")
				}
				if r.Body != nil || len(r.Header) != 1 || bytes.Contains([]byte(r.URL.String()), []byte(brokerSecretCanary)) {
					t.Error("credential leaked into URL/body or extra headers")
				}
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{"Set-Cookie": []string{brokerSecretCanary}, "X-Reflected-Key": []string{brokerSecretCanary}}, Body: body, Request: r}, nil
			})}
			op := brokerHTTPRequest("entries/test")
			op.Header, op.Scheme = auth.header, auth.scheme
			status, err := executeCredentialHTTP(context.Background(), client, op, []byte(brokerSecretCanary))
			if err != nil || status != http.StatusUnauthorized || calls != 1 {
				t.Fatalf("status-only execution failed: status=%d err=%v calls=%d", status, err, calls)
			}
			if body.read || !body.closed {
				t.Fatal("transport read echoed credential body or failed to close it")
			}
		})
	}
}

func TestCredentialHTTPProductionClientNeverRedirectsOrUsesEnvironmentProxy(t *testing.T) {
	client := newCredentialHTTPClient()
	defer client.CloseIdleConnections()
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil || transport.DialContext == nil || transport.TLSClientConfig == nil ||
		transport.TLSClientConfig.MinVersion < tls.VersionTLS12 || transport.TLSClientConfig.InsecureSkipVerify ||
		transport.MaxResponseHeaderBytes == 0 || transport.ResponseHeaderTimeout == 0 || !transport.DisableKeepAlives ||
		client.Timeout == 0 || client.CheckRedirect == nil {
		t.Fatal("production client lost bounded TLS/no-proxy transport policy")
	}
	for _, destination := range []string{"https://attacker.example/steal", "http://example.com/downgrade", "https://example.com/same-origin", "/relative"} {
		calls := 0
		body := &trackingSecretBody{secret: brokerSecretCanary}
		client.Transport = credentialRoundTripper(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Error("production client followed a credential-bearing redirect")
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{destination}}, Body: body, Request: r}, nil
		})
		status, err := executeCredentialHTTP(context.Background(), client, brokerHTTPRequest("entries/test"), []byte(brokerSecretCanary))
		if err != nil || status != http.StatusFound || calls != 1 || body.read || !body.closed {
			t.Fatalf("redirect handling changed: status=%d err=%v calls=%d", status, err, calls)
		}
	}
}

func TestExecuteCredentialHTTPSanitizesTransportErrorsAndRejectsHeaderInjection(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: credentialRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("upstream reflected credential %s", brokerSecretCanary)
	})}
	status, err := executeCredentialHTTP(context.Background(), client, brokerHTTPRequest("entries/test"), []byte(brokerSecretCanary))
	if status != 0 || !errors.Is(err, ErrCredentialTransport) || strings.Contains(err.Error(), brokerSecretCanary) || calls != 1 {
		t.Fatal("transport error leaked a credential or raw downstream details")
	}
	for _, secret := range []string{"", "key\r\nX-Injected: yes", "key\x00trailer", strings.Repeat("k", (16<<10)+1)} {
		before := calls
		if _, err := executeCredentialHTTP(context.Background(), client, brokerHTTPRequest("entries/test"), []byte(secret)); !errors.Is(err, ErrCredentialTransport) || before != calls {
			t.Fatal("invalid credential reached transport")
		}
	}
	// Exported entrypoint must enforce policy before even attempting a dial.
	op := brokerHTTPRequest("entries/test")
	op.Destination = "http://127.0.0.1/"
	if _, err := ExecuteCredentialHTTP(context.Background(), op, []byte(brokerSecretCanary)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatal("exported transport bypassed destination policy")
	}
}
