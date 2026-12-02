package extract

import (
	"regexp"
	"strings"
)

var (
	htmlScriptRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	htmlTagRe    = regexp.MustCompile(`(?s)<[^>]+>`)
	whitespaceRe = regexp.MustCompile(`[\t\f\v ]+`)
	newlineRe    = regexp.MustCompile(`\n{3,}`)
)

// StripHTML removes tags and collapses whitespace from HTML/XHTML content.
func StripHTML(data []byte) string {
	text := string(data)
	text = htmlScriptRe.ReplaceAllString(text, " ")
	text = htmlTagRe.ReplaceAllString(text, " ")
	text = whitespaceRe.ReplaceAllString(text, " ")
	text = newlineRe.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}
