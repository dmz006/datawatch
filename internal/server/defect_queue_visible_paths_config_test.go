package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
)

func operatorVisibleGlobsGet(t *testing.T, s *Server) []string {
	t.Helper()
	var dq struct {
		TinyFix config.DefectQueueTinyFixSettings `json:"tiny_fix"`
	}
	if err := json.Unmarshal(getAutonomousConfigMap(t, s)["defect_queue"], &dq); err != nil {
		t.Fatal(err)
	}
	return dq.TinyFix.OperatorVisiblePathGlobs
}

// Source: docs/howto/automata-defect-queue.md, "Settings": Every key can be set from PUT /api/config; lists are comma separated.
func TestDefectQueueOperatorVisiblePathsWrittenThroughTheConfigRoute(t *testing.T) {
	s, _ := newLoopServer(t)
	if got := operatorVisibleGlobsGet(t, s); !reflect.DeepEqual(got, []string{"cmd/**"}) {
		t.Fatalf("GET before any write = %v, want the shipped list", got)
	}
	putJSON(t, s.handlePutConfig, "/api/config", map[string]any{
		"autonomous.defect_queue.tiny_fix.operator_visible_path_globs": "internal/server/web/**,cmd/**,internal/server/api.go",
	})
	want := []string{"internal/server/web/**", "cmd/**", "internal/server/api.go"}
	if got := operatorVisibleGlobsGet(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("GET after the write = %v, want %v", got, want)
	}
	saved, err := config.Load(s.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.Autonomous.DefectQueue.TinyFix.OperatorVisiblePathGlobs; !reflect.DeepEqual(got, want) {
		t.Fatalf("list stored in the config file = %v, want %v", got, want)
	}
}
