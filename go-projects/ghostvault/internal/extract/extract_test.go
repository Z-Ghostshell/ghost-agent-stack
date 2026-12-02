package extract

import "testing"

func TestCodeExtractor_css(t *testing.T) {
	var e codeExtractor
	if !e.Supports("text/css") {
		t.Fatal("text/css should be supported")
	}
	res, err := e.Extract([]byte(".btn { color: red; }"), "text/css")
	if err != nil {
		t.Fatal(err)
	}
	if res.Language != "css" {
		t.Fatalf("language = %q, want css", res.Language)
	}
	if res.Text != ".btn { color: red; }" {
		t.Fatalf("text = %q", res.Text)
	}
}
