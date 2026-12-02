package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Source: docs/mcp.md, autonomous_defect_intake, the priority row.
func TestDefectMCP_IntakeSendsPriorityOnlyWhenGiven(t *testing.T) {
	var calls []defectCall
	s := capacityTestServer(t, defectProxy(&calls, 200, `{"route":"new_batch"}`))
	for _, args := range []map[string]any{
		{"id": "d1", "title": "crash", "project": "p"},
		{"id": "d2", "title": "crash", "project": "p", "priority": float64(0)},
	} {
		res, err := s.handleAutonomousDefectIntake(context.Background(), callReq(args))
		if err != nil || res.IsError {
			t.Fatalf("err=%v res=%+v", err, res)
		}
	}
	if c := calls[0]; c.method != http.MethodPost || strings.Contains(c.body, `"priority"`) {
		t.Errorf("priority sent without the argument: %s", c.body)
	}
	if !strings.Contains(calls[1].body, `"priority":0`) {
		t.Errorf("explicit priority 0 not sent: %s", calls[1].body)
	}
}
