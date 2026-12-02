package format

import (
	"bytes"
	"testing"
)

func TestIsBinary(t *testing.T) {
	pngMagic := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	jpegMagic := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 0x4A, 0x46, 0x49, 0x46}

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"png magic", pngMagic, true},
		{"jpeg magic", jpegMagic, true},
		{"nul byte mid buffer", append([]byte("hello"), 0x00, 'w', 'o', 'r', 'l', 'd'), true},
		{"empty", nil, false},
		{"plain text", []byte("the quick brown fox"), false},
		{"markdown", []byte("# Title\n\nsome **bold** text\n"), false},
		{"utf8 multibyte", []byte("héllo wörld — 日本語"), false},
		{"code", []byte("func main() { fmt.Println(\"hi\") }"), false},
		{"nul just past window", append(bytes.Repeat([]byte("a"), binarySniffWindow), 0x00), false},
		{"nul at window edge", append(bytes.Repeat([]byte("a"), binarySniffWindow-1), 0x00), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBinary(tc.data); got != tc.want {
				t.Fatalf("IsBinary(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
