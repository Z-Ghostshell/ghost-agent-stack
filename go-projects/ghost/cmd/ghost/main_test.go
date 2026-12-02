package main

import (
	"testing"
)

func TestParseSharedDirs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  map[string]string
	}{
		{
			name:  "empty",
			input: "",
			want:  nil,
		},
		{
			name:  "single entry",
			input: "sites-template:/mnt/shared/sites-template",
			want:  map[string]string{"sites-template": "/mnt/shared/sites-template"},
		},
		{
			name:  "multiple entries",
			input: "sites-template:/mnt/shared/sites-template,prompts:/mnt/shared/prompts",
			want: map[string]string{
				"sites-template": "/mnt/shared/sites-template",
				"prompts":        "/mnt/shared/prompts",
			},
		},
		{
			name:  "with whitespace",
			input: " sites-template:/mnt/shared/sites-template , prompts:/mnt/shared/prompts ",
			want: map[string]string{
				"sites-template": "/mnt/shared/sites-template",
				"prompts":        "/mnt/shared/prompts",
			},
		},
		{
			name:  "malformed entry ignored",
			input: "bad-entry,sites-template:/mnt/shared/sites-template",
			want:  map[string]string{"sites-template": "/mnt/shared/sites-template"},
		},
		{
			name:  "empty name ignored",
			input: ":/mnt/foo",
			want:  nil,
		},
		{
			name:  "empty path ignored",
			input: "name:",
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseSharedDirs(tt.input)
			if tt.want == nil {
				if got != nil {
					t.Errorf("parseSharedDirs(%q) = %v, want nil", tt.input, got)
				}
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("parseSharedDirs(%q) = %v, want %v", tt.input, got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("parseSharedDirs(%q)[%q] = %q, want %q", tt.input, k, got[k], v)
				}
			}
		})
	}
}
