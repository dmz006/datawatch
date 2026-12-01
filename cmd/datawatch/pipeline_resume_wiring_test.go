package main

import (
	"context"
	"testing"

	pipelinePkg "github.com/dmz006/datawatch/internal/pipeline"
	"github.com/dmz006/datawatch/internal/secfile"
)

type idleStarter struct{}

func (idleStarter) StartSession(string, string, string) (string, error) { select {} }
func (idleStarter) GetSessionState(string) string                       { return "running" }

// On a secure install with the check off, a pipeline is kept sealed, under a
// key the next start can open, and nothing is written before one starts.
func TestASecurePipelineIsResumedWithTheDeliveryCheckOff(t *testing.T) {
	cfg := deliveryTestConfig(t)
	off := false
	cfg.Delivery.Enabled = &off
	boot := func() *pipelinePkg.Executor {
		w := deliveryTestWiring()
		if err := w.openKey(cfg, []byte("pw")); err != nil {
			t.Fatal(err)
		}
		e := pipelinePkg.NewExecutor(idleStarter{}, "shell")
		if _, err := w.start(context.Background(), deliveryDeps{cfg: cfg, pipelines: e}); err != nil {
			t.Fatal(err)
		}
		return e
	}
	first := boot()
	if files := filesUnder(t, cfg.DataDir); len(files) != 0 {
		t.Fatalf("written with no pipeline: %v", files)
	}
	p, err := pipelinePkg.NewPipeline("kept", t.TempDir(), pipelinePkg.ParsePipelineSpec("one"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(p); err != nil {
		t.Fatal(err)
	}
	sealed := 0
	for name, body := range filesUnder(t, cfg.DataDir) {
		if secfile.IsEncrypted([]byte(body)) {
			sealed++
		} else if name == "/heartbeat/pipelines.rec" || name == "/heartbeat/pipelines.rec.work" {
			t.Fatalf("%s is plain", name)
		}
	}
	if sealed < 2 {
		t.Fatalf("want the journal and the saved tasks sealed, got %d sealed files", sealed)
	}
	if boot().Get(p.ID) == nil {
		t.Fatal("the pipeline was not resumed")
	}
}
