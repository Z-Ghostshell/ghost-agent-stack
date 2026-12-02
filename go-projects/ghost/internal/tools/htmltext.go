package tools

import (
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// HTML → readable text for tool.web_read.
//
// A hand-rolled tokenizer walk rather than a readability library: the consumer is an
// LLM, which tolerates leftover nav cruft far better than a human reader does, so the
// marginal extraction quality is not worth several transitive modules and an
// OSS-whitelist conversation.
//
// Design notes worth knowing before editing:
//   - hrefs are dropped, anchor text is kept. On a nav-heavy page hrefs are the single
//     biggest token sink, and the model has tool.web_search for discovering URLs.
//   - headings become markdown (#..######) so the model has structure to cite.
//   - <header> is NOT dropped wholesale — a semantic <header> inside an <article>
//     usually holds the h1 and byline. Only a <header> that is a direct child of
//     <body> is treated as site chrome.

const (
	// htmlMaxInputBytes caps the *input* so a hostile server cannot exhaust memory
	// before output truncation has anything to truncate.
	htmlMaxInputBytes = 4 << 20 // 4 MiB
	htmlTruncSlack    = 64      // allow the in-flight line to finish past maxChars
)

// dropTags are elements whose entire subtree is discarded.
var dropTags = map[atom.Atom]struct{}{
	atom.Script:   {},
	atom.Style:    {},
	atom.Noscript: {},
	atom.Nav:      {},
	atom.Footer:   {},
	atom.Aside:    {},
	atom.Form:     {},
	atom.Svg:      {},
	atom.Iframe:   {},
	atom.Canvas:   {},
	atom.Template: {},
	atom.Button:   {},
	atom.Select:   {},
	atom.Textarea: {},
	atom.Dialog:   {},
	atom.Object:   {},
	atom.Embed:    {},
}

// blockTags end the current line when opened or closed.
var blockTags = map[atom.Atom]struct{}{
	atom.P: {}, atom.Div: {}, atom.Li: {}, atom.Br: {}, atom.Tr: {},
	atom.Section: {}, atom.Article: {}, atom.Blockquote: {}, atom.Pre: {},
	atom.Table: {}, atom.Dl: {}, atom.Dd: {}, atom.Dt: {}, atom.Hr: {},
	atom.Ul: {}, atom.Ol: {}, atom.Figure: {}, atom.Figcaption: {}, atom.Main: {},
	atom.H1: {}, atom.H2: {}, atom.H3: {}, atom.H4: {}, atom.H5: {}, atom.H6: {},
}

// headingLevel returns 1..6 for h1..h6, else 0.
func headingLevel(a atom.Atom) int {
	switch a {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	}
	return 0
}

// htmlToText extracts readable text from an HTML stream.
//
// It returns the document title (<title>, else the first h1), the extracted text, and
// whether extraction stopped early at maxChars. A malformed document is not an error:
// the tokenizer's best effort is returned, since a partially readable page still
// answers the model's question.
func htmlToText(r io.Reader, maxChars int) (title string, text string, truncated bool) {
	if maxChars <= 0 {
		maxChars = 1
	}
	z := html.NewTokenizer(io.LimitReader(r, htmlMaxInputBytes))

	var out strings.Builder  // finished lines
	var line strings.Builder // current line being assembled
	var titleBuf strings.Builder
	var firstH1 strings.Builder

	skipDepth := 0        // >0 while inside a dropped subtree
	var skipTag atom.Atom // the tag that opened the current skip
	inTitle := false      // inside <head><title>
	inBody := false       // <body> seen (for the <header> chrome heuristic)
	bodyDepth := 0        // element depth inside <body>
	capturingH1 := false  // filling firstH1 as the title fallback
	pendingCell := false  // a td/th has already been emitted on this row
	openHeaderChrome := 0 // depth-tracking for a body-level <header> being dropped
	sawAnyText := false

	// flush moves the current line into out, collapsing blank runs.
	flush := func() {
		s := strings.TrimSpace(line.String())
		line.Reset()
		if s == "" {
			return
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(s)
		sawAnyText = true
	}

	for {
		if out.Len() >= maxChars {
			truncated = true
			break
		}
		switch z.Next() {
		case html.ErrorToken:
			// io.EOF or a parse error; either way we return what we have.
			flush()
			return finishHTMLText(&titleBuf, &firstH1, &out, maxChars, truncated, sawAnyText)

		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			a := atom.Lookup(name)
			selfClosing := isVoidElement(a)

			if skipDepth > 0 {
				// Only the matching tag deepens the skip, so a stray nested tag of a
				// different name cannot unbalance the counter.
				if a == skipTag && !selfClosing {
					skipDepth++
				}
				continue
			}
			if openHeaderChrome > 0 {
				if a == atom.Header && !selfClosing {
					openHeaderChrome++
				}
				continue
			}

			switch a {
			case atom.Body:
				inBody = true
				continue
			case atom.Title:
				inTitle = true
				continue
			case atom.Header:
				// Site chrome (direct child of body) is dropped; an article header is kept.
				if inBody && bodyDepth == 0 && !selfClosing {
					openHeaderChrome = 1
					continue
				}
			}

			if _, drop := dropTags[a]; drop {
				if !selfClosing {
					skipDepth = 1
					skipTag = a
				}
				continue
			}

			if inBody && !selfClosing {
				bodyDepth++
			}

			if lvl := headingLevel(a); lvl > 0 {
				flush()
				line.WriteString(strings.Repeat("#", lvl))
				line.WriteByte(' ')
				if lvl == 1 && firstH1.Len() == 0 {
					capturingH1 = true
				}
				continue
			}

			switch a {
			case atom.Br:
				flush()
			case atom.Li:
				flush()
				line.WriteString("- ")
			case atom.Td, atom.Th:
				if pendingCell {
					line.WriteString(" | ")
				}
				pendingCell = true
			case atom.Tr:
				flush()
				pendingCell = false
			case atom.Img:
				// Alt text is the only readable part of an image and is often the caption.
				if hasAttr {
					if alt := attrValue(z, "alt"); alt != "" {
						writeInline(&line, alt)
					}
				}
			default:
				if _, isBlock := blockTags[a]; isBlock {
					flush()
				}
			}

		case html.EndTagToken:
			name, _ := z.TagName()
			a := atom.Lookup(name)

			if skipDepth > 0 {
				if a == skipTag {
					skipDepth--
					if skipDepth == 0 {
						skipTag = 0
					}
				}
				continue
			}
			if openHeaderChrome > 0 {
				if a == atom.Header {
					openHeaderChrome--
				}
				continue
			}

			switch a {
			case atom.Title:
				inTitle = false
				continue
			case atom.Body:
				inBody = false
				continue
			}

			if inBody && bodyDepth > 0 {
				bodyDepth--
			}

			if headingLevel(a) > 0 {
				capturingH1 = false
				flush()
				continue
			}
			if a == atom.Tr || a == atom.Table {
				pendingCell = false
			}
			if _, isBlock := blockTags[a]; isBlock {
				flush()
			}

		case html.TextToken:
			if skipDepth > 0 || openHeaderChrome > 0 {
				continue
			}
			raw := string(z.Text())
			if inTitle {
				titleBuf.WriteString(collapseWS(raw))
				continue
			}
			s := collapseWS(raw)
			if s == "" || s == " " {
				// Preserve a single separating space between inline elements.
				if s == " " && line.Len() > 0 {
					writeInline(&line, " ")
				}
				continue
			}
			writeInline(&line, s)
			if capturingH1 && firstH1.Len() < 300 {
				firstH1.WriteString(s)
			}
		}
	}

	flush()
	return finishHTMLText(&titleBuf, &firstH1, &out, maxChars, truncated, sawAnyText)
}

// finishHTMLText picks the title, applies the character cap, and reports truncation.
func finishHTMLText(titleBuf, firstH1, out *strings.Builder, maxChars int, truncated, sawAnyText bool) (string, string, bool) {
	title := strings.TrimSpace(collapseWS(titleBuf.String()))
	if title == "" {
		title = strings.TrimSpace(collapseWS(firstH1.String()))
	}
	text := out.String()
	if len(text) > maxChars+htmlTruncSlack {
		text = clipUTF8(text, maxChars)
		truncated = true
	}
	if !sawAnyText {
		text = strings.TrimSpace(text)
	}
	return title, text, truncated
}

// writeInline appends inline text, inserting a space when the previous character and
// the next one would otherwise run two words together.
func writeInline(line *strings.Builder, s string) {
	if s == "" {
		return
	}
	if line.Len() > 0 {
		prev := line.String()[line.Len()-1]
		if prev != ' ' && prev != '\n' && s[0] != ' ' && !strings.ContainsRune(".,;:!?)]}'\"", rune(s[0])) {
			line.WriteByte(' ')
		}
	} else if s[0] == ' ' {
		return
	}
	line.WriteString(s)
}

// collapseWS unescapes entities and collapses every whitespace run to one space.
// Leading and trailing whitespace collapse to a single space so inline word
// boundaries survive; callers TrimSpace at line boundaries.
func collapseWS(s string) string {
	s = html.UnescapeString(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		// U+00A0 NBSP and friends are whitespace for our purposes.
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == ' ' || r == '​' {
			space = true
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	if space {
		b.WriteByte(' ')
	}
	return b.String()
}

// attrValue returns the named attribute of the current token, or "".
func attrValue(z *html.Tokenizer, want string) string {
	for {
		k, v, more := z.TagAttr()
		if string(k) == want {
			return collapseWS(string(v))
		}
		if !more {
			return ""
		}
	}
}

// isVoidElement reports whether a never has an end tag, so it must not enter the
// skip-depth or body-depth counters.
func isVoidElement(a atom.Atom) bool {
	switch a {
	case atom.Area, atom.Base, atom.Br, atom.Col, atom.Embed, atom.Hr, atom.Img,
		atom.Input, atom.Link, atom.Meta, atom.Param, atom.Source, atom.Track, atom.Wbr:
		return true
	}
	return false
}

// clipUTF8 truncates s to at most n bytes without splitting a rune.
//
// Only a partial rune at the cut point is trimmed — at most 3 bytes. An earlier
// backtrack-while-invalid loop was both quadratic and destructive: a single invalid
// byte anywhere in the input (common in mislabelled text/plain responses) made
// ValidString false for every prefix, so it walked all the way to the empty string
// and silently discarded the whole page.
func clipUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	// A rune is at most 4 bytes, so a split can only affect the last 3.
	for i := 0; i < utf8.UTFMax-1 && len(s) > 0; i++ {
		if r, size := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || size > 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}
