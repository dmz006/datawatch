package router

import (
	"net/http"
	"strings"
	"testing"
)

// Words of docs/datawatch-definitions.md "Status detail": chat prints the block's text and keeps the old words for a reply with none.
func TestChatShowsStatusDetail(t *testing.T) {
	const withBlock = `{"id":"ab12","name":"chain","status":"completed","version":4,"members":[{"id":"m1"}],` +
		`"status_detail":{"code":"built_awaiting_proof","kind":"waiting","wording_key":"k","text":"Built, awaiting proof"}}`
	const noBlock = `{"id":"ab12","name":"chain","status":"completed","version":4,"members":[{"id":"m1"}]}`
	reply := withBlock
	_, port := newFakePeerParent(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte(reply))
	})
	r := setupRetryRouter(t, port)

	t.Run("status prints the block text", func(t *testing.T) {
		resp := r.HandleTestMessage("automation status ab12")
		if len(resp) == 0 || !strings.Contains(resp[0], "automation ab12 (chain): Built, awaiting proof, version 4, 1 members") {
			t.Fatalf("status reply = %v", resp)
		}
		if strings.Contains(resp[0], "status completed") {
			t.Errorf("status reply still prints the raw word: %v", resp)
		}
	})
	t.Run("an action reply prints the block text", func(t *testing.T) {
		resp := r.HandleTestMessage("automation pause ab12")
		if len(resp) == 0 || !strings.Contains(resp[0], "(Built, awaiting proof, version 4)") {
			t.Fatalf("pause reply = %v", resp)
		}
	})
	t.Run("the shipped reply prints the block text", func(t *testing.T) {
		reply = `{"id":"ab12","status":"completed","version":4,"merge_commit":"c123",` +
			`"status_detail":{"code":"built_awaiting_proof","kind":"waiting","wording_key":"k","text":"Built, awaiting proof"}}`
		resp := r.HandleTestMessage("automation shipped ab12 commit=c123")
		if len(resp) == 0 || !strings.Contains(resp[0], "automation ab12 shipped record saved: merge_commit c123 (Built, awaiting proof, version 4)") {
			t.Fatalf("shipped reply = %v", resp)
		}
		if strings.Contains(resp[0], "status completed") {
			t.Errorf("shipped reply still prints the raw word: %v", resp)
		}
	})
	t.Run("a reply without a block keeps the old words", func(t *testing.T) {
		reply = noBlock
		resp := r.HandleTestMessage("automation status ab12")
		if len(resp) == 0 || !strings.Contains(resp[0], "automation ab12 (chain): status completed, version 4, 1 members") {
			t.Fatalf("status reply = %v", resp)
		}
		resp = r.HandleTestMessage("automation pause ab12")
		if len(resp) == 0 || !strings.Contains(resp[0], "(status completed, version 4)") {
			t.Fatalf("pause reply = %v", resp)
		}
	})
	t.Run("a shipped reply without a block keeps the old words", func(t *testing.T) {
		reply = `{"id":"ab12","status":"completed","version":4,"merge_commit":"c123"}`
		resp := r.HandleTestMessage("automation shipped ab12 commit=c123")
		if len(resp) == 0 || !strings.Contains(resp[0], "automation ab12 shipped record saved: merge_commit c123 (status completed, version 4)") {
			t.Fatalf("shipped reply = %v", resp)
		}
	})
}
