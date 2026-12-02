package sandbox_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
)

func newTestPolicy(mode string, defaultCost int) *config.CLIPolicy {
	return &config.CLIPolicy{
		Mode:        mode,
		DefaultCost: defaultCost,
		Tiers: map[string]config.CLIPolicyTier{
			"free": {
				Cost:     0,
				Commands: []string{"ls", "pwd", "echo", "cat", "grep"},
			},
			"standard": {
				Cost:     2,
				Commands: []string{"git", "curl", "python", "bash", "sh"},
			},
			"expensive": {
				Cost:     8,
				Commands: []string{"pip", "npm", "docker"},
			},
			"denied": {
				Commands: []string{"sudo", "su", "apt", "kill"},
			},
		},
	}
}

func TestClassify_FreeTier(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	for _, cmd := range []string{"ls -la", "pwd", "echo hello", "cat file.txt", "grep -r foo ."} {
		cr := engine.Classify(cmd)
		if !cr.Allowed {
			t.Errorf("expected %q to be allowed, got denied: %s", cmd, cr.Reason)
		}
		if cr.Cost != 0 {
			t.Errorf("expected cost 0 for %q, got %d", cmd, cr.Cost)
		}
	}
}

func TestClassify_StandardTier(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	for _, cmd := range []string{"git status", "curl https://example.com", "python script.py", "bash deploy.sh"} {
		cr := engine.Classify(cmd)
		if !cr.Allowed {
			t.Errorf("expected %q to be allowed, got denied: %s", cmd, cr.Reason)
		}
		if cr.Cost != 2 {
			t.Errorf("expected cost 2 for %q, got %d", cmd, cr.Cost)
		}
	}
}

func TestClassify_ExpensiveTier(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	for _, cmd := range []string{"pip install requests", "npm install", "docker build ."} {
		cr := engine.Classify(cmd)
		if !cr.Allowed {
			t.Errorf("expected %q to be allowed, got denied: %s", cmd, cr.Reason)
		}
		if cr.Cost != 8 {
			t.Errorf("expected cost 8 for %q, got %d", cmd, cr.Cost)
		}
	}
}

func TestClassify_DeniedTier(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	for _, cmd := range []string{"sudo rm -rf /home", "su - root", "apt install vim", "kill -9 1234"} {
		cr := engine.Classify(cmd)
		if cr.Allowed {
			t.Errorf("expected %q to be denied, got allowed", cmd)
		}
		if cr.Reason == "" {
			t.Errorf("expected non-empty reason for denied %q", cmd)
		}
	}
}

func TestClassify_AllowlistDeniesUnknown(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	cr := engine.Classify("rsync -avz src/ dst/")
	if cr.Allowed {
		t.Error("allowlist mode should deny unknown binary 'rsync'")
	}
	if cr.Binary != "rsync" {
		t.Errorf("expected binary 'rsync', got %q", cr.Binary)
	}
}

func TestClassify_DenylistAllowsUnknownAtDefaultCost(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("denylist", 5))

	cr := engine.Classify("rsync -avz src/ dst/")
	if !cr.Allowed {
		t.Error("denylist mode should allow unknown binary 'rsync'")
	}
	if cr.Cost != 5 {
		t.Errorf("expected default cost 5 for unknown binary, got %d", cr.Cost)
	}
}

func TestClassify_DenylistStillBlocksDenied(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("denylist", 5))

	cr := engine.Classify("sudo apt install foo")
	if cr.Allowed {
		t.Error("denylist mode should still block 'sudo'")
	}
}

func TestClassify_StaticDenyPatterns(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("denylist", 3))

	tests := []struct {
		name    string
		command string
	}{
		{"rm -rf /", "rm -rf /"},
		{"chmod system path", "chmod 777 /etc/passwd"},
		{"chown system path", "chown root /usr/bin/bash"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cr := engine.Classify(tt.command)
			if cr.Allowed {
				t.Errorf("expected %q to be blocked by static deny patterns", tt.command)
			}
		})
	}
}

func TestClassify_EnvVarPrefix(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	cr := engine.Classify("FOO=bar python script.py")
	if !cr.Allowed {
		t.Errorf("expected allowed, got denied: %s", cr.Reason)
	}
	if cr.Binary != "python" {
		t.Errorf("expected binary 'python', got %q", cr.Binary)
	}
	if cr.Cost != 2 {
		t.Errorf("expected cost 2 (standard), got %d", cr.Cost)
	}
}

func TestClassify_PathQualifiedBinary(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	cr := engine.Classify("/usr/bin/python script.py")
	if !cr.Allowed {
		t.Errorf("expected allowed, got denied: %s", cr.Reason)
	}
	if cr.Binary != "python" {
		t.Errorf("expected binary 'python', got %q", cr.Binary)
	}
}

func TestNewCLIPolicyEngine_NilConfig(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(nil)
	if engine != nil {
		t.Error("expected nil engine for nil config")
	}
}

func TestClassify_EmptyCommand(t *testing.T) {
	t.Parallel()
	engine := sandbox.NewCLIPolicyEngine(newTestPolicy("allowlist", 3))

	cr := engine.Classify("")
	if cr.Allowed {
		t.Error("expected empty command to be denied in allowlist mode")
	}
}
