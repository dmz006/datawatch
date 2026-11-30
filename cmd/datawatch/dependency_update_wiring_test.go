package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/mcp"
)

type duSink struct {
	r mcp.DependencyUpdateStateReader
}

func (s *duSink) SetDependencyUpdateState(r mcp.DependencyUpdateStateReader) { s.r = r }

type duNoStarter struct{}

func (duNoStarter) Run(string) error                   { return nil }
func (duNoStarter) Resume(string, string) (any, error) { return nil, nil }

// A stored run reaches the status reader with its time, title and outcome.
func TestDependencyUpdateStatusSourceReadsStoredRun(t *testing.T) {
	dir := t.TempDir()
	m, err := autonomouspkg.NewManager(dir, autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	state := `{"last_run":"2026-11-16T05:00:00Z","title":"dependency_update","automaton_id":"gone","reported":true,` +
		`"history":[{"title":"dependency_update","at":"2026-11-16T06:00:00Z","report":{"outcome":"nothing_to_update"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "autonomous", "dependency_update_state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	c := autonomouspkg.NewCoordinator(m, duNoStarter{})
	c.Start()
	defer c.Stop()
	sink := &duSink{}
	wireDependencyUpdateStatus(sink, m)
	got := sink.r.LastDependencyUpdateRun()
	if got.At.IsZero() || got.AutomatonTitle != "dependency_update" || got.Outcome != mcp.DependencyUpdateOutcomeNothingToDo {
		t.Fatalf("got %+v", got)
	}
}

// The daemon's MCP server (which also answers /api/mcp/call) must be given the
// weekly pass's last run, or dependency_update_status never shows one.
func TestDaemonWiresDependencyUpdateStatus(t *testing.T) {
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "wireDependencyUpdateStatus(mcpSrv, autonomousMgrRef)") {
		t.Fatal("main.go does not attach the weekly dependency update state to the daemon's MCP server")
	}
}
