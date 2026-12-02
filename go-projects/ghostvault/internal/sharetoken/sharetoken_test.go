package sharetoken

import "testing"

func TestNormalize(t *testing.T) {
	if got := Normalize("  My-Slug  "); got != "My-Slug" {
		t.Fatalf("Normalize() = %q, want My-Slug", got)
	}
}

func TestValidate(t *testing.T) {
	cases := []struct {
		token string
		ok    bool
	}{
		{"abc", true},
		{"my-note-2026", true},
		{"a1b", true},
		{"ab", false},
		{"My-Slug", true},
		{"-bad", false},
		{"bad-", false},
		{"has--dash", false},
		{"meta", false},
	}
	for _, tc := range cases {
		token := Normalize(tc.token)
		err := Validate(token)
		if tc.ok && err != nil {
			t.Fatalf("Validate(%q) = %v, want nil", tc.token, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("Validate(%q) = nil, want error", tc.token)
		}
	}
}

func TestAvailabilityReason(t *testing.T) {
	token, reason := AvailabilityReason("demo-note")
	if token != "demo-note" || reason != "" {
		t.Fatalf("AvailabilityReason(demo-note) = (%q, %q)", token, reason)
	}
	for _, reserved := range []string{"meta", "Meta", "NOTES"} {
		_, reason = AvailabilityReason(reserved)
		if reason != "reserved" {
			t.Fatalf("AvailabilityReason(%q) reason = %q, want reserved", reserved, reason)
		}
	}
	_, reason = AvailabilityReason("!!")
	if reason != "invalid" {
		t.Fatalf("AvailabilityReason(!!) reason = %q, want invalid", reason)
	}
}
