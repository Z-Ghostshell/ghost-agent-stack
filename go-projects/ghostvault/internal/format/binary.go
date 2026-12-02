package format

// binarySniffWindow is the number of leading bytes inspected by IsBinary.
// A NUL byte anywhere in this window is treated as a strong binary signal;
// it is also exactly what Postgres rejects when building a tsvector
// (ERROR: invalid byte sequence for encoding "UTF8": 0x00).
const binarySniffWindow = 512

// IsBinary reports whether data looks like a binary (non-text) payload that
// must not be chunked, embedded, or full-text indexed.
//
// The check is deliberately cheap and dependency-free: a NUL byte in the
// leading window. Text formats GhostVault indexes (plain/markdown/html/code/
// data) never contain NUL bytes, while images, PDFs-as-bytes, and other
// binary uploads reliably do within the first few hundred bytes.
//
// Classification is by content, not by declared MIME/extension — that is the
// whole point, since mislabeled binaries (e.g. a .png with no Content-Type)
// are what previously slipped through as text/plain and crashed indexing.
func IsBinary(data []byte) bool {
	n := len(data)
	if n > binarySniffWindow {
		n = binarySniffWindow
	}
	for i := 0; i < n; i++ {
		if data[i] == 0x00 {
			return true
		}
	}
	return false
}
