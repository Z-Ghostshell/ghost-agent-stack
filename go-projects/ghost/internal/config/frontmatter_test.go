package config_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestParseFrontMatter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		content    string
		wantExt    string
		wantParams map[string]string
		wantBody   string
	}{
		{
			name:     "no front-matter",
			content:  "# Soul\n\nname: Business-Manager\n",
			wantBody: "# Soul\n\nname: Business-Manager\n",
		},
		{
			name:     "empty string",
			content:  "",
			wantBody: "",
		},
		{
			name:     "extends only",
			content:  "---\nextends: placeholder\n---\n# Soul\n",
			wantExt:  "placeholder",
			wantBody: "# Soul\n",
		},
		{
			name:    "extends and params",
			content: "---\nextends: placeholder\nparams:\n  domain: marketing\n  role_title: Marketing Manager\n---\n# Soul\n\nHello\n",
			wantExt: "placeholder",
			wantParams: map[string]string{
				"domain":     "marketing",
				"role_title": "Marketing Manager",
			},
			wantBody: "# Soul\n\nHello\n",
		},
		{
			name:       "params only, no extends",
			content:    "---\nparams:\n  name: TestBot\n  version: \"1.0\"\n---\nBody here.\n",
			wantParams: map[string]string{"name": "TestBot", "version": "1.0"},
			wantBody:   "Body here.\n",
		},
		{
			name:     "front-matter only, no body",
			content:  "---\nextends: placeholder\n---\n",
			wantExt:  "placeholder",
			wantBody: "",
		},
		{
			name:     "front-matter only, no trailing newline",
			content:  "---\nextends: base1\n---",
			wantExt:  "base1",
			wantBody: "",
		},
		{
			name:     "no closing delimiter",
			content:  "---\nextends: placeholder\n# Soul\n",
			wantBody: "---\nextends: placeholder\n# Soul\n",
		},
		{
			name:     "opening delimiter not on first line",
			content:  "# Header\n---\nextends: placeholder\n---\nBody\n",
			wantBody: "# Header\n---\nextends: placeholder\n---\nBody\n",
		},
		{
			name:     "indented opening delimiter is tolerated",
			content:  "  ---\nextends: placeholder\n---\nBody\n",
			wantExt:  "placeholder",
			wantBody: "Body\n",
		},
		{
			name:       "multiline body after front-matter",
			content:    "---\nparams:\n  x: y\n---\nLine 1\nLine 2\nLine 3\n",
			wantParams: map[string]string{"x": "y"},
			wantBody:   "Line 1\nLine 2\nLine 3\n",
		},
		{
			name:     "invalid YAML in front-matter",
			content:  "---\n: [invalid yaml\n---\nBody\n",
			wantBody: "Body\n",
		},
		{
			name:     "empty front-matter block",
			content:  "---\n---\nBody\n",
			wantBody: "Body\n",
		},
		{
			name:     "windows line endings",
			content:  "---\r\nextends: base1\r\n---\r\nBody\r\n",
			wantExt:  "base1",
			wantBody: "Body\r\n",
		},
		{
			name:       "body with template syntax",
			content:    "---\nparams:\n  name: X\n---\nHello {{ .Param.name }}\n",
			wantParams: map[string]string{"name": "X"},
			wantBody:   "Hello {{ .Param.name }}\n",
		},
		{
			name:       "triple-dash inside yaml value is not delimiter",
			content:    "---\nparams:\n  sep: \"---\"\n---\nBody\n",
			wantParams: map[string]string{"sep": "---"},
			wantBody:   "Body\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fm, body := config.ParseFrontMatter(tt.content)

			if fm.Extends != tt.wantExt {
				t.Errorf("Extends = %q, want %q", fm.Extends, tt.wantExt)
			}

			if tt.wantParams == nil {
				if len(fm.Params) > 0 {
					t.Errorf("Params = %v, want nil/empty", fm.Params)
				}
			} else {
				if len(fm.Params) != len(tt.wantParams) {
					t.Errorf("Params len = %d, want %d; got %v", len(fm.Params), len(tt.wantParams), fm.Params)
				}
				for k, want := range tt.wantParams {
					if got := fm.Params[k]; got != want {
						t.Errorf("Params[%q] = %q, want %q", k, got, want)
					}
				}
			}

			if body != tt.wantBody {
				t.Errorf("body = %q, want %q", body, tt.wantBody)
			}
		})
	}
}
