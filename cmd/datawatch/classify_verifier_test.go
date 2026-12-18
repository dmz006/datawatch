package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

func TestRunClassifyVerificationFailsClosedWithoutRuntime(t *testing.T) {
	old := classifyRuntimeProvider
	defer func() { classifyRuntimeProvider = old }()

	classifyRuntimeProvider = nil
	v := runClassifyVerification(context.Background(), "n", "b", "m", "p", true)
	if v.OK || v.Category != "setup" || v.VerifierMode != autonomouspkg.VerifierModeClassify {
		t.Fatalf("nil provider: %+v", v)
	}
	classifyRuntimeProvider = func(string, string, string) (autonomouspkg.ClassifyRuntime, error) {
		return autonomouspkg.ClassifyRuntime{}, errors.New("no node")
	}
	v = runClassifyVerification(context.Background(), "n", "b", "m", "p", true)
	if v.OK || v.Category != "infra" {
		t.Fatalf("provider error: %+v", v)
	}
}

type scopeBreadthProviderCall struct{ node, backend, model string }

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestRunScopeBreadthHandsTheResolvedBackendAndModelToTheProvider(t *testing.T) {
	old := classifyRuntimeProvider
	defer func() { classifyRuntimeProvider = old }()
	var got scopeBreadthProviderCall
	classifyRuntimeProvider = func(node, backend, model string) (autonomouspkg.ClassifyRuntime, error) {
		got = scopeBreadthProviderCall{node, backend, model}
		return autonomouspkg.ClassifyRuntime{}, nil
	}
	res := runScopeBreadth(context.Background(), "cls-llm", "cls-model", "task text")
	if got != (scopeBreadthProviderCall{"", "cls-llm", "cls-model"}) {
		t.Fatalf("provider got %+v, want an empty node with the resolved backend and model", got)
	}
	if res.InfraNote == "" {
		t.Fatalf("a runtime with no client must give an infra note, got %+v", res)
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestRunScopeBreadthNamesTheBackendWhenTheProviderFails(t *testing.T) {
	old := classifyRuntimeProvider
	defer func() { classifyRuntimeProvider = old }()
	classifyRuntimeProvider = func(string, string, string) (autonomouspkg.ClassifyRuntime, error) {
		return autonomouspkg.ClassifyRuntime{}, errors.New("no compute node resolved")
	}
	res := runScopeBreadth(context.Background(), "cls-llm", "cls-model", "task text")
	if res.TooBroad || !strings.Contains(res.InfraNote, "no compute node resolved") || !strings.Contains(res.InfraNote, "cls-llm") {
		t.Fatalf("note = %q, want the provider's text and the backend name", res.InfraNote)
	}
}

// Source: docs/howto/classification-verdicts.md, "Optional: scope-breadth check"
func TestRunScopeBreadthWithoutAProviderIsAnInfraNote(t *testing.T) {
	old := classifyRuntimeProvider
	defer func() { classifyRuntimeProvider = old }()
	classifyRuntimeProvider = nil
	res := runScopeBreadth(context.Background(), "cls-llm", "cls-model", "task text")
	if res.TooBroad || !strings.Contains(res.InfraNote, "no classifier runtime") {
		t.Fatalf("note = %q, want the no classifier runtime note", res.InfraNote)
	}
}
