package api

import "testing"

func TestParseListLimit(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int
	}{
		{"absent", "", defaultListLimit},
		{"blank", "   ", defaultListLimit},
		{"explicit", "50", 50},
		{"padded", " 50 ", 50},
		{"max", "1000", maxListLimit},
		// Clamped at parse time, NOT handed to the store as-is: the store maps
		// limit > 1000 back to 200, so passing this through would make a larger
		// request return fewer rows.
		{"over max clamps to max", "5000", maxListLimit},
		{"zero", "0", defaultListLimit},
		{"negative", "-1", defaultListLimit},
		{"garbage", "abc", defaultListLimit},
		{"float", "12.5", defaultListLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseListLimit(tc.raw); got != tc.want {
				t.Fatalf("parseListLimit(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}
