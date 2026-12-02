package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/passwordbook"
	"github.com/Z-Ghostshell/ghost-agent-stack/vaultcrypto"
)

func TestIsLockedSentinel(t *testing.T) {
	locked := lockedPayload("Password")
	if !IsLockedSentinel(locked.Output) {
		t.Fatalf("locked payload not recognized: %s", locked.Output)
	}

	for name, output := range map[string]string{
		"empty":         "",
		"not json":      "password book: something failed",
		"other json":    `{"status":"ok"}`,
		"wrong marker":  `{"sentinel":"something_else"}`,
		"revealed data": `{"password":"hunter2","account":"me@x.com"}`,
	} {
		if IsLockedSentinel(output) {
			t.Errorf("%s: falsely identified as the locked sentinel", name)
		}
	}
}

// Being locked is a state the user resolves, not a failure the model should
// retry. A non-zero exit code is logged as a tool failure and reads to the model
// as something to work around, so the locked result must be exit code 0.
func TestLockedPayload_isSuccessWithGuidance(t *testing.T) {
	res := lockedPayload("Password")
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(res.Output), &m); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if m["status"] != "locked" || m["reason"] != "unlock_required" {
		t.Fatalf("payload = %v", m)
	}
	if m["collection"] != "Password" {
		t.Errorf("collection = %v", m["collection"])
	}
	// The model needs to know what to do next, not just that something failed.
	if hint, _ := m["hint"].(string); !strings.Contains(strings.ToLower(hint), "unlock") {
		t.Errorf("hint does not tell the agent to ask for an unlock: %q", hint)
	}
}

// The tool specs are the model's only documentation. The read-only tools must
// advertise that they work while locked; legacy secret tools direct to trusted UI.
func TestPasswordToolSpecs(t *testing.T) {
	pc := &PasswordContext{}
	cases := []struct {
		name     string
		spec     func() (string, string, map[string]any)
		required []string
	}{
		{"list", func() (string, string, map[string]any) {
			tool := NewSyscallPasswordListTool(pc)
			return tool.Name(), tool.Description(), tool.Spec().Parameters
		}, nil},
		{"get", func() (string, string, map[string]any) {
			tool := NewSyscallPasswordGetTool(pc)
			return tool.Name(), tool.Description(), tool.Spec().Parameters
		}, []string{"path"}},
		{"reveal", func() (string, string, map[string]any) {
			tool := NewSyscallPasswordRevealTool(pc)
			return tool.Name(), tool.Description(), tool.Spec().Parameters
		}, []string{"path"}},
		{"put", func() (string, string, map[string]any) {
			tool := NewSyscallPasswordPutTool(pc)
			return tool.Name(), tool.Description(), tool.Spec().Parameters
		}, nil},
		{"delete", func() (string, string, map[string]any) {
			tool := NewSyscallPasswordDeleteTool(pc)
			return tool.Name(), tool.Description(), tool.Spec().Parameters
		}, []string{"path"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, desc, params := tc.spec()
			if want := "syscall.password." + tc.name; gotName != want {
				t.Errorf("Name() = %q, want %q", gotName, want)
			}
			if desc == "" {
				t.Error("empty description")
			}
			if params["type"] != "object" {
				t.Errorf("parameters type = %v", params["type"])
			}
			if tc.required != nil {
				req, _ := params["required"].([]string)
				if len(req) != len(tc.required) {
					t.Fatalf("required = %v, want %v", req, tc.required)
				}
				for i, r := range tc.required {
					if req[i] != r {
						t.Errorf("required[%d] = %q, want %q", i, req[i], r)
					}
				}
			}
		})
	}

	// Legacy plaintext writes are no longer advertised to the model.
	putParams := NewSyscallPasswordPutTool(pc).Spec().Parameters
	props, _ := putParams["properties"].(map[string]any)
	if len(props) != 0 {
		t.Fatal("legacy put advertises plaintext input")
	}

	listDesc := NewSyscallPasswordListTool(pc).Description()
	if !strings.Contains(strings.ToLower(listDesc), "locked") {
		t.Error("list should document that it works while locked")
	}
	if !strings.Contains(strings.ToLower(listDesc), "never returns") {
		t.Error("list should document that it never returns secrets")
	}

	getDesc := NewSyscallPasswordGetTool(pc).Description()
	if !strings.Contains(getDesc, "references[].markdown exactly") {
		t.Error("get should tell the model to copy wrap markdown")
	}
	if !strings.Contains(strings.ToLower(getDesc), "never returns secrets") {
		t.Error("get should document that it never returns secrets")
	}
	if !strings.Contains(strings.ToLower(getDesc), "model context") {
		t.Error("get should say the password never enters model context")
	}

	revealDesc := NewSyscallPasswordRevealTool(pc).Description()
	if !strings.Contains(strings.ToLower(revealDesc), "do not call") {
		t.Error("reveal should tell the model not to call it to show a password")
	}
	if !strings.Contains(revealDesc, "syscall.password.get") {
		t.Error("reveal should redirect to get + wrap")
	}
}

func TestPasswordGet_requiresPath(t *testing.T) {
	r, err := NewSyscallPasswordGetTool(&PasswordContext{}).Execute(t.Context(), map[string]any{})
	if err != nil || r.ExitCode == 0 || !strings.Contains(r.Output, "path is required") {
		t.Fatal("missing get path should be rejected")
	}
}

func TestPasswordGetReferencesLockedWithoutCanaries(t *testing.T) {
	const canary = "password-reference-tool-secret-CANARY"
	const path = "entries/tool-test"
	dek := passwordbook.DEK(make([]byte, 32))
	defer vaultcrypto.Zero(dek)
	entry, err := passwordbook.BuildEntry(passwordbook.EntryInput{
		Name: "Example [account]", Account: "test@example.invalid", Secret: canary, TOTP: "totp-secret-CANARY",
	}, dek, "test-dek", path, time.Now(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/collections"):
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": []any{map[string]string{"id": "collection", "name": "Password"}}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/paths/"+path):
			_ = json.NewEncoder(w).Encode(entry)
		default:
			http.Error(w, "upstream-CANARY", http.StatusBadGateway)
		}
	}))
	defer server.Close()
	svc := passwordbook.NewService(passwordbook.NewClient(server.URL, "tenant-CANARY", "key-CANARY", ""), passwordbook.New(time.Minute), "a")
	tool := NewSyscallPasswordGetTool(&PasswordContext{Service: svc})
	result, err := tool.Execute(t.Context(), map[string]any{"path": path})
	if err != nil || result.ExitCode != 0 || strings.Contains(result.Output, "CANARY") || IsLockedSentinel(result.Output) {
		t.Fatalf("locked get failed or exposed material: %v", err)
	}
	var output struct {
		Path       string                        `json:"path"`
		Name       string                        `json:"name"`
		References []passwordbook.FieldReference `json:"references"`
	}
	if json.Unmarshal([]byte(result.Output), &output) != nil || output.Path != path || output.Name != entry.Name || len(output.References) != 1 {
		t.Fatal("get lost flat summary or field reference")
	}
	ref := output.References[0]
	if _, err := passwordbook.ParseReference(ref.Reference); err != nil || !strings.Contains(ref.Markdown, "]("+ref.Reference+")") {
		t.Fatal("get did not return copy-ready canonical reference")
	}
	if !strings.Contains(tool.Description(), "references[].markdown exactly") {
		t.Fatal("model lacks copy-ready Markdown guidance")
	}
	if !strings.Contains(result.Output, "This payload contains no secrets") {
		t.Fatal("get result should tell the model the payload has no secrets")
	}
	if strings.Contains(strings.ToLower(result.Output), `"secret"`) && strings.Contains(result.Output, canary) {
		t.Fatal("get result leaked a secret field")
	}
	result, err = tool.Execute(t.Context(), map[string]any{"path": "entries/missing"})
	if err != nil || result.ExitCode != 1 || strings.Contains(result.Output, "CANARY") {
		t.Fatal("upstream failure exposed material to model")
	}
}

func TestLegacyPasswordToolsRefuseWithoutEchoOrVaultAccess(t *testing.T) {
	pc := &PasswordContext{} // nil service proves no vault operation is attempted.
	for _, tool := range []Tool{
		NewSyscallPasswordPutTool(pc), NewSyscallPasswordRevealTool(pc), NewSyscallPasswordDeleteTool(pc),
	} {
		for _, params := range []map[string]any{
			{},
			{"path": "entries/CANARY", "password": "CANARY", "fields": []any{map[string]any{"key": "future", "value": "CANARY", "secret": true}}},
		} {
			res, err := tool.Execute(t.Context(), params)
			if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "secure_action_required") || strings.Contains(res.Output, "CANARY") {
				t.Fatalf("%s did not safely refuse legacy operation", tool.Name())
			}
		}
	}
}

// There must be no tool that accepts a passphrase. Tool parameters are recorded
// in the event WAL, so an unlock tool would write the master passphrase to disk.
func TestNoUnlockTool_acceptsPassphrase(t *testing.T) {
	pc := &PasswordContext{}
	specs := []map[string]any{
		NewSyscallPasswordListTool(pc).Spec().Parameters,
		NewSyscallPasswordGetTool(pc).Spec().Parameters,
		NewSyscallPasswordRevealTool(pc).Spec().Parameters,
		NewSyscallPasswordPutTool(pc).Spec().Parameters,
		NewSyscallPasswordDeleteTool(pc).Spec().Parameters,
	}
	for i, spec := range specs {
		props, _ := spec["properties"].(map[string]any)
		for _, forbidden := range []string{"passphrase", "recovery_code", "recovery_phrase", "mnemonic", "master_password", "encryption_key"} {
			if _, ok := props[forbidden]; ok {
				t.Errorf("spec %d accepts %q; tool params are persisted to the event WAL", i, forbidden)
			}
		}
	}
	putProps, _ := NewSyscallPasswordPutTool(pc).Spec().Parameters["properties"].(map[string]any)
	if _, ok := putProps["password"]; ok {
		t.Error("put must not accept plaintext passwords")
	}
}
