package extract

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestExtractEPUB(t *testing.T) {
	data := buildTestEPUB(t, `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`, `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <manifest>
    <item id="ch1" href="chapter.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="ch1"/>
  </spine>
</package>`, `<html><body><p>Hello EPUB</p></body></html>`)

	reg := NewRegistry(DefaultConfig())
	res, err := reg.Extract(data, "application/epub+zip")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Text, "Hello EPUB") {
		t.Fatalf("text: %q", res.Text)
	}
	if res.Language != "epub" {
		t.Fatalf("language: %q", res.Language)
	}
}

func buildTestEPUB(t *testing.T, container, opf, chapter string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"META-INF/container.xml": container,
		"OEBPS/content.opf":      opf,
		"OEBPS/chapter.xhtml":    chapter,
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
