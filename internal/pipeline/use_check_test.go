package pipeline

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
)

type namedKind struct{}

func (namedKind) ResolveKind(name string) (string, bool) {
	return "opencode", name == "my-open"
}

// A pipeline task start on a blocked entry starts nothing, fails the pipeline
// with the reason, alerts the owner and is tried once. The check sees the entry
// the daemon's default names, not only its kind.
func TestPipelineTaskStart_BlockedUse(t *testing.T) {
	m, err := session.NewManager("testhost", t.TempDir(), "echo", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m.WithFakeTmux()
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(m.WaitBackground)
	var asked []string
	m.SetUseCheck(func(chosen, _, use string) error {
		asked = append(asked, chosen+"/"+use)
		return inference.CheckUse(nil, "opencode", inference.Use(use))
	})
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	alerts.SetGlobal(store)
	t.Cleanup(func() { alerts.SetGlobal(nil) })

	ad := NewManagerAdapter(m, "my-open")
	ad.SetKindResolver(namedKind{})
	e := NewExecutor(ad, "my-open")
	p, err := NewPipeline("two steps", t.TempDir(), ParsePipelineSpec("one -> two"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Start(p); err != nil {
		t.Fatal(err)
	}
	time.Sleep(6 * time.Second) // two ticks past the refusal
	if n := len(m.ListSessions()); n != 0 {
		t.Fatalf("%d sessions started", n)
	}
	if len(asked) != 1 || asked[0] != "my-open/task" {
		t.Fatalf("checks = %v, want one for my-open/task", asked)
	}
	if p.State != StateFailed || !strings.Contains(p.Error, "model use refused: ") {
		t.Fatalf("state=%s error=%q", p.State, p.Error)
	}
	list := store.List()
	if len(list) != 1 || list[0].Code != "pipeline_task_not_started" || !strings.Contains(list[0].Args[1], p.ID) || !strings.Contains(list[0].Args[3], "model use refused: ") {
		t.Fatalf("alerts = %+v", list)
	}
}
