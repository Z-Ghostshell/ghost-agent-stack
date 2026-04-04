package tasks

import (
	"fmt"
	"strings"
	"testing"
)

func TestExpandBodies_Basic(t *testing.T) {
	t.Parallel()

	cat := &Catalog{templates: map[string]*TaskTemplate{
		"alpha": {Name: "alpha", Body: "before SNIPPET after"},
		"beta":  {Name: "beta", Body: "no change"},
	}}

	expander := func(name, content string) (string, error) {
		return strings.ReplaceAll(content, "SNIPPET", "EXPANDED"), nil
	}

	if err := cat.ExpandBodies(expander); err != nil {
		t.Fatal(err)
	}

	if got := cat.templates["alpha"].Body; got != "before EXPANDED after" {
		t.Errorf("alpha body = %q", got)
	}
	if got := cat.templates["beta"].Body; got != "no change" {
		t.Errorf("beta body = %q", got)
	}
}

func TestExpandBodies_IntakeBody(t *testing.T) {
	t.Parallel()

	cat := &Catalog{templates: map[string]*TaskTemplate{
		"with-intake": {Name: "with-intake", Body: "body SNIPPET", IntakeBody: "intake SNIPPET"},
		"no-intake":   {Name: "no-intake", Body: "body SNIPPET", IntakeBody: ""},
	}}

	calls := map[string]bool{}
	expander := func(name, content string) (string, error) {
		calls[name] = true
		return strings.ReplaceAll(content, "SNIPPET", "OK"), nil
	}

	if err := cat.ExpandBodies(expander); err != nil {
		t.Fatal(err)
	}

	if got := cat.templates["with-intake"].IntakeBody; got != "intake OK" {
		t.Errorf("intake body = %q", got)
	}
	if !calls["with-intake/intake"] {
		t.Error("expected expander to be called for with-intake/intake")
	}
	if calls["no-intake/intake"] {
		t.Error("expander should not be called for empty intake body")
	}
}

func TestExpandBodies_ErrorPropagates(t *testing.T) {
	t.Parallel()

	cat := &Catalog{templates: map[string]*TaskTemplate{
		"fail": {Name: "fail", Body: "anything"},
	}}

	expander := func(name, content string) (string, error) {
		return "", fmt.Errorf("boom")
	}

	err := cat.ExpandBodies(expander)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
}

func TestExpandBodies_EmptyCatalog(t *testing.T) {
	t.Parallel()

	cat := &Catalog{templates: map[string]*TaskTemplate{}}
	err := cat.ExpandBodies(func(name, content string) (string, error) {
		t.Fatal("should not be called")
		return "", nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
