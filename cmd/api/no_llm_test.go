package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestAPIDoesNotLinkTheLLMClient is the guard from spec 5.8: nothing a user does can
// start an LLM call, so the API binary must not even link the client. The check is a
// dependency walk rather than a grep, so an LLM import that arrives through a new
// intermediate package is caught too.
func TestAPIDoesNotLinkTheLLMClient(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	for _, pkg := range strings.Split(string(out), "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "github.com/ostenloo/corpoethics/internal/llm" {
			t.Error("cmd/api links internal/llm: the API must never be able to call an LLM")
		}
		if pkg == "github.com/ostenloo/corpoethics/internal/extract" {
			t.Error("cmd/api links internal/extract, which is the LLM extraction path")
		}
	}
}
