package store

import "testing"

func TestEscapeLikePrefix(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"__user_dialog/abc/", `\_\_user\_dialog/abc/`},
		{"plain/path/", "plain/path/"},
		{`a%b_c\d`, `a\%b\_c\\d`},
		{"", ""},
	}
	for _, tc := range cases {
		if got := EscapeLikePrefix(tc.in); got != tc.want {
			t.Errorf("EscapeLikePrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
