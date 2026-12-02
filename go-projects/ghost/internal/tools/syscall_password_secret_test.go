package tools

import (
	"context"
	"strings"
	"testing"
)

func TestSealRefusesOutsideSecretSend(t *testing.T) {
	const canary = "seal-secret-CANARY"
	tool := NewSyscallPasswordSealTool(&PasswordContext{})
	result, err := tool.Execute(context.Background(), map[string]any{
		"kind": "card", "name": "Example", "number": canary, "cvv": canary,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Output, canary) {
		t.Fatalf("refused seal echoed a secret: %s", result.Output)
	}
	if !strings.Contains(result.Output, "secure_action_required") {
		t.Fatalf("output = %s", result.Output)
	}
}

func TestCaptureDropsSecretFields(t *testing.T) {
	const canary = "capture-secret-CANARY"
	tool := NewSyscallPasswordCaptureTool(&PasswordContext{})
	result, err := tool.Execute(context.Background(), map[string]any{
		"kind": "card", "name": "Example", "number": canary,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Output, canary) || strings.Contains(result.Output, "Example") {
		t.Fatalf("refused capture kept metadata or the secret: %s", result.Output)
	}
	if !strings.Contains(result.Output, "refused") {
		t.Fatalf("output = %s", result.Output)
	}
}

func TestCaptureMetadataOmitsSecrets(t *testing.T) {
	tool := NewSyscallPasswordCaptureTool(&PasswordContext{})
	rec := &SecretSendRecord{}
	ctx := WithSecretSend(context.Background(), rec)
	result, err := tool.Execute(ctx, map[string]any{
		"kind": "card", "name": "Acme - Travel - Test", "cardholder": "ZF", "exp_month": "09", "exp_year": "31",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, PasswordCaptureSentinel) || !strings.Contains(result.Output, "Acme - Travel - Test") {
		t.Fatalf("output = %s", result.Output)
	}
	if !strings.Contains(rec.Text(), "Opened card capture for Acme - Travel - Test") {
		t.Fatalf("stub = %s", rec.Text())
	}
	props := tool.Spec().Parameters["properties"].(map[string]any)
	for _, secret := range []string{"number", "cvv", "pin", "password"} {
		if _, ok := props[secret]; ok {
			t.Errorf("capture spec advertises %s", secret)
		}
	}
}
