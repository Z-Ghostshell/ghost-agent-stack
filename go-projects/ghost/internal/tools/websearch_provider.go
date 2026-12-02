package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
)

// Pluggable backends for tool.web_search.
//
// SerpAPI is preferred because it returns real organic result URLs the model can hand
// to tool.web_read and cite. Gemini google_search grounding is the fallback so the
// tool works with no new credential at all — it costs source snippets (grounding
// returns one answer paragraph, not per-result text) but still yields usable URLs.
//
// Both render through formatWebResults so the model cannot tell the backends apart
// structurally; only the footer names the provider.

const (
	serpAPIDefaultBase  = "https://serpapi.com/search.json"
	webSearchDefaultN   = 6
	webSearchMaxN       = 10
	webSearchMaxSnippet = 300 // runes, per result
	webOutputMaxBytes   = 65536
	serpAPITimeout      = 20 * time.Second
	groundingTimeout    = 60 * time.Second
)

// webResult is one ranked hit, independent of which backend produced it.
type webResult struct {
	Title   string
	URL     string
	Snippet string
}

// webSearchProvider is a search backend. Name() appears in the output footer so an
// operator reading a transcript can tell which backend actually ran.
type webSearchProvider interface {
	Name() string
	Search(ctx context.Context, query string, n int) ([]webResult, error)
}

// serpAPIBase returns the SerpAPI endpoint, overridable for a self-hosted or
// compatible backend. Operator-set, so it deliberately bypasses the outbound URL
// guard — pointing this at an in-cluster SearXNG is legitimate config, not SSRF.
func serpAPIBase() string {
	if b := strings.TrimSpace(os.Getenv("SERPAPI_BASE_URL")); b != "" {
		return strings.TrimRight(b, "/")
	}
	return serpAPIDefaultBase
}

// ── SerpAPI ──────────────────────────────────────────────────────────────────

type serpAPIProvider struct {
	apiKey  string
	apiBase string
	client  *http.Client
}

func newSerpAPIProvider(apiBase, apiKey string) *serpAPIProvider {
	return &serpAPIProvider{
		apiKey:  apiKey,
		apiBase: apiBase,
		client:  &http.Client{Timeout: serpAPITimeout},
	}
}

func (p *serpAPIProvider) Name() string { return "serpapi" }

type serpResponse struct {
	Error          string         `json:"error"`
	OrganicResults []serpOrganic  `json:"organic_results"`
	AnswerBox      *serpAnswerBox `json:"answer_box"`
}

type serpOrganic struct {
	Position int    `json:"position"`
	Title    string `json:"title"`
	Link     string `json:"link"`
	Snippet  string `json:"snippet"`
}

type serpAnswerBox struct {
	Title   string `json:"title"`
	Answer  string `json:"answer"`
	Snippet string `json:"snippet"`
	Link    string `json:"link"`
}

func (p *serpAPIProvider) Search(ctx context.Context, query string, n int) ([]webResult, error) {
	endpoint, err := url.Parse(p.apiBase)
	if err != nil {
		return nil, fmt.Errorf("invalid SERPAPI_BASE_URL %q: %w", p.apiBase, err)
	}
	q := endpoint.Query()
	q.Set("engine", "google")
	q.Set("q", query)
	q.Set("num", strconv.Itoa(n))
	q.Set("api_key", p.apiKey)
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, redactSecret(err, p.apiKey)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		// net/http wraps failures in *url.Error, whose Error() embeds the full URL —
		// including ?api_key=. This error becomes model-visible tool output, so the
		// key must be scrubbed before it can be echoed back into the transcript.
		return nil, redactSecret(err, p.apiKey)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		// SerpAPI puts a human-readable reason in the body on 4xx.
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, firstLine(string(body), 200))
	}

	var sr serpResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	// SerpAPI reports quota and key errors with HTTP 200 and an "error" field.
	if strings.TrimSpace(sr.Error) != "" {
		return nil, fmt.Errorf("%s", sr.Error)
	}

	organic := append([]serpOrganic(nil), sr.OrganicResults...)
	sort.SliceStable(organic, func(i, j int) bool { return organic[i].Position < organic[j].Position })

	results := make([]webResult, 0, n+1)
	// An answer box is Google's own direct answer — usually exactly the number the
	// model is looking for, so surface it first rather than burying it.
	if box := sr.AnswerBox; box != nil {
		text := strings.TrimSpace(box.Answer)
		if text == "" {
			text = strings.TrimSpace(box.Snippet)
		}
		if text != "" {
			title := strings.TrimSpace(box.Title)
			if title == "" {
				title = "direct answer"
			}
			results = append(results, webResult{
				Title:   "Answer box: " + title,
				URL:     strings.TrimSpace(box.Link),
				Snippet: text,
			})
		}
	}
	for _, o := range organic {
		if strings.TrimSpace(o.Link) == "" {
			continue
		}
		results = append(results, webResult{
			Title:   strings.TrimSpace(o.Title),
			URL:     strings.TrimSpace(o.Link),
			Snippet: strings.TrimSpace(o.Snippet),
		})
	}
	if len(results) > n {
		results = results[:n]
	}
	return results, nil
}

// ── Gemini google_search grounding ───────────────────────────────────────────

type geminiGroundingProvider struct {
	apiKey    string
	useBearer bool
	model     string
	apiBase   string
	client    *http.Client
}

func newGeminiGroundingProvider(apiBase, apiKey string, useBearer bool) *geminiGroundingProvider {
	return &geminiGroundingProvider{
		apiKey:    apiKey,
		useBearer: useBearer,
		model:     googleSearchDefaultModel,
		apiBase:   apiBase,
		client:    &http.Client{Timeout: groundingTimeout},
	}
}

func (p *geminiGroundingProvider) Name() string { return "gemini-grounding" }

func (p *geminiGroundingProvider) Search(ctx context.Context, query string, n int) ([]webResult, error) {
	// Ask for sources rather than an answer: we want the grounding chunks, and a
	// source-shaped prompt makes the model search more and editorialize less.
	prompt := fmt.Sprintf(
		"Find the top %d web sources that answer: %s\n\n"+
			"Summarize what the sources collectively say in at most 4 sentences. "+
			"Do not speculate beyond the sources.", n, query)

	reqBody := gsRequest{
		Contents: []gsContent{{Role: "user", Parts: []gsPart{{Text: prompt}}}},
		Tools:    []gsTool{{GoogleSearch: &gsGoogleSearch{}}},
	}
	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	endpoint := geminiGenerateContentURL(p.apiBase, p.model, p.apiKey, p.useBearer)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, redactSecret(err, p.apiKey)
	}
	req.Header.Set("Content-Type", "application/json")
	if p.useBearer {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		// *url.Error embeds the URL, which carries ?key= on the direct-Google path.
		return nil, redactSecret(err, p.apiKey)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, firstLine(string(body), 300))
	}

	var gr gsResponse
	if err := json.Unmarshal(body, &gr); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if gr.Error != nil {
		return nil, fmt.Errorf("%s", gr.Error.Message)
	}
	if len(gr.Candidates) == 0 {
		return nil, nil
	}

	cand := gr.Candidates[0]
	var answer strings.Builder
	for _, part := range cand.Content.Parts {
		answer.WriteString(part.Text)
	}
	if cand.GroundingMetadata == nil {
		return nil, nil
	}

	results := make([]webResult, 0, n)
	for _, chunk := range cand.GroundingMetadata.GroundingChunks {
		if chunk.Web == nil || strings.TrimSpace(chunk.Web.URI) == "" {
			continue
		}
		results = append(results, webResult{
			Title: strings.TrimSpace(chunk.Web.Title),
			URL:   strings.TrimSpace(chunk.Web.URI),
		})
		if len(results) >= n {
			break
		}
	}
	// Grounding gives no per-chunk snippets, so the shared answer paragraph rides on
	// the first result. The output footer tells the model snippets are unreliable, so
	// this asymmetry with SerpAPI does not mislead it.
	if len(results) > 0 {
		results[0].Snippet = strings.TrimSpace(answer.String())
	}
	return results, nil
}

// geminiGenerateContentURL builds the REST endpoint, appending ?key= only when the
// credential is a Google key. Router-supplied credentials go in an Authorization
// header instead, because the router's inbound auth rejects the query parameter.
func geminiGenerateContentURL(apiBase, model, apiKey string, useBearer bool) string {
	base := fmt.Sprintf("%s/%s:generateContent", strings.TrimRight(apiBase, "/"), model)
	if useBearer {
		return base
	}
	return base + "?key=" + url.QueryEscape(apiKey)
}

// newWebSearchProvider picks the backend: SerpAPI when SERPAPI_API_KEY is set, else
// Gemini google_search grounding (which works off GOOGLE_API_KEY or the shared
// llm-router key, so no new credential is needed to ship this).
//
// Selection happens once, when the agent's tool registry is built. Global devtools
// secrets are applied to the process env before any registry exists, so a
// dashboard-provisioned key is picked up — but adding one later needs a Ghost
// restart, same as GOOGLE_API_KEY today.
func newWebSearchProvider() webSearchProvider {
	if k := strings.TrimSpace(os.Getenv("SERPAPI_API_KEY")); k != "" {
		return newSerpAPIProvider(serpAPIBase(), k)
	}
	return newGeminiGroundingProvider(llm.GeminiModelsBaseURL(), llm.GeminiAPIKey(), llm.GeminiUsesRouterAuth())
}

// formatWebResults renders results identically for every backend. Only the footer
// differs, naming the provider.
func formatWebResults(query, provider string, results []webResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Web search: %s\n", query)
	if len(results) == 0 {
		b.WriteString("\nNo results.")
		return b.String()
	}
	for i, r := range results {
		title := r.Title
		if title == "" {
			title = r.URL
		}
		fmt.Fprintf(&b, "\n[%d] %s\n", i+1, title)
		if r.URL != "" {
			fmt.Fprintf(&b, "    %s\n", r.URL)
		}
		snippet := clipRunes(collapseWS(r.Snippet), webSearchMaxSnippet)
		snippet = strings.TrimSpace(snippet)
		if snippet == "" {
			// A literal marker, not cosmetic: SerpAPI omits the snippet on a sizeable
			// share of real hits, and a blank indented line reads as broken output.
			b.WriteString("    (no snippet)\n")
			continue
		}
		for _, l := range wrapText(snippet, 90) {
			fmt.Fprintf(&b, "    %s\n", l)
		}
	}
	fmt.Fprintf(&b, "\n%d result%s via %s. Snippets are excerpts — use tool.web_read on a URL before quoting it.",
		len(results), plural(len(results)), provider)
	return clipOutput(b.String(), webOutputMaxBytes)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// clipOutput caps a tool result at n bytes without splitting a rune.
func clipOutput(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return clipUTF8(s, n) + "\n... (truncated)"
}

// clipRunes truncates to at most n runes, appending an ellipsis when it cuts.
func clipRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return strings.TrimSpace(string(runes[:n])) + "…"
}

// wrapText soft-wraps on spaces at width columns. A word longer than width is left
// on its own line rather than broken (URLs and identifiers stay copy-pasteable).
func wrapText(s string, width int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) > width {
			lines = append(lines, cur)
			cur = w
			continue
		}
		cur += " " + w
	}
	return append(lines, cur)
}

// redactSecret replaces every occurrence of secret in err's message with a marker.
//
// Provider errors become model-visible tool output, and net/http wraps transport
// failures in *url.Error, whose Error() prints the full request URL — including the
// api_key / key query parameter. Without this, a DNS failure or timeout would paste
// the search provider's credential straight into the agent's context, where it lands
// in the dialog transcript and any downstream vault note.
func redactSecret(err error, secret string) error {
	if err == nil {
		return nil
	}
	// A very short "secret" (empty, or a test placeholder) would redact unrelated
	// substrings, so only scrub values long enough to be a real credential.
	if len(strings.TrimSpace(secret)) < 8 {
		return err
	}
	msg := err.Error()
	if !strings.Contains(msg, secret) {
		return err
	}
	return fmt.Errorf("%s", strings.ReplaceAll(msg, secret, "[redacted]"))
}

// firstLine returns the first line of s, clipped to max bytes — for folding an
// upstream error body into a one-line message.
func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return clipUTF8(s, max)
}
