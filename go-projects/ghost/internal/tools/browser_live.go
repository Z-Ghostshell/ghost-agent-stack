package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	browserLiveDefaultTimeout = 60 * time.Second
	browserLiveMaxBodyBytes   = 2 << 20 // 2 MiB — screenshots plus page text
	extractDefaultMaxChars    = 16_000
	extractMinMaxChars        = 500
	extractMaxMaxChars        = 60_000
	waitDefaultMs             = 1_000
	waitMinMs                 = 200
	waitMaxMs                 = 5_000
	collectDefaultLimit       = 50
	collectMaxLimit           = 200
	collectMaxOffset          = 10_000
	collectDefaultCharsField  = 2_000
	collectMaxCharsField      = 8_000
	expandDefaultMaxClicks    = 40
	expandMaxClicks           = 80
	autoscrollDefaultMax      = 40
	autoscrollMaxScrolls      = 80
	autoscrollDefaultTarget   = 100
	autoscrollMaxTarget       = 500
	settleDefaultMs           = 400
	settleMinMs               = 200
	settleMaxMs               = 2_000
	outlineDefaultMinOcc      = 3
	outlineMaxMinOcc          = 20
)

// BrowserLiveTool controls the user's Chrome tab(s) via a browser bridge
// (local Electron :2370 or cloud ghost-agent-backend relay).
type BrowserLiveTool struct {
	baseURL       string
	agentID       string
	serviceKey    string
	credentialKey string
	client        *http.Client
}

func NewBrowserLiveTool(agentID string) *BrowserLiveTool {
	base := strings.TrimSpace(os.Getenv("GHOST_BROWSER_BRIDGE_URL"))
	if base == "" {
		base = "http://host.docker.internal:2370"
	}
	return &BrowserLiveTool{
		baseURL:       strings.TrimRight(base, "/"),
		agentID:       agentID,
		serviceKey:    strings.TrimSpace(os.Getenv("GHOST_BROWSER_BRIDGE_SERVICE_KEY")),
		credentialKey: strings.TrimSpace(os.Getenv("GHOST_BROWSER_BRIDGE_CREDENTIAL_KEY")),
		client:        &http.Client{Timeout: browserLiveDefaultTimeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (t *BrowserLiveTool) SetBaseURL(base string) { t.baseURL = strings.TrimRight(base, "/") }

func (t *BrowserLiveTool) SetServiceKey(key string) { t.serviceKey = strings.TrimSpace(key) }

func (t *BrowserLiveTool) Name() string    { return "tool.browser_live" }
func (t *BrowserLiveTool) ActionCost() int { return 8 }

// browserLiveActions is the Spec enum. ActionCosts derives rates from
// browserLiveActionCost so the briefing table cannot drift from Execute.
var browserLiveActions = []string{
	"state", "extract", "wait", "navigate", "click", "type",
	"scroll", "tabs", "open", "close",
	"outline", "collect", "expand", "autoscroll",
}

func (t *BrowserLiveTool) ActionCosts() map[string]int {
	out := make(map[string]int, len(browserLiveActions))
	for _, action := range browserLiveActions {
		out[action] = browserLiveActionCost(action)
	}
	return out
}
func (t *BrowserLiveTool) Description() string {
	return "Control the user's Chrome tab(s) via Ghost Hand. " +
		"action state returns viewport click targets (indexes), not page prose. " +
		"To quote or summarize visible text, call extract (optional scope viewport|full, max_chars, query hint). " +
		"For multi-item harvest use outline (page skeleton + expand controls), " +
		"autoscroll (scroll until count_selector reaches target_count), " +
		"expand (batch-click collapsed controls), and collect (structured items). " +
		"collect fields is an array of {name, selector, attr}. " +
		"selector \"\" means the item element itself; attr \"\" means visible text. " +
		"Example: {\"name\":\"author\",\"selector\":\"\",\"attr\":\"author\"} reads the item's author attribute; " +
		"{\"name\":\"content\",\"selector\":\"[slot=\\\"comment\\\"]\",\"attr\":\"\"} reads descendant text. " +
		"Screenshots are unavailable because pixels cannot be safely masked. Editable values are never observations. " +
		"Credentials require trusted password-book approval, never type.text; credential tabs require manual takeover after filling. " +
		"wait pauses for SPA hydration then returns state. " +
		"Do not rewrite the armed tab to a scraper-friendly mirror or API URL unless the user or an activated site skill says so. " +
		"Use action tabs to list captured tabs (auto-capture). Use open with url to create a new tab (auto-capture only); navigate changes an existing tab. " +
		"Use close with tab_id to close a captured or attached tab. " +
		"After open, pass tab_id. Omit tab_id for the focused or attached tab (required for close)."
}

func (t *BrowserLiveTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"description": "Browser action to perform",
					"enum": []string{
						"state", "extract", "wait", "navigate", "click", "type",
						"scroll", "tabs", "open", "close",
						"outline", "collect", "expand", "autoscroll",
					},
				},
				"index": map[string]any{
					"type":        "integer",
					"description": "Interactive element index from the last state snapshot (required for click/type)",
				},
				"text": map[string]any{
					"type":        "string",
					"description": "Text to type (required for type action)",
				},
				"url": map[string]any{
					"type":        "string",
					"description": "URL to load (required for navigate and open)",
				},
				"delta_y": map[string]any{
					"type":        "integer",
					"description": "Vertical scroll amount in pixels (optional for scroll, default 400)",
				},
				"tab_id": map[string]any{
					"type":        "integer",
					"description": "Target tab id from action tabs. Required for close. Omit to use the focused captured tab, or the attached tab in manual mode.",
				},
				"scope": map[string]any{
					"type":        "string",
					"description": "extract only: viewport (default) or full page text",
					"enum":        []string{"viewport", "full"},
				},
				"max_chars": map[string]any{
					"type":        "integer",
					"description": "extract only: max characters of page text (500-60000, default 16000)",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "extract only: hint echoed in the header so you can focus on a topic; the page text is not filtered in the extension",
				},
				"wait_ms": map[string]any{
					"type":        "integer",
					"description": "wait only: milliseconds to pause (200-5000, default 1000) before returning state",
				},
				"selector": map[string]any{
					"type":        "string",
					"description": "collect/expand: CSS selector for items or click targets. Shadow DOM is pierced. collect requires this.",
				},
				"fields": map[string]any{
					"type": "array",
					"description": "collect: field extraction specs. name is the output column. " +
						"selector is a CSS selector relative to the item; \"\" means the item element itself. " +
						"attr reads that attribute; \"\" means visible text.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name":     map[string]any{"type": "string"},
							"selector": map[string]any{"type": "string"},
							"attr":     map[string]any{"type": "string"},
						},
						"required":             []string{"name", "selector", "attr"},
						"additionalProperties": false,
					},
				},
				"offset": map[string]any{
					"type":        "integer",
					"description": "collect: skip this many unique items (default 0)",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "collect: max items to return (1-200, default 50)",
				},
				"dedupe_by": map[string]any{
					"type":        "string",
					"description": "collect: field name used as uniqueness key (default permalink, else content prefix)",
				},
				"root": map[string]any{
					"type":        "string",
					"description": "outline/collect: optional CSS selector limiting the search root",
				},
				"min_occurrences": map[string]any{
					"type":        "integer",
					"description": "outline: minimum repeats to list a structure (1-20, default 3)",
				},
				"text_contains": map[string]any{
					"type":        "string",
					"description": "expand: click targets whose accessible label contains this text (case-insensitive). Required if selector is omitted.",
				},
				"max_clicks": map[string]any{
					"type":        "integer",
					"description": "expand: max clicks this call (1-80, default 40)",
				},
				"count_selector": map[string]any{
					"type":        "string",
					"description": "autoscroll (required) / expand: CSS selector whose match count is the progress signal",
				},
				"target_count": map[string]any{
					"type":        "integer",
					"description": "autoscroll: stop when count_selector matches this many (1-500, default 100)",
				},
				"max_scrolls": map[string]any{
					"type":        "integer",
					"description": "autoscroll: max scroll steps (1-80, default 40)",
				},
				"settle_ms": map[string]any{
					"type":        "integer",
					"description": "expand/autoscroll: wait after each click/scroll (200-2000, default 400)",
				},
				"max_chars_per_field": map[string]any{
					"type":        "integer",
					"description": "collect: max characters per field (80-8000, default 2000)",
				},
				"collect_as_you_go": map[string]any{
					"type":        "boolean",
					"description": "autoscroll: if true, also collect items while scrolling (use when the site windows the DOM). Requires selector.",
				},
			},
			"required": []string{"action"},
		},
	}
}

type browserLiveRequest struct {
	Action           string            `json:"action"`
	Index            int               `json:"index,omitempty"`
	Text             string            `json:"text,omitempty"`
	URL              string            `json:"url,omitempty"`
	DeltaY           int               `json:"deltaY,omitempty"`
	TabID            int               `json:"tabId,omitempty"`
	Scope            string            `json:"scope,omitempty"`
	MaxChars         int               `json:"maxChars,omitempty"`
	Query            string            `json:"query,omitempty"`
	WaitMs           int               `json:"waitMs,omitempty"`
	Selector         string            `json:"selector,omitempty"`
	Fields           map[string]string `json:"fields,omitempty"`
	Offset           int               `json:"offset,omitempty"`
	Limit            int               `json:"limit,omitempty"`
	TextContains     string            `json:"textContains,omitempty"`
	MaxClicks        int               `json:"maxClicks,omitempty"`
	TargetCount      int               `json:"targetCount,omitempty"`
	MaxScrolls       int               `json:"maxScrolls,omitempty"`
	SettleMs         int               `json:"settleMs,omitempty"`
	DedupeBy         string            `json:"dedupeBy,omitempty"`
	Root             string            `json:"root,omitempty"`
	MinOccurrences   int               `json:"minOccurrences,omitempty"`
	CountSelector    string            `json:"countSelector,omitempty"`
	MaxCharsPerField int               `json:"maxCharsPerField,omitempty"`
	CollectAsYouGo   bool              `json:"collectAsYouGo,omitempty"`
	AgentID          string            `json:"agent_id,omitempty"`
}

type browserLiveResponse struct {
	SecurityVersion int    `json:"securityVersion"`
	ConnectionID    string `json:"connectionId"`
	OK              bool   `json:"ok"`
	Text            string `json:"text"`
	Screenshot      string `json:"screenshot"`
	Error           string `json:"error"`
}

func browserLiveActionCost(action string) int {
	switch action {
	case "state", "extract", "scroll", "wait", "tabs", "outline":
		return 2
	case "click", "type", "collect":
		return 4
	default:
		return 8
	}
}

func clampInt(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func paramInt(params map[string]any, keys ...string) (int, bool) {
	for _, key := range keys {
		v, ok := params[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int(n), true
		case int:
			return n, true
		case int64:
			return int(n), true
		case json.Number:
			i, err := n.Int64()
			if err == nil {
				return int(i), true
			}
		}
	}
	return 0, false
}

func paramBool(params map[string]any, keys ...string) (bool, bool) {
	for _, key := range keys {
		v, ok := params[key]
		if !ok {
			continue
		}
		switch n := v.(type) {
		case bool:
			return n, true
		case string:
			s := strings.ToLower(strings.TrimSpace(n))
			if s == "true" || s == "1" {
				return true, true
			}
			if s == "false" || s == "0" {
				return false, true
			}
		}
	}
	return false, false
}

func paramString(params map[string]any, keys ...string) string {
	for _, key := range keys {
		v, ok := params[key]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func encodeFieldSpec(selector, attr string) string {
	selector = strings.TrimSpace(selector)
	attr = strings.TrimSpace(attr)
	if selector == "" {
		if attr == "" {
			return ""
		}
		return "@" + attr
	}
	if attr == "" {
		return selector
	}
	return selector + "@" + attr
}

func fieldSpecName(obj map[string]any) string {
	if s, ok := obj["name"].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func fieldSpecString(obj map[string]any, key string) string {
	if s, ok := obj[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func parseFields(params map[string]any) map[string]string {
	raw, ok := params["fields"]
	if !ok {
		return nil
	}
	out := map[string]string{}
	switch m := raw.(type) {
	case []any:
		for _, item := range m {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name := fieldSpecName(obj)
			if name == "" {
				continue
			}
			out[name] = encodeFieldSpec(fieldSpecString(obj, "selector"), fieldSpecString(obj, "attr"))
		}
	case map[string]any:
		for k, v := range m {
			if s, ok := v.(string); ok && strings.TrimSpace(k) != "" {
				out[strings.TrimSpace(k)] = strings.TrimSpace(s)
			}
		}
	case map[string]string:
		for k, v := range m {
			if strings.TrimSpace(k) != "" {
				out[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (t *BrowserLiveTool) executePath() string {
	if t.serviceKey != "" {
		return "/internal/v1/browser-live/execute"
	}
	return "/v1/browser-live/execute"
}

func (t *BrowserLiveTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	for _, field := range []string{"secret", "credential", "target", "credential_fill", "credential_prepare"} {
		if _, ok := params[field]; ok {
			return nil, errors.New("browser_live: secure_credential_action_required; use trusted password-book approval")
		}
	}
	action, _ := params["action"].(string)
	action = strings.TrimSpace(strings.ToLower(action))
	if action == "" {
		return nil, fmt.Errorf("browser_live: 'action' parameter required")
	}
	if strings.HasPrefix(action, "credential") {
		return nil, errors.New("browser_live: secure_credential_action_required")
	}
	if action == "screenshot" {
		return nil, errors.New("browser_live: safe_screenshot_unavailable; use safe text observations or manual takeover")
	}

	req := browserLiveRequest{Action: action, AgentID: t.agentID}
	if v, ok := paramInt(params, "index"); ok {
		req.Index = v
	}
	if v, ok := params["text"].(string); ok {
		req.Text = v
	}
	if v, ok := params["url"].(string); ok {
		req.URL = v
	}
	if v, ok := paramInt(params, "delta_y", "deltaY"); ok {
		req.DeltaY = v
	}
	if v, ok := paramInt(params, "tab_id", "tabId"); ok {
		req.TabID = v
	}
	if v, ok := params["scope"].(string); ok {
		scope := strings.TrimSpace(strings.ToLower(v))
		if scope == "full" || scope == "viewport" {
			req.Scope = scope
		}
	}
	if v, ok := paramInt(params, "max_chars", "maxChars"); ok {
		req.MaxChars = clampInt(v, extractMinMaxChars, extractMaxMaxChars)
	}
	if v, ok := params["query"].(string); ok {
		req.Query = strings.TrimSpace(v)
	}
	if v, ok := paramInt(params, "wait_ms", "waitMs"); ok {
		req.WaitMs = clampInt(v, waitMinMs, waitMaxMs)
	}
	req.Selector = paramString(params, "selector")
	req.Fields = parseFields(params)
	if v, ok := paramInt(params, "offset"); ok {
		req.Offset = clampInt(v, 0, collectMaxOffset)
	}
	if v, ok := paramInt(params, "limit"); ok {
		req.Limit = clampInt(v, 1, collectMaxLimit)
	}
	req.TextContains = paramString(params, "text_contains", "textContains")
	if v, ok := paramInt(params, "max_clicks", "maxClicks"); ok {
		req.MaxClicks = clampInt(v, 1, expandMaxClicks)
	}
	if v, ok := paramInt(params, "target_count", "targetCount"); ok {
		req.TargetCount = clampInt(v, 1, autoscrollMaxTarget)
	}
	if v, ok := paramInt(params, "max_scrolls", "maxScrolls"); ok {
		req.MaxScrolls = clampInt(v, 1, autoscrollMaxScrolls)
	}
	if v, ok := paramInt(params, "settle_ms", "settleMs"); ok {
		req.SettleMs = clampInt(v, settleMinMs, settleMaxMs)
	}
	req.DedupeBy = paramString(params, "dedupe_by", "dedupeBy")
	req.Root = paramString(params, "root")
	if v, ok := paramInt(params, "min_occurrences", "minOccurrences"); ok {
		req.MinOccurrences = clampInt(v, 1, outlineMaxMinOcc)
	}
	req.CountSelector = paramString(params, "count_selector", "countSelector")
	if v, ok := paramInt(params, "max_chars_per_field", "maxCharsPerField"); ok {
		req.MaxCharsPerField = clampInt(v, 80, collectMaxCharsField)
	}
	if v, ok := paramBool(params, "collect_as_you_go", "collectAsYouGo"); ok {
		req.CollectAsYouGo = v
	}

	switch action {
	case "click":
		if req.Index <= 0 {
			return nil, fmt.Errorf("browser_live: click requires positive 'index'")
		}
	case "type":
		if req.Index <= 0 {
			return nil, fmt.Errorf("browser_live: type requires positive 'index'")
		}
		if req.Text == "" {
			return nil, fmt.Errorf("browser_live: type requires 'text'")
		}
	case "navigate":
		if strings.TrimSpace(req.URL) == "" {
			return nil, fmt.Errorf("browser_live: navigate requires 'url'")
		}
	case "open":
		if strings.TrimSpace(req.URL) == "" {
			return nil, fmt.Errorf("browser_live: open requires 'url'")
		}
	case "close":
		if req.TabID == 0 {
			return nil, fmt.Errorf("browser_live: close requires 'tab_id'")
		}
	case "collect":
		if req.Selector == "" {
			return nil, fmt.Errorf("browser_live: collect requires 'selector'")
		}
	case "expand":
		if req.Selector == "" && req.TextContains == "" {
			return nil, fmt.Errorf("browser_live: expand requires 'selector' or 'text_contains'")
		}
	case "autoscroll":
		if req.CountSelector == "" {
			return nil, fmt.Errorf("browser_live: autoscroll requires 'count_selector'")
		}
		if req.CollectAsYouGo && req.Selector == "" {
			return nil, fmt.Errorf("browser_live: collect_as_you_go requires 'selector'")
		}
	case "state", "extract", "wait", "scroll", "screenshot", "tabs", "outline":
		// valid
	default:
		return nil, fmt.Errorf("browser_live: unknown action %q", action)
	}

	if action == "extract" && req.MaxChars == 0 {
		req.MaxChars = extractDefaultMaxChars
	}
	if action == "wait" && req.WaitMs == 0 {
		req.WaitMs = waitDefaultMs
	}
	if action == "collect" && req.Limit == 0 {
		req.Limit = collectDefaultLimit
	}
	if action == "collect" && req.MaxCharsPerField == 0 {
		req.MaxCharsPerField = collectDefaultCharsField
	}
	if action == "expand" && req.MaxClicks == 0 {
		req.MaxClicks = expandDefaultMaxClicks
	}
	if action == "expand" && req.SettleMs == 0 {
		req.SettleMs = settleDefaultMs
	}
	if action == "autoscroll" && req.TargetCount == 0 {
		req.TargetCount = autoscrollDefaultTarget
	}
	if action == "autoscroll" && req.MaxScrolls == 0 {
		req.MaxScrolls = autoscrollDefaultMax
	}
	if action == "autoscroll" && req.SettleMs == 0 {
		req.SettleMs = settleDefaultMs
	}
	if action == "outline" && req.MinOccurrences == 0 {
		req.MinOccurrences = outlineDefaultMinOcc
	}

	t.emitProgress(ctx, action, req)

	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		t.baseURL+t.executePath(),
		bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if t.agentID != "" {
		httpReq.Header.Set("X-GIS-Agent-Id", t.agentID)
	}
	if t.serviceKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+t.serviceKey)
	}

	resp, err := t.client.Do(httpReq)
	if err != nil {
		return nil, errors.New("browser_live: bridge unreachable; check extension/bridge connection")
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, browserLiveMaxBodyBytes))
	if err != nil {
		return nil, errors.New("browser_live: invalid bridge response")
	}

	var br browserLiveResponse
	if err := json.Unmarshal(raw, &br); err != nil {
		return nil, errors.New("browser_live: invalid bridge response")
	}
	if br.SecurityVersion != 1 {
		return nil, errors.New("browser_live: browser_update_required; update Ghost Hand and bridge or use manual takeover")
	}
	if !br.OK {
		switch br.Error {
		case "credential_tab_restricted", "safe_screenshot_unavailable", "browser_update_required", "secure_credential_action_required":
			return nil, fmt.Errorf("browser_live: %s; use trusted approval or manual takeover", br.Error)
		default:
			return nil, errors.New("browser_live: browser_action_failed")
		}
	}

	out := strings.TrimSpace(br.Text)
	cost := browserLiveActionCost(action)
	result := &types.ToolResult{Output: out, ActionCost: &cost}
	// Images are not an advertised safe-observation capability. Never accept
	// unsolicited pixels, even on an otherwise negotiated text response.
	if result.Output == "" {
		result.Output = "(action completed; no page state returned)"
	}
	return result, nil
}

// BrowserCredentialTarget is public non-secret approval metadata, not read
// authority. The broker stores it immutably and grants authorize its exact use.
type BrowserCredentialTarget struct {
	ConnectionID string `json:"connectionId"`
	TabID        int    `json:"tabId"`
	FrameID      int    `json:"frameId"`
	DocumentID   string `json:"documentId"`
	ElementID    string `json:"elementId"`
	Origin       string `json:"origin"`
	FormAction   string `json:"formAction"`
}

func validBrowserCredentialTarget(target BrowserCredentialTarget) bool {
	if target.ConnectionID == "" || target.DocumentID == "" || target.ElementID == "" || target.TabID <= 0 || target.FrameID != 0 {
		return false
	}
	origin, err := url.Parse(target.Origin)
	if err != nil || origin.Scheme != "https" || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || origin.Path != "" {
		return false
	}
	action, err := url.Parse(target.FormAction)
	return err == nil && action.Scheme == "https" && action.Host == origin.Host && action.User == nil && action.Fragment == ""
}

func (t *BrowserLiveTool) SetCredentialKey(key string) { t.credentialKey = strings.TrimSpace(key) }

// PrepareCredentialFill is invoked only by a trusted user/broker API. It is not
// in the generic tool action enum and accepts no secret.
func (t *BrowserLiveTool) PrepareCredentialFill(ctx context.Context, tabID, index int) (*BrowserCredentialTarget, error) {
	if tabID <= 0 || index <= 0 {
		return nil, errors.New("browser_live: credential_target_invalid")
	}
	var reply struct {
		OK              bool                    `json:"ok"`
		SecurityVersion int                     `json:"securityVersion"`
		Target          BrowserCredentialTarget `json:"target"`
	}
	if err := t.credentialDispatch(ctx, "prepare", map[string]any{"tabId": tabID, "index": index}, &reply); err != nil {
		return nil, err
	}
	if !reply.OK || reply.SecurityVersion != 1 || !validBrowserCredentialTarget(reply.Target) || reply.Target.TabID != tabID {
		return nil, errors.New("browser_live: credential_target_unavailable; update browser or use manual takeover")
	}
	return &reply.Target, nil
}

// FillCredential is a privileged sink, deliberately separate from Execute.
// No progress callbacks, executable model parameters, tool results, arbitrary
// bridge bodies/errors or screenshots leave this path. The caller owns/wipes
// secret; the serialized transport copy is wiped here on every return path.
func (t *BrowserLiveTool) FillCredential(ctx context.Context, target BrowserCredentialTarget, secret []byte) error {
	if !validBrowserCredentialTarget(target) || len(secret) == 0 || len(secret) > 65536 {
		return errors.New("browser_live: credential_target_invalid")
	}
	var reply struct {
		OK              bool   `json:"ok"`
		SecurityVersion int    `json:"securityVersion"`
		Status          string `json:"status"`
	}
	if err := t.credentialDispatch(ctx, "fill", map[string]any{"target": target, "secret": string(secret)}, &reply); err != nil {
		return err
	}
	if !reply.OK || reply.SecurityVersion != 1 || reply.Status != "filled" {
		return errors.New("browser_live: credential_fill_failed; manual takeover required")
	}
	return nil
}

func (t *BrowserLiveTool) credentialDispatch(ctx context.Context, operation string, payload map[string]any, out any) error {
	key, prefix := t.credentialKey, "/v1/browser-live/credential/"
	if t.serviceKey != "" {
		key, prefix = t.serviceKey, "/internal/v1/browser-live/credential/"
	}
	if key == "" || (t.serviceKey == "" && len(key) < 32) {
		return errors.New("browser_live: secure_browser_unavailable")
	}
	base, err := url.Parse(t.baseURL)
	if err != nil || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return errors.New("browser_live: secure_browser_unavailable")
	}
	// HTTP is confined to explicit local/private relay deployments, not a page
	// destination. The approved website itself is strictly HTTPS at every hop.
	if base.Scheme != "https" && base.Scheme != "http" {
		return errors.New("browser_live: secure_browser_unavailable")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("browser_live: credential_fill_failed")
	}
	defer func() {
		for i := range body {
			body[i] = 0
		}
	}()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+prefix+operation, bytes.NewReader(body))
	if err != nil {
		return errors.New("browser_live: credential_fill_failed")
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("X-GIS-Agent-Id", t.agentID)
	request.Header.Set("Content-Type", "application/json")
	// A caller-provided test/client cannot accidentally enable credential redirects.
	client := *t.client
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return errors.New("browser_live: credential_fill_failed")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("browser_live: credential_fill_failed")
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16384)).Decode(out); err != nil {
		return errors.New("browser_live: credential_fill_failed")
	}
	return nil
}

func (t *BrowserLiveTool) emitProgress(ctx context.Context, action string, req browserLiveRequest) {
	chCtx := chanctx.From(ctx)
	if chCtx == nil {
		return
	}
	progressFn := chCtx.SendProgress
	if progressFn == nil {
		progressFn = chCtx.SendMessage
	}
	if progressFn == nil {
		return
	}
	line := action
	switch action {
	case "click", "type":
		line = fmt.Sprintf("%s [%d]", action, req.Index)
	case "navigate":
		line = fmt.Sprintf("navigate → %s", req.URL)
	case "open":
		line = fmt.Sprintf("open → %s", req.URL)
	case "extract":
		line = "extract"
	case "wait":
		line = "wait"
	case "tabs":
		line = "tabs"
	case "close":
		line = fmt.Sprintf("close tab %d", req.TabID)
	case "outline":
		line = "outline"
	case "collect":
		line = "collect"
	case "expand":
		line = "expand"
	case "autoscroll":
		line = "autoscroll"
	}
	_ = progressFn(line)
}
