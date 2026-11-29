package main

// Behaviour tests the review found missing (review-weekly-scr7-report, A,
// non-blocking):
//
//  1. the wiring test still passed when the daemon's wireDependencyUpdateStatus
//     call in main.go was removed (or commented out): the old tests either
//     wired their own sink or grepped main.go, and a plain text match is
//     satisfied by dead, commented-out code;
//  2. wrong mappings of the "updated" and "needs attention" outcomes
//     survived: the old tests only pinned the "nothing to update" arm.

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mcp"
)

// duStoredRun returns a manager and a running coordinator whose persisted
// weekly run reported the given autonomous outcome.
func duStoredRun(t *testing.T, outcome string) *autonomouspkg.Manager {
	t.Helper()
	dir := t.TempDir()
	m, err := autonomouspkg.NewManager(dir, autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	state := `{"last_run":"2026-11-16T05:00:00Z","title":"dependency_update","automaton_id":"gone","reported":true,` +
		`"history":[{"title":"dependency_update","at":"2026-11-16T06:00:00Z","report":{"outcome":"` + outcome + `"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "autonomous", "dependency_update_state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	c := autonomouspkg.NewCoordinator(m, duNoStarter{})
	c.Start()
	t.Cleanup(c.Stop)
	return m
}

// Main.go must attach the weekly pass to the daemon's own MCP server (the
// one that also answers /api/mcp/call) with live code. This is read through
// the parsed syntax tree, so a removed call, a commented-out call and a
// call pointed at a dead sink all fail here; the earlier text grep was
// satisfied by commented-out text and its behavioural half wired its own sink.
func TestDaemonMainWiresDependencyUpdateStatusAsLiveCode(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	type wiringCall struct{ first, second string }
	var calls []wiringCall
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || id.Name != "wireDependencyUpdateStatus" || len(call.Args) == 0 {
			return true
		}
		c := wiringCall{}
		if id0, ok := call.Args[0].(*ast.Ident); ok {
			c.first = id0.Name
		} else {
			c.first = "(non-identifier expression)"
		}
		if len(call.Args) >= 2 {
			if id1, ok := call.Args[1].(*ast.Ident); ok {
				c.second = id1.Name
			} else {
				c.second = "(non-identifier expression)"
			}
		} else {
			c.second = "(missing second argument)"
		}
		calls = append(calls, c)
		return true
	})
	for _, c := range calls {
		if c.first == "mcpSrv" && c.second != "nil" {
			return // the daemon's MCP server is given the weekly pass's state
		}
	}
	t.Fatalf("main.go has no live wireDependencyUpdateStatus(mcpSrv, <autonomous manager>) call: found %d call(s): %+v", len(calls), calls)
}

// Every autonomous outcome must reach the tool as its exact operator-facing
// string, through the real MCP call path the daemon serves. Wrong arms are
// each a failure: previously only the "nothing to update" arm was pinned,
// so an "updated" or "needs attention" outcome mapped to the wrong string
// passed the suite.
func TestDependencyUpdateOutcomeMappingEachArm(t *testing.T) {
	cases := []struct{ stored, want string }{
		{"updated", mcp.DependencyUpdateOutcomeUpdated},
		{"nothing_to_update", mcp.DependencyUpdateOutcomeNothingToDo},
		{"needs_attention", mcp.DependencyUpdateOutcomeNeedsAttention},
	}
	for _, c := range cases {
		t.Run(c.stored, func(t *testing.T) {
			m := duStoredRun(t, c.stored)
			srv := mcp.New("testhost", nil, &config.MCPConfig{Enabled: true}, t.TempDir(), mcp.Options{Version: "test"})
			wireDependencyUpdateStatus(srv, m)
			out, err := srv.Invoke(context.Background(), "dependency_update_status", nil)
			if err != nil {
				t.Fatalf("Invoke dependency_update_status: %v", err)
			}
			var b struct {
				LastRunAt             string `json:"last_run_at"`
				LastRunAutomatonTitle string `json:"last_run_automaton_title"`
				LastRunOutcome        string `json:"last_run_outcome"`
			}
			if err := json.Unmarshal([]byte(out), &b); err != nil {
				t.Fatalf("bad tool output %q: %v", out, err)
			}
			if b.LastRunOutcome != c.want {
				t.Fatalf("stored outcome %q was mapped to %q, want %q", c.stored, b.LastRunOutcome, c.want)
			}
			if b.LastRunAt == "" || b.LastRunAutomatonTitle != "dependency_update" {
				t.Fatalf("last-run fields = %+v", b)
			}
		})
	}
}
