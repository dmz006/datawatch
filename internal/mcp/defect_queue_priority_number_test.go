package mcp

import (
	"context"
	"strings"
	"testing"
)

// Source: docs/mcp.md, autonomous_defect_intake, the priority row.
func TestDefectMCP_IntakeSendsTheGivenNumber(t *testing.T) {
	var calls []defectCall
	s := capacityTestServer(t, defectProxy(&calls, 200, `{"route":"new_batch"}`))
	res, err := s.handleAutonomousDefectIntake(context.Background(),
		callReq(map[string]any{"id": "d", "title": "crash", "project": "p", "priority": float64(7)}))
	if err != nil || res.IsError {
		t.Fatalf("err=%v res=%+v", err, res)
	}
	if !strings.Contains(calls[0].body, `"priority":7`) {
		t.Fatalf("priority 7 not sent: %s", calls[0].body)
	}
}
