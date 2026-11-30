package mcp

import (
	"fmt"
	"testing"
)

// uses is a list, handled like roles: absent keeps the stored list and an empty
// list restores the kind's default.
func TestLLMBody_Uses(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{[]any{"plan", "check"}, "[plan check]"},
		{`["task"]`, "[task]"},
		{[]any{}, "[]"},
	} {
		body := map[string]any{}
		if err := attachUses(body, callReq(map[string]any{"uses": tc.in})); err != nil {
			t.Fatalf("%v: %v", tc.in, err)
		}
		if got := fmt.Sprint(body["uses"]); got != tc.want {
			t.Errorf("uses %v: %s, want %s", tc.in, got, tc.want)
		}
	}
	body := map[string]any{}
	if err := attachUses(body, callReq(map[string]any{"name": "l"})); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["uses"]; ok {
		t.Error("an absent value must stay absent")
	}
	if err := attachUses(body, callReq(map[string]any{"uses": 3})); err == nil {
		t.Error("a non-list was accepted")
	}
}
