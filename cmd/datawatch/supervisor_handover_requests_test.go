package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/server"
	"github.com/dmz006/datawatch/internal/session"
)

const handoverAskMarker = "handover-words-marker-7f3a"

func createHandoverAsk(t *testing.T, r *delivery.Requests, scopeID, key, ask string) delivery.RequestView {
	t.Helper()
	in, err := delivery.SurfaceCreate(map[string]string{
		"kind": "ask", "role": "supervisor", "scope_kind": "project", "scope_id": scopeID, "key": key, "ask": ask,
	})
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := r.Create(context.Background(), delivery.Caller{Kind: delivery.CallerOperator, Surface: delivery.SurfaceREST}, in)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Source: docs/howto/requests.md, "Who gets it", and docs/howto/supervisor-fresh-sessions.md, "The three layers" (open requests in the handover).
func TestSupervisorHandoverReadsTheRequestStore(t *testing.T) {
	cfg := deliveryTestConfig(t)
	cfg.Projects = map[string]config.ProjectConfigEntry{"demo": {Dir: t.TempDir()}, "other": {Dir: t.TempDir()}}
	sched, err := session.NewScheduleStore(filepath.Join(cfg.DataDir, "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	hs := server.New(&cfg.Server, cfg, "", cfg.DataDir, nil, "test-host", nil)
	w := deliveryTestWiring()
	deps := wireSupervisorSetup(hs, cfg, sched, nil, nil)
	if deps == nil {
		t.Fatal("supervisor set-up is not wired")
	}
	deps.Requests = supervisorOpenRequestSource(w.requestStore)
	handover := func() string {
		t.Helper()
		task, _, err := deps.SpawnTask("demo", "claude-sonnet-5-5", "", "")
		if err != nil {
			t.Fatal(err)
		}
		return task
	}

	if before := handover(); !strings.Contains(before, "Open requests could not be read: cannot tell what is open.") {
		t.Fatalf("before the store opens:\n%s", before)
	}

	if err := w.openKey(cfg, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	q, err := openStartupQueue(queueStorePath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := w.start(ctx, deliveryDeps{cfg: cfg, sessions: wireTestManager(t, cfg), queue: q, firstPassDelay: time.Hour}); err != nil {
		t.Fatal(err)
	}
	reqs := w.requestStore()
	if reqs == nil {
		t.Fatal("no request store after start")
	}
	mine := createHandoverAsk(t, reqs, "demo", "handover-demo", handoverAskMarker)
	other := createHandoverAsk(t, reqs, "other", "handover-other", "other project words")

	after := handover()
	if !strings.Contains(after, "- "+mine.ID+" ") {
		t.Fatalf("the demo request %s is missing:\n%s", mine.ID, after)
	}
	if strings.Contains(after, handoverAskMarker) {
		t.Fatalf("the request words reached the handover:\n%s", after)
	}
	if strings.Contains(after, other.ID) {
		t.Fatalf("another project's request %s reached the handover:\n%s", other.ID, after)
	}
}

func TestSupervisorHandoverWiredBeforeSpawnHook(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	const line = "supDeps.Requests = supervisorOpenRequestSource(deliveryWire.requestStore)"
	const hook = "mgr.SetScheduledSpawnTaskHook(supervisorSpawnTaskHook(cfg, supDeps))"
	at, hookAt := strings.Index(string(src), line), strings.Index(string(src), hook)
	if at < 0 {
		t.Fatalf("main.go lacks %q", line)
	}
	if hookAt < 0 || at > hookAt {
		t.Fatalf("%q must come before the spawn hook", line)
	}
}
