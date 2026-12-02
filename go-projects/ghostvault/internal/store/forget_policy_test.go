package store

import (
	"encoding/json"
	"testing"
)

func TestValidateForgetPolicy(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"empty", "", false},
		{"null", "null", false},
		{"ttl-ok", `{"kind":"ttl","ttl_seconds":3600}`, false},
		{"ttl-missing-seconds", `{"kind":"ttl"}`, true},
		{"ttl-zero-seconds", `{"kind":"ttl","ttl_seconds":0}`, true},
		{"ttl-negative", `{"kind":"ttl","ttl_seconds":-1}`, true},
		{"unknown-kind", `{"kind":"sliding"}`, true},
		{"bad-json", `{not-json`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateForgetPolicy(json.RawMessage(tc.raw))
			if (err != nil) != tc.wantErr {
				t.Fatalf("got err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}
