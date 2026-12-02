package api

import (
	"net/http"
	"testing"
)

func TestIsSessionAuthenticatedRunRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodGet, "/api/agents/agent-1/runs/run-1", true},
		{http.MethodPost, "/api/agents/agent-1/runs/run-1/cancel", true},
		{http.MethodPost, "/api/agents/agent-1/runs/run-1", false},
		{http.MethodGet, "/api/agents/agent-1/runs/run-1/cancel", false},
		{http.MethodDelete, "/api/agents/agent-1/runs/run-1/cancel", false},
		{http.MethodGet, "/api/admin/agents/agent-1/runs/run-1", false},
		{http.MethodGet, "/api/agents/agent-1/runs/run-1/extra", false},
		{http.MethodPost, "/api/agents/agent-1/not-runs/run-1/cancel", false},
		{http.MethodGet, "/api/agents//runs/run-1", false},
		{http.MethodGet, "/api/agents/agent-1/runs/", false},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := isSessionAuthenticatedRunRoute(tc.method, tc.path); got != tc.want {
				t.Fatalf("isSessionAuthenticatedRunRoute(%q, %q) = %v, want %v", tc.method, tc.path, got, tc.want)
			}
		})
	}
}
