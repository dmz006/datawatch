package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/inboundq"
	"github.com/dmz006/datawatch/internal/messaging"
)

func postComment(b *Backend, text string) int {
	payload := `{"comment":{"body":"` + text + `"},"sender":{"login":"x"},"issue":{"number":7}}`
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(payload))
	req.Header.Set("X-GitHub-Event", "issue_comment")
	rr := httptest.NewRecorder()
	b.handleWebhook(rr, req)
	return rr.Code
}

func runOnce(t *testing.T, path string) int32 {
	t.Helper()
	q, err := inboundq.Open(path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := New("127.0.0.1:0", "")
	b.SetQueue(q)
	var n int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = b.Subscribe(ctx, func(messaging.Message) { atomic.AddInt32(&n, 1) })
		close(done)
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done
	return atomic.LoadInt32(&n)
}

func TestAcceptedWebhookIsHandledOnceAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "github_inbox.json")
	q, _ := inboundq.Open(path, nil, 0)
	b := New("127.0.0.1:0", "")
	b.SetQueue(q)
	if code := postComment(b, "run it"); code != http.StatusOK {
		t.Fatalf("status=%d", code)
	}
	if got := runOnce(t, path); got != 1 {
		t.Fatalf("after restart handled %d times, want 1", got)
	}
	if got := runOnce(t, path); got != 0 {
		t.Fatalf("after a second restart handled %d times, want 0", got)
	}
}

func TestWebhookAnswersErrorWhenItCannotBeSaved(t *testing.T) {
	q, _ := inboundq.Open(filepath.Join(t.TempDir(), "gone", "inbox.json"), nil, 0)
	b := New("127.0.0.1:0", "")
	b.SetQueue(q)
	if code := postComment(b, "run it"); code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503", code)
	}
	select {
	case m := <-b.msgs:
		t.Fatalf("unsaved message must not be queued: %+v", m)
	default:
	}
}

func TestWebhookAnswersErrorWhenQueueIsFull(t *testing.T) {
	q, _ := inboundq.Open(filepath.Join(t.TempDir(), "inbox.json"), nil, 1)
	b := New("127.0.0.1:0", "")
	b.SetQueue(q)
	if code := postComment(b, "one"); code != http.StatusOK {
		t.Fatalf("status=%d", code)
	}
	if code := postComment(b, "two"); code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 at the bound", code)
	}
}
