package main

import (
	"context"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/llm"
	pipelinePkg "github.com/dmz006/datawatch/internal/pipeline"
	"github.com/dmz006/datawatch/internal/session"
)

type probeWiringBackend struct {
	name     string
	launched chan string
	fake     *session.FakeTmux
}

func (b probeWiringBackend) Name() string                   { return b.name }
func (b probeWiringBackend) SupportsInteractiveInput() bool { return true }
func (b probeWiringBackend) Version() string                { return "" }
func (b probeWiringBackend) Launch(_ context.Context, _, tmuxSession, _, _ string) error {
	_ = b.fake.NewSessionWithSize(tmuxSession, 80, 24)
	err := b.fake.PipeOutput(tmuxSession, "/dev/null")
	b.launched <- b.name
	return err
}

// docs/howto/llm-registry.md: "Pipeline tasks run on session.llm_backend".
func TestPipelineWiringLaunchesSwitchedDefaultBackend(t *testing.T) {
	dir := t.TempDir()
	mgr, err := session.NewManager("testhost", dir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.AllowProjectRoot(dir)
	fake := mgr.WithFakeTmux()
	launched := make(chan string, 4)
	first, second := probeWiringBackend{"wiring-first", launched, fake}, probeWiringBackend{"wiring-second", launched, fake}
	llm.Register(first)
	llm.Register(second)
	mgr.SetLLMBackend(first.name, first.Launch)
	mgr.SetLLMBackendObj(first)

	_, exec := newPipelineWiring(mgr)
	exec.SetProjectRoots(func() []string { return []string{dir} })
	if err := mgr.SwitchDefaultBackend(second.name); err != nil {
		t.Fatal(err)
	}
	p, err := pipelinePkg.NewPipeline("probe", dir, []*pipelinePkg.Task{{ID: "t1", Title: "x", State: pipelinePkg.StatePending}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Start(p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Cancel(p.ID) })
	select {
	case got := <-launched:
		if got != second.name {
			t.Fatalf("launched %s; want %s", got, second.name)
		}
	case <-time.After(10 * time.Second):
		st := exec.Get(p.ID)
		t.Fatalf("nothing launched: %s %+v", st.State, *st.Tasks[0])
	}
}
