package agent

import (
	"fmt"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	actionPointLimitMsg = "Reached maximum action point limit."
	iterationLimitMsg   = "Reached maximum tool iteration limit."

	truncationNotice = "[budget] your previous reply was cut off at the output cap. Halve the batch size and continue from where the output stopped. Do not drop the remainder."
)

// FormatBudget renders the per-activation <budget> body. costLines come from
// tools.Registry.ActionCostLines (granted tools only).
func FormatBudget(cfg types.AgentConfig, costLines []string) string {
	var b strings.Builder
	b.WriteString("Per activation, reset each time you are activated:\n")
	if cfg.MaxActionPoints > 0 {
		fmt.Fprintf(&b, "- action points: %d max\n", cfg.MaxActionPoints)
	} else {
		b.WriteString("- action points: unlimited\n")
	}
	fmt.Fprintf(&b, "- tool iterations: %d max\n", cfg.EffectiveMaxIterations())
	fmt.Fprintf(&b, "- output tokens per reply: %d max\n", cfg.EffectiveMaxTokens())
	if len(costLines) > 0 {
		b.WriteString("Action point costs:\n")
		for _, line := range costLines {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	b.WriteString("You cannot query what you have spent. You will get a [budget] notice at 50% and 80%. Plan against these numbers before the first expensive call.")
	return b.String()
}

func isOutputTruncated(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "length", "max_tokens", "max_output_tokens":
		return true
	}
	return false
}

// pendingBudgetNotices returns at most one AP notice (50% or 80%) and one
// iteration notice, each firing once per activation. fired is mutated.
// completedIter is 1-based (iterations already finished, including this one).
func pendingBudgetNotices(spentAP, maxAP, completedIter, maxIter int, fired map[string]bool) []string {
	if fired == nil {
		return nil
	}
	var notices []string
	if maxAP > 0 {
		switch {
		case spentAP*5 >= maxAP*4 && !fired["ap80"]:
			fired["ap80"] = true
			fired["ap50"] = true
			notices = append(notices, formatSpendNotice(spentAP, maxAP, completedIter, maxIter))
		case spentAP*2 >= maxAP && !fired["ap50"]:
			fired["ap50"] = true
			notices = append(notices, formatSpendNotice(spentAP, maxAP, completedIter, maxIter))
		}
	}
	if maxIter > 0 && completedIter*5 >= maxIter*4 && !fired["iter80"] {
		fired["iter80"] = true
		notices = append(notices, formatSpendNotice(spentAP, maxAP, completedIter, maxIter))
	}
	if len(notices) > 1 && notices[0] == notices[1] {
		notices = notices[:1]
	}
	return notices
}

func formatSpendNotice(spentAP, maxAP, completedIter, maxIter int) string {
	var ap, iter string
	if maxAP > 0 {
		ap = fmt.Sprintf("%d/%d", spentAP, maxAP)
	} else {
		ap = fmt.Sprintf("%d/unlimited", spentAP)
	}
	if maxIter > 0 {
		iter = fmt.Sprintf("%d/%d", completedIter, maxIter)
	} else {
		iter = fmt.Sprintf("%d", completedIter)
	}
	return fmt.Sprintf("[budget] %s action points spent, %s iterations. Persist any unsaved source data now and update your job record. Do not open a branch you cannot finish within the remainder.", ap, iter)
}

func wrapUpUserMessage(reason string) string {
	return fmt.Sprintf("[budget] %s You cannot use tools on this turn. Hand off: what you already persisted (paths), what remains, and the next step in one sentence. Do not invent data you did not collect.", reason)
}

func newWrapUpRequest(messages []types.Message, model string, maxTokens int, temperature float64, reason string) *types.ChatRequest {
	msg := make([]types.Message, 0, len(messages)+1)
	msg = append(msg, messages...)
	msg = append(msg, types.Message{Role: "user", Content: wrapUpUserMessage(reason)})
	return &types.ChatRequest{
		Messages:    msg,
		Model:       model,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}
}

func wrapUpContent(resp *types.ChatResponse, err error, fallback string) string {
	if err != nil || resp == nil || strings.TrimSpace(resp.Content) == "" {
		return fallback
	}
	return resp.Content
}
