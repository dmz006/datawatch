package mcp

import (
	"context"
	"testing"
)

// Question q-18edb8a89f6b5c5301f2, answer A: no caller can set the mark, so the task tools forward no such argument.
func TestToolAutonomousTaskWritesNeverForwardDaemonAddedMark(t *testing.T) {
	s, f := editGuardServer(t)
	args := map[string]any{"id": "prd-1", "story_id": "st1", "task_id": "task-9", "title": "t", "new_spec": "x", "daemon_added": true}
	if _, err := s.handleAutonomousPRDAddTask(context.Background(), callReq(args)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.handleAutonomousPRDEditTask(context.Background(), callReq(args)); err != nil {
		t.Fatal(err)
	}
	if len(f.recs) != 2 {
		t.Fatalf("got %d requests, want 2", len(f.recs))
	}
	for _, r := range f.recs {
		if _, ok := r.body["daemon_added"]; ok {
			t.Errorf("%s forwarded daemon_added", r.path)
		}
	}
}
