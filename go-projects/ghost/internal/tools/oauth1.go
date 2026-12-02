package tools

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// OAuth1Credentials holds resolved OAuth 1.0a user-context secrets for a
// connection. Ghost signs each outbound request; the LLM never sees these
// values. Optional Nonce/Timestamp are test hooks — leave empty in production.
type OAuth1Credentials struct {
	ConsumerKey       string
	ConsumerSecret    string
	AccessToken       string
	AccessTokenSecret string
	Nonce             string // empty → random
	Timestamp         string // empty → unix now
}

// oauth1PercentEncode implements RFC 5849 §3.6 (uppercase hex, unreserved set).
func oauth1PercentEncode(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		h := strings.ToUpper(hex.EncodeToString([]byte{c}))
		b.WriteString(h)
	}
	return b.String()
}

func oauth1Nonce() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

// oauth1CollectParams gathers oauth_* parameters plus URL query (and, for
// application/x-www-form-urlencoded bodies only, form body params). JSON and
// other content types are not included in the signature base string.
func oauth1CollectParams(reqURL *url.URL, oauth map[string]string, contentType string, body []byte) (map[string]string, error) {
	params := make(map[string]string, len(oauth)+8)
	for k, v := range oauth {
		params[k] = v
	}
	for k, vs := range reqURL.Query() {
		if len(vs) == 0 {
			continue
		}
		// OAuth 1.0a allows duplicate keys; we take the first value, matching
		// typical single-value query use in API clients.
		params[k] = vs[0]
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ct == "application/x-www-form-urlencoded" && len(body) > 0 {
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, fmt.Errorf("oauth1: parse form body: %w", err)
		}
		for k, vs := range form {
			if len(vs) == 0 {
				continue
			}
			params[k] = vs[0]
		}
	}
	return params, nil
}

func oauth1NormalizedURL(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	// Drop default ports.
	if (scheme == "http" && strings.HasSuffix(host, ":80")) ||
		(scheme == "https" && strings.HasSuffix(host, ":443")) {
		host, _, _ = strings.Cut(host, ":")
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return scheme + "://" + host + path
}

func oauth1ParamString(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, oauth1PercentEncode(k)+"="+oauth1PercentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

func oauth1SignatureBase(method, normalizedURL, paramString string) string {
	return strings.ToUpper(method) + "&" +
		oauth1PercentEncode(normalizedURL) + "&" +
		oauth1PercentEncode(paramString)
}

func oauth1Sign(base, consumerSecret, tokenSecret string) string {
	key := oauth1PercentEncode(consumerSecret) + "&" + oauth1PercentEncode(tokenSecret)
	mac := hmac.New(sha1.New, []byte(key))
	_, _ = mac.Write([]byte(base))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func oauth1AuthorizationHeader(oauth map[string]string) string {
	keys := make([]string, 0, len(oauth))
	for k := range oauth {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, oauth1PercentEncode(k)+`="`+oauth1PercentEncode(oauth[k])+`"`)
	}
	return "OAuth " + strings.Join(parts, ", ")
}

// signOAuth1Request sets Authorization to a signed OAuth 1.0a header for req.
// contentType and body are used only when the body participates in the
// signature (application/x-www-form-urlencoded).
func signOAuth1Request(req *http.Request, creds *OAuth1Credentials, contentType string, body []byte) error {
	if creds == nil {
		return fmt.Errorf("oauth1: nil credentials")
	}
	if creds.ConsumerKey == "" || creds.ConsumerSecret == "" || creds.AccessToken == "" || creds.AccessTokenSecret == "" {
		return fmt.Errorf("oauth1: consumer_key, consumer_secret, access_token, and access_token_secret are required")
	}
	nonce := creds.Nonce
	if nonce == "" {
		var err error
		nonce, err = oauth1Nonce()
		if err != nil {
			return fmt.Errorf("oauth1: nonce: %w", err)
		}
	}
	ts := creds.Timestamp
	if ts == "" {
		ts = strconv.FormatInt(time.Now().Unix(), 10)
	}
	oauth := map[string]string{
		"oauth_consumer_key":     creds.ConsumerKey,
		"oauth_nonce":            nonce,
		"oauth_signature_method": "HMAC-SHA1",
		"oauth_timestamp":        ts,
		"oauth_token":            creds.AccessToken,
		"oauth_version":          "1.0",
	}
	params, err := oauth1CollectParams(req.URL, oauth, contentType, body)
	if err != nil {
		return err
	}
	base := oauth1SignatureBase(req.Method, oauth1NormalizedURL(req.URL), oauth1ParamString(params))
	oauth["oauth_signature"] = oauth1Sign(base, creds.ConsumerSecret, creds.AccessTokenSecret)
	req.Header.Set("Authorization", oauth1AuthorizationHeader(oauth))
	return nil
}
