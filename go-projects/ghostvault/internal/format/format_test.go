package format

import "testing"

func TestResolve_override(t *testing.T) {
	cf, mime, err := Resolve("text/plain", "md", "code")
	if err != nil {
		t.Fatal(err)
	}
	if cf != FormatCode || mime != "text/plain" {
		t.Fatalf("got %q %q", cf, mime)
	}
}

func TestResolve_extension(t *testing.T) {
	cf, mime, err := Resolve("", "go", "")
	if err != nil || cf != FormatCode || mime != "application/x-go" {
		t.Fatalf("got %q %q err=%v", cf, mime, err)
	}
}

func TestSelectSplitMode(t *testing.T) {
	if SelectSplitMode(FormatMarkdown, true) != SplitMarkdownAware {
		t.Fatal("markdown+aware")
	}
	if SelectSplitMode(FormatCode, true) != SplitSliding {
		t.Fatal("code never markdown")
	}
}

func TestResolve_css(t *testing.T) {
	cf, mime, err := Resolve("", "css", "")
	if err != nil || cf != FormatCSS || mime != "text/css" {
		t.Fatalf("got %q %q err=%v", cf, mime, err)
	}
}

func TestEmbeddable_cssAndCode(t *testing.T) {
	if Embeddable(FormatCSS) {
		t.Fatal("css should not be embeddable")
	}
	if Embeddable(FormatCode) {
		t.Fatal("code should not be embeddable")
	}
	if !Embeddable(FormatMarkdown) {
		t.Fatal("markdown should be embeddable")
	}
}

func TestFromExtension_javaCpp(t *testing.T) {
	cf, mime, err := Resolve("", "java", "")
	if err != nil || cf != FormatCode || mime != "text/x-java-source" {
		t.Fatalf("java: got %q %q err=%v", cf, mime, err)
	}
	cf, mime, err = Resolve("", "cpp", "")
	if err != nil || cf != FormatCode || mime != "text/x-c++src" {
		t.Fatalf("cpp: got %q %q err=%v", cf, mime, err)
	}
}

func TestFromMIME_css(t *testing.T) {
	if FromMIME("text/css") != FormatCSS {
		t.Fatal("text/css should map to FormatCSS")
	}
}

func TestFromMIME_passwordBook(t *testing.T) {
	for _, mime := range []string{MIMEPasswordEntry, MIMEPasswordKeyring} {
		if cf := FromMIME(mime); cf != FormatData {
			t.Errorf("FromMIME(%q) = %q, want %q", mime, cf, FormatData)
		}
	}
}

func TestResolve_passwordEntryNoExtension(t *testing.T) {
	// Password-book entries are written to extension-less paths so that the MIME
	// determines the format. Verified here because Resolve consults ext *before*
	// mime.
	cf, mime, err := Resolve(MIMEPasswordEntry, "", "data")
	if err != nil {
		t.Fatal(err)
	}
	if cf != FormatData || mime != MIMEPasswordEntry {
		t.Fatalf("got %q %q", cf, mime)
	}
	// Same result without the explicit override, via FromMIME.
	cf, mime, err = Resolve(MIMEPasswordEntry, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if cf != FormatData || mime != MIMEPasswordEntry {
		t.Fatalf("no-override: got %q %q", cf, mime)
	}
}

// Extension wins over MIME in Resolve. This is exactly why entry paths must not
// carry an extension: a dotted entry name would silently misresolve the format.
func TestResolve_extensionBeatsMIME(t *testing.T) {
	cf, _, err := Resolve(MIMEPasswordEntry, "json", "")
	if err != nil {
		t.Fatal(err)
	}
	if cf != FormatData {
		t.Fatalf("got %q, want %q", cf, FormatData)
	}
	// A name like "my.account" yields ext "account" -> not a known extension.
	cf, _, err = Resolve(MIMEPasswordEntry, "account", "")
	if err != nil {
		t.Fatal(err)
	}
	if cf == FormatData {
		t.Fatal("expected an extension-derived format, not FormatData; entry paths must stay extension-less")
	}
}
