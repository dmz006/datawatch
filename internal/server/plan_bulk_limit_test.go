package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Source: 02-design.md order of work, row 4, "the plan limit raised to 2000".
func TestBulkAttachTakes2000IDsAndRefuses2001(t *testing.T) {
	rr := newRelRig(t)
	id := rr.releasePlan(t, "12.0")
	ids := make([]string, 2000)
	for i := range ids {
		ids[i] = fmt.Sprintf("a-none-%04d", i)
	}
	if code, o := rr.send(t, http.MethodPost, "/api/plans/"+id+"/attach", map[string]any{"ids": ids}); code != http.StatusOK {
		t.Fatalf("2000 ids: %d %v", code, o)
	}
	code, o := rr.send(t, http.MethodPost, "/api/plans/"+id+"/attach", map[string]any{"ids": append(ids, "a-none-2000")})
	if code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(o), "at most 2000") {
		t.Fatalf("2001 ids: %d %v", code, o)
	}
}
