package autonomous

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/inboundq"
)

func inboxManager(t *testing.T, path string, maxPending int) (*Manager, *int32) {
	t.Helper()
	q, err := inboundq.Open(path, nil, maxPending)
	if err != nil {
		t.Fatal(err)
	}
	m := recvManager(recvEnabled(), recvLocal)
	m.SetForwardInbox(q)
	var n int32
	m.Subscribe(LifecycleFilter{}, func(LifecycleEvent) { atomic.AddInt32(&n, 1) })
	return m, &n
}

func waitCount(t *testing.T, n *int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(n) != want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := atomic.LoadInt32(n); got != want {
		t.Fatalf("consumer saw %d events, want %d", got, want)
	}
}

func TestForwardInbox_AcceptedEventIsHandledOnceAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forward_inbox.json")
	q, _ := inboundq.Open(path, nil, 0)
	raw := recvPRDEvent()
	raw.Host, raw.Forward = "daemon-a", &ForwardChain{OriginHost: "daemon-a", Hops: 1, Visited: []string{"daemon-a"}}
	data, _ := json.Marshal(raw)
	if _, err := q.Add(raw.ID, data); err != nil {
		t.Fatal(err)
	}

	m, n := inboxManager(t, path, 0)
	m.ReplayForwardInbox()
	waitCount(t, n, 1)

	m2, n2 := inboxManager(t, path, 0)
	m2.ReplayForwardInbox()
	waitCount(t, n2, 0)
}

func TestForwardInbox_AcceptSavesBeforeAnswering(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forward_inbox.json")
	m, n := inboxManager(t, path, 0)
	if err := m.ReceiveForwardedEvent(recvEnvelope(recvPRDEvent(), originChain())); err != nil {
		t.Fatal(err)
	}
	waitCount(t, n, 1)
	q, _ := inboundq.Open(path, nil, 0)
	if !q.Seen("ev-recv-1") || len(q.Pending()) != 0 {
		t.Fatalf("event must be saved and marked handled, pending=%d", len(q.Pending()))
	}
}

func TestForwardInbox_DuplicateIDIsIgnored(t *testing.T) {
	m, n := inboxManager(t, filepath.Join(t.TempDir(), "forward_inbox.json"), 0)
	env := recvEnvelope(recvPRDEvent(), originChain())
	for i := 0; i < 2; i++ {
		if err := m.ReceiveForwardedEvent(env); err != nil {
			t.Fatal(err)
		}
	}
	waitCount(t, n, 1)
}

func TestForwardInbox_UnsavedEventIsAnErrorAndNotPublished(t *testing.T) {
	m, n := inboxManager(t, filepath.Join(t.TempDir(), "gone", "forward_inbox.json"), 0)
	err := m.ReceiveForwardedEvent(recvEnvelope(recvPRDEvent(), originChain()))
	if !errors.Is(err, ErrForwardReceiveSave) {
		t.Fatalf("err=%v, want ErrForwardReceiveSave", err)
	}
	waitCount(t, n, 0)
}

func TestForwardInbox_FullQueueIsAnError(t *testing.T) {
	m, _ := inboxManager(t, filepath.Join(t.TempDir(), "gone", "forward_inbox.json"), 1)
	q, _ := inboundq.Open(filepath.Join(t.TempDir(), "q.json"), nil, 1)
	_, _ = q.Add("other", []byte(`1`))
	m.SetForwardInbox(q)
	err := m.ReceiveForwardedEvent(recvEnvelope(recvPRDEvent(), originChain()))
	if !errors.Is(err, ErrForwardReceiveSave) {
		t.Fatalf("err=%v, want ErrForwardReceiveSave at the bound", err)
	}
}

func TestForwardInbox_StartedEventIsPausedNotRunAgainAfterACrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forward_inbox.json")
	q, _ := inboundq.Open(path, nil, 0)
	ev := recvPRDEvent()
	ev.Host, ev.Forward = "daemon-a", &ForwardChain{OriginHost: "daemon-a", Hops: 1, Visited: []string{"daemon-a"}}
	data, _ := json.Marshal(ev)
	_, _ = q.Add(ev.ID, data)
	if err := q.Start(ev.ID); err != nil {
		t.Fatal(err)
	}

	m, n := inboxManager(t, path, 0)
	m.ReplayForwardInbox()
	waitCount(t, n, 0)
	q2, _ := inboundq.Open(path, nil, 0)
	if pz := q2.Paused(); len(pz) != 1 || pz[0].ID != ev.ID {
		t.Fatalf("started event must be paused, got %v", pz)
	}
}

func TestForwardInbox_UnreadableSavedEventIsSetAsideAndOthersRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "forward_inbox.json")
	q, _ := inboundq.Open(path, nil, 0)
	_, _ = q.Add("bad", []byte(`"not an event"`))
	ev := recvPRDEvent()
	ev.Host, ev.Forward = "daemon-a", &ForwardChain{OriginHost: "daemon-a", Hops: 1, Visited: []string{"daemon-a"}}
	data, _ := json.Marshal(ev)
	_, _ = q.Add(ev.ID, data)

	m, n := inboxManager(t, path, 0)
	m.ReplayForwardInbox()
	waitCount(t, n, 1)
	q2, _ := inboundq.Open(path, nil, 0)
	if pz := q2.Paused(); len(pz) != 1 || pz[0].ID != "bad" {
		t.Fatalf("unreadable event must be kept aside, got %v", pz)
	}
}
