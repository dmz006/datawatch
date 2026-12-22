package server

import (
	"net/http"
	"strings"
	"testing"
)

// docs/datawatch-definitions.md, "PRD git worktree": a base that is not a branch name
// is refused; a reported one is not taken as the Automaton's branch.

func TestBranchInputSetGitRefusesABadBaseBeforeAnyWrite(t *testing.T) {
	for _, body := range []string{
		`{"auto_pr":true,"base_branch":"--x","push_on_complete":"branch"}`,
		`{"auto_pr":true,"base_branch":"a b"}`,
	} {
		orch := &setGitPushTestOrch{}
		rr := setGitPushPost(t, orch, body)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "branch name") {
			t.Errorf("%s: %d %s; want 400 naming the branch name", body, rr.Code, rr.Body.String())
		}
		if len(orch.pushCalls) != 0 || orch.gitCalls != 0 {
			t.Errorf("%s: push=%v git=%d; want nothing written", body, orch.pushCalls, orch.gitCalls)
		}
	}
}

func TestBranchInputSetGitAcceptsASlashedBase(t *testing.T) {
	orch := &setGitPushTestOrch{}
	rr := setGitPushPost(t, orch, `{"auto_pr":true,"base_branch":"release/10"}`)
	if rr.Code != http.StatusOK || orch.gitCalls != 1 {
		t.Errorf("%d %s calls=%d", rr.Code, rr.Body.String(), orch.gitCalls)
	}
}
