package extract

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestExtractPDF_textLayer(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext not installed")
	}
	if _, err := exec.LookPath("pdfinfo"); err != nil {
		t.Skip("pdfinfo not installed")
	}

	// Generate in-memory — never commit *.pdf fixtures (repo tracks them via Git LFS).
	data := buildTestPDF(t, "Hello PDF")

	reg := NewRegistry(DefaultConfig())
	res, err := reg.Extract(data, "application/pdf")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(res.Text), "hello") {
		t.Fatalf("expected hello in text, got: %q", res.Text)
	}
	if res.Stats == nil || res.Stats.Pages < 1 {
		t.Fatalf("stats: %+v", res.Stats)
	}
}

// buildTestPDF returns a minimal single-page PDF with a Helvetica text layer.
// Kept in-test so we never check binary PDF fixtures into the LFS-tracked tree.
func buildTestPDF(t *testing.T, text string) []byte {
	t.Helper()
	if text == "" {
		t.Fatal("text must be non-empty")
	}
	// PDF string literals: escape \, (, )
	escaped := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)").Replace(text)
	stream := fmt.Sprintf("BT /F1 24 Tf 50 80 Td (%s) Tj ET\n", escaped)

	var b strings.Builder
	writeObj := func(n int, body string) int {
		offset := b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
		return offset
	}

	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 6)
	offsets[1] = writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	offsets[2] = writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	offsets[3] = writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 144] /Contents 4 0 R /Resources<< /Font<< /F1 5 0 R >> >> >>")
	offsets[4] = writeObj(4, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	offsets[5] = writeObj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	xrefStart := b.Len()
	fmt.Fprintf(&b, "xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&b, "trailer<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefStart)
	return []byte(b.String())
}
