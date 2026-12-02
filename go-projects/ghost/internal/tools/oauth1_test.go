package tools

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// RFC 5849 appendix A.5.1 / common HMAC-SHA1 vector (Twitter-era docs).
func TestOAuth1Sign_KnownVector(t *testing.T) {
	creds := &OAuth1Credentials{
		ConsumerKey:       "xvz1evFS4wEEPTGEFPHBog",
		ConsumerSecret:    "kAcSOqF21Fu85e7zjz7ZN2U4ZRhfV3WpwPAoE3Z7kBw",
		AccessToken:       "370773112-GmHxMAgYyLbNEtIKZeRNFsMKPR9EyMZeS9weJAEb",
		AccessTokenSecret: "LswwdoUaIvS8ltyTt5jkRh4J50vUPVVHtR2YPi5kE",
		Nonce:             "kYjzVBB8Y0ZFabxSWbWovY3uYSQ2pTgmZeNu2VS4cg",
		Timestamp:         "1318622958",
	}
	u, err := url.Parse("https://api.twitter.com/1.1/statuses/update.json?include_entities=true")
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, u.String(), strings.NewReader("status=Hello%20Ladies%20%2B%20Gentlemen%2C%20a%20signed%20OAuth%20request%21"))
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("status=Hello%20Ladies%20%2B%20Gentlemen%2C%20a%20signed%20OAuth%20request%21")
	if err := signOAuth1Request(req, creds, "application/x-www-form-urlencoded", body); err != nil {
		t.Fatal(err)
	}
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "OAuth ") {
		t.Fatalf("Authorization = %q", auth)
	}
	const wantSig = "hCtSmYh+iHYCEqBWrE7C7hYmtUk="
	if !strings.Contains(auth, `oauth_signature="`+oauth1PercentEncode(wantSig)+`"`) {
		t.Fatalf("missing expected signature in %q", auth)
	}
}

func TestOAuth1Sign_JSONBodyExcludedFromBase(t *testing.T) {
	creds := &OAuth1Credentials{
		ConsumerKey:       "ck",
		ConsumerSecret:    "cs",
		AccessToken:       "at",
		AccessTokenSecret: "ats",
		Nonce:             "n",
		Timestamp:         "1",
	}
	req1, _ := http.NewRequest(http.MethodPost, "https://api.x.com/2/tweets", strings.NewReader(`{"text":"a"}`))
	req2, _ := http.NewRequest(http.MethodPost, "https://api.x.com/2/tweets", strings.NewReader(`{"text":"b"}`))
	if err := signOAuth1Request(req1, creds, "application/json", []byte(`{"text":"a"}`)); err != nil {
		t.Fatal(err)
	}
	if err := signOAuth1Request(req2, creds, "application/json", []byte(`{"text":"b"}`)); err != nil {
		t.Fatal(err)
	}
	if req1.Header.Get("Authorization") != req2.Header.Get("Authorization") {
		t.Fatal("JSON body must not affect oauth1 signature")
	}
}

func TestOAuth1PercentEncode(t *testing.T) {
	if got := oauth1PercentEncode("Ladies + Gentlemen"); got != "Ladies%20%2B%20Gentlemen" {
		t.Fatalf("got %q", got)
	}
}
