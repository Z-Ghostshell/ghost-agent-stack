package tools

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHTMLToTextDropsBoilerplate(t *testing.T) {
	t.Parallel()
	doc := `<html><head><style>.a{color:red}</style></head><body>
<nav><a href="/">Nav home</a></nav>
<p>Keep this sentence.</p>
<form><input name="q"><textarea>form junk</textarea></form>
<svg><text>svg junk</text></svg>
<noscript>noscript junk</noscript>
<button>button junk</button>
<select><option>option junk</option></select>
<p>Keep this other sentence.</p>
<footer>Copyright junk</footer>
<script>window.x = "script junk"</script>
</body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	for _, leaked := range []string{
		"color:red", "Nav home", "form junk", "svg junk", "noscript junk",
		"button junk", "option junk", "Copyright junk", "script junk",
	} {
		if strings.Contains(text, leaked) {
			t.Errorf("output leaked %q from a dropped element:\n%s", leaked, text)
		}
	}
	for _, want := range []string{"Keep this sentence.", "Keep this other sentence."} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

// A <header> that is site chrome (direct child of body) is dropped, but an article's
// own <header> holds the h1 and byline and must survive.
func TestHTMLToTextKeepsArticleHeaderDropsSiteChrome(t *testing.T) {
	t.Parallel()
	doc := `<html><body>
<header><nav>site chrome nav</nav><p>site chrome tagline</p></header>
<article>
  <header><h1>Real Article Title</h1><p>By Jane Doe</p></header>
  <p>Body text.</p>
</article>
</body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	if strings.Contains(text, "site chrome") {
		t.Errorf("body-level <header> should be dropped:\n%s", text)
	}
	for _, want := range []string{"# Real Article Title", "By Jane Doe", "Body text."} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestHTMLToTextHeadingsAsMarkdown(t *testing.T) {
	t.Parallel()
	doc := `<html><body><h1>One</h1><h2>Two</h2><h3>Three</h3><h6>Six</h6></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	for _, want := range []string{"# One", "## Two", "### Three", "###### Six"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing heading %q:\n%s", want, text)
		}
	}
}

// hrefs are the biggest token sink on a nav-heavy page and the model has
// tool.web_search for finding URLs, so anchor text is kept and the href dropped.
func TestHTMLToTextLinkTextKeptURLDropped(t *testing.T) {
	t.Parallel()
	doc := `<html><body><p>Prices are <a href="/very/long/tracking/path?utm=x">listed here</a> today.</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	if !strings.Contains(text, "listed here") {
		t.Errorf("anchor text dropped:\n%s", text)
	}
	if strings.Contains(text, "tracking") || strings.Contains(text, "utm=") {
		t.Errorf("href leaked into output:\n%s", text)
	}
	if !strings.Contains(text, "Prices are listed here today.") {
		t.Errorf("inline anchor did not splice cleanly:\n%s", text)
	}
}

func TestHTMLToTextEmptyAnchorSkipped(t *testing.T) {
	t.Parallel()
	doc := `<html><body><p>Before<a href="/x"></a>After</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)
	if strings.Contains(text, "  ") {
		t.Errorf("empty anchor produced a double space:\n%q", text)
	}
}

func TestHTMLToTextCollapsesWhitespace(t *testing.T) {
	t.Parallel()
	doc := "<html><body><p>a\t\t\tb\n\n\nc     d</p>\n\n\n<p>e</p>\n\n\n<p>f</p></body></html>"
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	if strings.Contains(text, "  ") {
		t.Errorf("whitespace run survived:\n%q", text)
	}
	if strings.Contains(text, "\n\n") {
		t.Errorf("blank-line run survived:\n%q", text)
	}
	if !strings.Contains(text, "a b c d") {
		t.Errorf("expected collapsed 'a b c d':\n%q", text)
	}
}

func TestHTMLToTextListsAndTables(t *testing.T) {
	t.Parallel()
	doc := `<html><body>
<ul><li>First item</li><li>Second item</li></ul>
<table><tr><th>Grade</th><th>Price</th></tr><tr><td>Used</td><td>$1,750</td></tr></table>
</body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	for _, want := range []string{"- First item", "- Second item", "Grade | Price", "Used | $1,750"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestHTMLToTextTitle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"title tag wins", `<html><head><title>  From Title </title></head><body><h1>From H1</h1></body></html>`, "From Title"},
		{"falls back to first h1", `<html><body><h1>From H1</h1><h1>Second H1</h1></body></html>`, "From H1"},
		{"empty when neither", `<html><body><p>text</p></body></html>`, ""},
	}
	for _, tc := range tests {
		got, _, _ := htmlToText(strings.NewReader(tc.doc), 20000)
		if got != tc.want {
			t.Errorf("%s: title = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHTMLToTextTitleNotInBody(t *testing.T) {
	t.Parallel()
	doc := `<html><head><title>Page Title</title></head><body><p>Body only.</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)
	if strings.Contains(text, "Page Title") {
		t.Errorf("<title> text should not appear in the body text:\n%s", text)
	}
}

func TestHTMLToTextTruncatesAtMaxChars(t *testing.T) {
	t.Parallel()
	doc := "<html><body>" + strings.Repeat("<p>0123456789</p>", 5000) + "</body></html>"
	_, text, truncated := htmlToText(strings.NewReader(doc), 1000)

	if !truncated {
		t.Error("truncated = false, want true")
	}
	if len(text) > 1000+htmlTruncSlack {
		t.Errorf("len(text) = %d, want <= %d", len(text), 1000+htmlTruncSlack)
	}
}

// A byte-based cut must not split a multi-byte rune into a replacement char.
func TestHTMLToTextTruncationKeepsValidUTF8(t *testing.T) {
	t.Parallel()
	doc := "<html><body><p>" + strings.Repeat("日本語テキスト", 500) + "</p></body></html>"
	for _, max := range []int{100, 101, 102, 999} {
		_, text, _ := htmlToText(strings.NewReader(doc), max)
		if !utf8.ValidString(text) {
			t.Errorf("maxChars=%d produced invalid UTF-8", max)
		}
		if strings.ContainsRune(text, '\uFFFD') {
			t.Errorf("maxChars=%d produced a replacement char", max)
		}
	}
}

func TestHTMLToTextEntities(t *testing.T) {
	t.Parallel()
	doc := `<html><body><p>Tom &amp; Jerry&#39;s &quot;price&quot; is &pound;5&nbsp;each &ndash; cheap</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	for _, want := range []string{"Tom & Jerry's", `"price"`, "£5 each", "– cheap"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing unescaped %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "&amp;") || strings.Contains(text, "&nbsp;") {
		t.Errorf("entity survived unescaping:\n%s", text)
	}
}

// Real pages are malformed constantly; the extractor must degrade, not panic or hang.
func TestHTMLToTextMalformedHTML(t *testing.T) {
	t.Parallel()
	cases := []string{
		`<div><script>var a = "</p>";<p>after</p></div></span></body>`,
		`<html><body><p>unclosed paragraph`,
		`<<<>>><p>weird</p>`,
		`<table><tr><td>no close`,
		`<h1>heading never closed<p>then a para`,
		`plain text with no tags at all`,
		`<html><body><nav><nav><nav>deeply nested drop</nav></nav>`,
		"",
	}
	for i, doc := range cases {
		title, text, _ := htmlToText(strings.NewReader(doc), 5000)
		// Assertion is "did not panic or hang"; also sanity-check UTF-8 validity.
		if !utf8.ValidString(text) || !utf8.ValidString(title) {
			t.Errorf("case %d produced invalid UTF-8", i)
		}
	}
}

// An unclosed drop tag must not swallow the rest of the document forever, and a
// stray nested tag of a different name must not unbalance the skip counter.
func TestHTMLToTextNestedDropTags(t *testing.T) {
	t.Parallel()
	doc := `<html><body>
<p>before</p>
<nav><div><span>nav inner</span></div><nav>inner nav</nav></nav>
<p>after</p>
</body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	if strings.Contains(text, "nav inner") || strings.Contains(text, "inner nav") {
		t.Errorf("nested nav content leaked:\n%s", text)
	}
	for _, want := range []string{"before", "after"} {
		if !strings.Contains(text, want) {
			t.Errorf("content after a nested drop tag was lost (%q missing):\n%s", want, text)
		}
	}
}

func TestHTMLToTextImageAltKept(t *testing.T) {
	t.Parallel()
	doc := `<html><body><p><img src="/chart.png" alt="Price chart 2026"> shows the trend.</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	if !strings.Contains(text, "Price chart 2026") {
		t.Errorf("img alt text dropped:\n%s", text)
	}
	if strings.Contains(text, "chart.png") {
		t.Errorf("img src leaked:\n%s", text)
	}
}

// A void element must not enter the depth counters, or every following <br>/<img>
// would unbalance them.
func TestHTMLToTextVoidElementsDoNotUnbalance(t *testing.T) {
	t.Parallel()
	doc := `<html><body><p>one<br>two<br/>three</p><hr><img src="x.png"><p>four</p></body></html>`
	_, text, _ := htmlToText(strings.NewReader(doc), 20000)

	for _, want := range []string{"one", "two", "three", "four"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q after void elements:\n%s", want, text)
		}
	}
}

func TestHTMLToTextZeroMaxChars(t *testing.T) {
	t.Parallel()
	// maxChars <= 0 is clamped rather than producing an infinite loop or a panic.
	_, text, truncated := htmlToText(strings.NewReader("<p>hello world</p>"), 0)
	if !truncated {
		t.Error("truncated = false, want true for maxChars=0")
	}
	if len(text) > htmlTruncSlack+1 {
		t.Errorf("len(text) = %d, want tiny", len(text))
	}
}

func TestClipUTF8(t *testing.T) {
	t.Parallel()
	if got := clipUTF8("hello", 10); got != "hello" {
		t.Errorf("clipUTF8 shorter-than-n = %q, want unchanged", got)
	}
	if got := clipUTF8("hello", 3); got != "hel" {
		t.Errorf("clipUTF8 ascii = %q, want %q", got, "hel")
	}
	// "日" is 3 bytes: cutting at 2 must back off to empty, not emit a partial rune.
	if got := clipUTF8("日本", 2); got != "" {
		t.Errorf("clipUTF8 mid-rune = %q, want empty", got)
	}
	if got := clipUTF8("日本", 3); got != "日" {
		t.Errorf("clipUTF8 rune boundary = %q, want %q", got, "日")
	}
}

// Regression: an earlier backtrack-while-invalid loop walked the whole string when the
// input contained an invalid byte ANYWHERE (common in mislabelled text/plain), which
// was both quadratic and destructive — a single stray 0xFF near the start silently
// discarded an entire page. Only a partial rune at the cut point may be trimmed.
func TestClipUTF8InvalidByteDoesNotDestroyString(t *testing.T) {
	t.Parallel()
	for _, at := range []int{0, 1, 1000, 30000, 59999} {
		s := strings.Repeat("a", at) + "\xff" + strings.Repeat("a", 70000)
		got := clipUTF8(s, 60000)
		if len(got) < 59000 {
			t.Errorf("invalid byte at %d: len = %d, want ~60000 (the clip ate the string)", at, len(got))
		}
	}
}

func TestClipUTF8TrimsAtMostThreeBytes(t *testing.T) {
	t.Parallel()
	// Cutting mid-rune trims only the partial rune, never more.
	s := strings.Repeat("a", 100) + "日本語"
	for n := 100; n <= 109; n++ {
		got := clipUTF8(s, n)
		if n-len(got) > utf8.UTFMax-1 {
			t.Errorf("clipUTF8(n=%d) trimmed %d bytes, want <= 3", n, n-len(got))
		}
		if !utf8.ValidString(got) {
			t.Errorf("clipUTF8(n=%d) produced invalid UTF-8", n)
		}
	}
}

func TestCollapseWS(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"a  b", "a b"},
		{"a\t\nb", "a b"},
		{"  lead", " lead"},
		{"trail  ", "trail "},
		{"\u00a0nbsp\u00a0", " nbsp "},
		{"&amp;", "&"},
		{"", ""},
		{"   ", " "},
	}
	for _, tc := range tests {
		if got := collapseWS(tc.in); got != tc.want {
			t.Errorf("collapseWS(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
