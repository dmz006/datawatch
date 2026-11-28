package goose

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/llm/typedtest"
)

func TestTypedSessionNameHasNoControlKeys(t *testing.T) {
	typed := typedtest.Capture(t)
	b := &Backend{binary: "goose", sessionName: "a\x03b\tc's"}
	if err := b.Launch(context.Background(), "", "cs-typed", t.TempDir(), ""); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := b.LaunchResume(context.Background(), "", "cs-typed", t.TempDir(), "", ""); err != nil {
		t.Fatalf("LaunchResume: %v", err)
	}
	for _, line := range typed() {
		typedtest.NoControlKeys(t, line)
	}
}
