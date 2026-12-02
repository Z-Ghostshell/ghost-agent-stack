package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
)

const dialogPersistTimeout = 60 * time.Second

func (s *Server) startRunObserver(ctx context.Context) func() {
	observer := s.cp.ObserveAgentOutput()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer s.cp.UnobserveAgentOutput(observer)
		for {
			select {
			case env, ok := <-observer:
				if !ok {
					return
				}
				s.observeRunOutput(env)
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() { <-done }
}

func (s *Server) observeRunOutput(env *agent.Envelope) {
	if env == nil || env.RunID == "" {
		return
	}
	if env.Type == "transcript" {
		s.websocketRuns.UpdateContent(env.RunID, env.AgentID, env.DialogID, env.Message.Content)
		return
	}
	run, finalized := s.websocketRuns.Finalize(env, time.Now())
	if !finalized || env.Type == "cancelled" || env.Type == "error" {
		return
	}
	ix := s.cp.DialogIndex(env.AgentID)
	writer := s.cp.DialogWriter(env.AgentID)
	if ix == nil || writer == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dialogPersistTimeout)
		defer cancel()
		unlock := s.dialogPersistence.LockDialog(env.DialogID)
		defer unlock()
		if persistDialogTurn(ctx, ix, writer, env.DialogID, run.userContent, env.Message.Content,
			slog.With("agent_id", env.AgentID, "run_id", env.RunID)) {
			s.websocketRuns.MarkPersisted(env.RunID, env.AgentID, env.DialogID)
		}
	}()
}
