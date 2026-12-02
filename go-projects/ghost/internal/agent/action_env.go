package agent

import (
	"context"
	"time"
)

func (a *Agent) maybeActionEnvDebug(ctx context.Context, trigger, runPrefix string, env *Envelope, taskID, terminal string) {
	if a.actionEnvSnapshot == nil || runPrefix == "" || a.promptDebugDir == "" {
		return
	}
	if trigger != "inbox" || (a.toolRegistry != nil && sensitiveSpecs(a.toolRegistry.Specs())) {
		return
	}
	// Deep bundles include unrelated memory/workspace state and have their
	// own writer; never launch them after the bounded capture window expires.
	promptCaptureMu.Lock()
	expired := !a.promptCaptureStarted.IsZero() && time.Since(a.promptCaptureStarted) >= promptCaptureWindow
	promptCaptureMu.Unlock()
	if expired {
		return
	}
	um := ""
	if env != nil {
		um = env.Message.Content
	}
	a.actionEnvSnapshot(ctx, ActionEnvParams{
		Trigger:     trigger,
		RunPrefix:   runPrefix,
		Terminal:    terminal,
		TaskID:      taskID,
		UserMessage: um,
	})
}

// ActionEnvSnapshot is called after a terminal prompt debug dump (SUC/FAILED) for
// inbox-driven think–act runs. The control plane may persist an action-env bundle asynchronously.
// RunPrefix matches the prompt-debug file prefix and correlates with files under prompt_debug/llm/.
type ActionEnvSnapshot func(ctx context.Context, p ActionEnvParams)

// ActionEnvParams is passed to ActionEnvSnapshot after the final dump for an action.
type ActionEnvParams struct {
	Trigger     string
	RunPrefix   string
	Terminal    string // "SUC" or "FAILED"
	TaskID      string
	UserMessage string
}
