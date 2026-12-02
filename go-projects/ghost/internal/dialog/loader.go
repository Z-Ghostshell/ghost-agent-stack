package dialog

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Loader reads the most recent turns of an active dialog and renders the
// <active_dialog> briefing slot that gets injected into BuildUserMessage.
//
// Defaults are bounded by the caller (DialogMaxTurns / DialogMaxChars on
// AgentConfig) so a runaway dialog cannot blow up the prompt.
type Loader struct {
	ix     *Index
	writer *VaultWriter
}

// NewLoader wires the volume index and Vault writer. Either may be nil for
// tests, in which case Recent returns "" / no error.
func NewLoader(ix *Index, writer *VaultWriter) *Loader {
	return &Loader{ix: ix, writer: writer}
}

// Recent loads up to maxTurns of the dialog identified by dialogID and
// returns the rendered <active_dialog>...</active_dialog> block, truncated
// to maxChars characters in total (oldest-trimmed first).
//
// Behavior:
//   - Empty dialogID → returns "" (no slot injected).
//   - Dialog unknown / expired → returns "" with no error (the agent simply
//     gets no active_dialog slot; the agent loop is not the right place to
//     surface "dialog gone" UX, that's the client's job).
//   - Vault read failures for individual turns are skipped with a comment so
//     the agent still sees what it can.
func (l *Loader) Recent(ctx context.Context, dialogID string, maxTurns, maxChars int) (string, error) {
	if l == nil || dialogID == "" || l.ix == nil {
		return "", nil
	}
	if maxTurns <= 0 {
		maxTurns = 20
	}
	if maxChars <= 0 {
		maxChars = 16 * 1024
	}
	entry, err := l.ix.FindByID(dialogID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	if entry.TurnCount == 0 {
		return "", nil
	}
	// Compute the window [first..last] of turn numbers we want, last-first
	// so oldest gets dropped if we run out of char budget.
	first := entry.TurnCount - maxTurns + 1
	if first < 1 {
		first = 1
	}
	bodies := make([]string, 0, entry.TurnCount-first+1)
	for n := first; n <= entry.TurnCount; n++ {
		if l.writer == nil || !l.writer.Configured() {
			break
		}
		body, err := l.writer.ReadTurn(ctx, dialogID, n)
		if err != nil {
			bodies = append(bodies, fmt.Sprintf("<!-- turn %d: read error -->", n))
			continue
		}
		bodies = append(bodies, body)
	}
	if len(bodies) == 0 {
		return "", nil
	}
	// Truncate from the oldest end until under the char cap.
	total := 0
	for _, b := range bodies {
		total += len(b)
	}
	for total > maxChars && len(bodies) > 1 {
		total -= len(bodies[0])
		bodies = bodies[1:]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<active_dialog id=%q turns=%d>\n", dialogID, entry.TurnCount)
	for i, body := range bodies {
		if i > 0 {
			b.WriteString("\n---\n")
		}
		b.WriteString(body)
	}
	b.WriteString("\n</active_dialog>\n")
	return b.String(), nil
}
