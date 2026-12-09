package pipeline_test

import (
	"context"
	"testing"

	"github.com/dmz006/datawatch/internal/llm"
	pipelinePkg "github.com/dmz006/datawatch/internal/pipeline"
	"github.com/dmz006/datawatch/internal/session"
)

type pipeLiveBackend struct {
	name     string
	launched *[]string
	fake     *session.FakeTmux
}

func (b pipeLiveBackend) Name() string                   { return b.name }
func (b pipeLiveBackend) SupportsInteractiveInput() bool { return true }
func (b pipeLiveBackend) Version() string                { return "" }
func (b pipeLiveBackend) Launch(_ context.Context, _, tmuxSession, _, _ string) error {
	*b.launched = append(*b.launched, b.name)
	_ = b.fake.NewSessionWithSize(tmuxSession, 80, 24)
	return b.fake.PipeOutput(tmuxSession, "/dev/null")
}

// docs/howto/llm-registry.md: "Pipeline tasks run on session.llm_backend". A
// pipeline task that names no backend must launch the default after a live switch.
func TestPipelineTaskLaunchesSwitchedDefaultBackend(t *testing.T) {
	dir := t.TempDir()
	mgr, err := session.NewManager("testhost", dir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.AllowProjectRoot(dir)
	fake := mgr.WithFakeTmux()

	var launched []string
	first := pipeLiveBackend{"pipe-live-first", &launched, fake}
	second := pipeLiveBackend{"pipe-live-second", &launched, fake}
	llm.Register(first)
	llm.Register(second)
	mgr.SetLLMBackend(first.Name(), first.Launch)
	mgr.SetLLMBackendObj(first)
	if err := mgr.SwitchDefaultBackend(second.Name()); err != nil {
		t.Fatal(err)
	}

	// The pipeline wiring in cmd/datawatch passes "" for the backend.
	adapter := pipelinePkg.NewManagerAdapter(mgr, "")
	if _, err := adapter.StartSession("pipeline task", dir, ""); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if len(launched) != 1 || launched[0] != second.name {
		t.Fatalf("launched %v; want [%s]", launched, second.name)
	}
}
