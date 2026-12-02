//go:build e2e

package toolbox_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/toolbox"
)

func TestToolboxSmoke(t *testing.T) {
	manifestPath := os.Getenv("TOOLBOX_MANIFEST")
	if manifestPath == "" {
		t.Skip("TOOLBOX_MANIFEST not set")
	}

	m, err := toolbox.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}

	remoteURL := os.Getenv("TOOLBOX_REMOTE_URL")
	var executor sandbox.Runner
	var mode string

	if remoteURL != "" {
		re := toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
		executor = re
		if re.Healthy() {
			mode = "remote"
		} else {
			mode = "remote-unverified"
		}
	} else {
		executor, mode = toolbox.ResolveExecutor(m, manifestPath, "")
	}
	defer executor.Shutdown()

	t.Logf("toolbox=%s executor=%s source=%s", m.Name, mode, manifestPath)

	var passed, failed int

	for _, entry := range m.Tools {
		entry := entry
		prefixed := m.Name + "." + entry.Name

		t.Run(prefixed, func(t *testing.T) {
			args := "--help"
			expectExit := 0
			expectOutput := ""

			if entry.Test != nil {
				args = entry.Test.Args
				expectExit = entry.Test.ExpectExit
				expectOutput = entry.Test.ExpectOutput
			}

			command := entry.Binary
			if args != "" {
				command += " " + args
			}

			result, err := executor.Run(context.Background(), command)
			if err != nil {
				failed++
				t.Fatalf("execute: %v", err)
			}

			t.Logf("exit_code=%d duration=%s", result.ExitCode, result.Duration)
			if output := result.FormatOutput(); output != "" {
				if len(output) > 512 {
					output = output[:512] + "..."
				}
				t.Logf("output:\n%s", output)
			}

			if result.ExitCode != expectExit {
				failed++
				t.Errorf("expected exit %d, got %d", expectExit, result.ExitCode)
				return
			}

			if expectOutput != "" {
				combined := result.Stdout + result.Stderr
				if !strings.Contains(combined, expectOutput) {
					failed++
					t.Errorf("expected output to contain %q", expectOutput)
					return
				}
			}

			passed++
		})
	}

	t.Logf("summary: %d passed, %d failed out of %d tools", passed, failed, len(m.Tools))
}

func TestToolboxHealthcheck(t *testing.T) {
	manifestPath := os.Getenv("TOOLBOX_MANIFEST")
	if manifestPath == "" {
		t.Skip("TOOLBOX_MANIFEST not set")
	}

	m, err := toolbox.LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}

	remoteURL := os.Getenv("TOOLBOX_REMOTE_URL")
	if remoteURL == "" {
		remoteURL = fmt.Sprintf("http://toolbox-%s:9090", m.Name)
	}

	re := toolbox.NewRemoteExecutor(remoteURL, m.Defaults.TimeoutSec, m.Defaults.MaxOutputBytes)
	if !re.Healthy() {
		t.Fatalf("toolbox %s at %s is not healthy", m.Name, remoteURL)
	}
	t.Logf("toolbox %s at %s is healthy", m.Name, remoteURL)
}
