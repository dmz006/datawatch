package autonomous

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func wakeJournalOpen(t *testing.T, dir string) *WakeJournal {
	t.Helper()
	j, err := OpenWakeJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func wakeJournalPending(t *testing.T, j *WakeJournal) []WakeEntry {
	t.Helper()
	entries, err := j.Pending()
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func wakeJournalAll(string) bool { return true }

func wakeJournalFailTask(m *Manager, taskID string) {
	m.emitTaskStatus(&PRD{ID: "prd-1"}, &Task{ID: taskID, Status: TaskFailed}, TaskInProgress, nil, nil)
}

// Source: delivery5-parts/D5-S02 design rule 5: "fill a subscriber queue so the event drops: the record exists".
func TestWakeJournaledBeforeASubscriberDropsIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wakes")
	m := &Manager{}
	d := m.lifecycleBus()
	defer d.Close()
	failed := TaskStatusKind(TaskFailed)
	m.SetWakeJournal(wakeJournalOpen(t, dir), func(kind string) bool { return kind == failed })

	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	s, cancel := d.subscribeCounted(LifecycleFilter{Kinds: []string{failed}}, func(LifecycleEvent) {
		once.Do(func() { close(started) })
		<-release
	})
	defer func() { cancel(); close(release) }()

	wakeJournalFailTask(m, "t-held")
	<-started
	for i := 0; i < lifecycleQueueSize; i++ {
		wakeJournalFailTask(m, fmt.Sprintf("t-%d", i))
	}
	wakeJournalFailTask(m, "t-dropped")
	if n := s.dropped.Load(); n != 1 {
		t.Fatalf("dropped = %d, want 1", n)
	}

	for _, e := range wakeJournalPending(t, wakeJournalOpen(t, dir)) {
		if e.TaskID == "t-dropped" {
			if e.EventID == "" || e.Kind != failed || e.AutomatonID != "prd-1" || e.NewStatus != string(TaskFailed) || e.At.IsZero() {
				t.Fatalf("entry = %+v", e)
			}
			return
		}
	}
	t.Fatal("the dropped event has no journal entry")
}

// Source: delivery5-parts/D5-S02 design rule 5: "saves the request before publishing the event".
func TestWakeJournalSavesBeforePublishing(t *testing.T) {
	j := wakeJournalOpen(t, t.TempDir())
	m := &Manager{}
	d := m.lifecycleBus()
	defer d.Close()
	m.SetWakeJournal(j, wakeJournalAll)

	d.mu.Lock()
	var once sync.Once
	unlock := func() { once.Do(d.mu.Unlock) }
	defer unlock()
	done := make(chan struct{})
	go func() { defer close(done); wakeJournalFailTask(m, "t1") }()
	waitFor(t, "entry saved while publish is held", func() bool {
		entries, err := j.Pending()
		return err == nil && len(entries) == 1
	})
	unlock()
	<-done
}

// Source: delivery5-parts/D5-S02 Required: "Append (durable), Pending(), Done(id). Survives reopen."
func TestWakeJournalSurvivesReopenAndDone(t *testing.T) {
	dir := t.TempDir()
	j := wakeJournalOpen(t, dir)
	at := time.Now().UTC()
	for i, id := range []string{"ev-b", "ev-a"} {
		if err := j.Append(WakeEntry{EventID: id, Kind: "automation.blocked", AutomationID: "au-1", At: at.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	got := wakeJournalPending(t, wakeJournalOpen(t, dir))
	if len(got) != 2 || got[0].EventID != "ev-b" || got[1].EventID != "ev-a" || got[0].AutomationID != "au-1" {
		t.Fatalf("after reopen = %+v", got)
	}
	for range 2 {
		if err := j.Done("ev-b"); err != nil {
			t.Fatal(err)
		}
	}
	got = wakeJournalPending(t, wakeJournalOpen(t, dir))
	if len(got) != 1 || got[0].EventID != "ev-a" {
		t.Fatalf("after done = %+v", got)
	}
}

// Source: delivery5-parts/D5-S02 Required: "NEVER Details, decision or verdict text"; new status "only when it is a plain code".
func TestWakeJournalEntryHoldsIDsAndCodesOnly(t *testing.T) {
	dir := t.TempDir()
	j := wakeJournalOpen(t, dir)
	m := &Manager{}
	defer m.lifecycleBus().Close()
	m.SetWakeJournal(j, wakeJournalAll)
	const secret = "SECRET words"
	m.emit(LifecycleEvent{
		Kind: TaskStatusKind(TaskBlocked), Level: LevelTask, PRDID: "prd-1", TaskID: "t1", NewStatus: secret,
		Details:  secret,
		Decision: &Decision{Kind: secret, Actor: secret},
		Verdict:  &GuardrailVerdict{Summary: secret, Issues: []string{secret}},
	})
	got := wakeJournalPending(t, j)
	if len(got) != 1 || got[0].NewStatus != "" || got[0].TaskID != "t1" {
		t.Fatalf("entries = %+v", got)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "SECRET") {
			t.Fatalf("%s holds free words: %s", f.Name(), data)
		}
	}
}

// Source: delivery5-parts/D5-S02 Required: "A torn or unreadable entry is reported, never counted as 'nothing there'."
func TestWakeJournalReportsTornAndUnreadableEntries(t *testing.T) {
	for _, name := range []string{".tmp-123", "ev-torn.json"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"event_id":"ev-to`), 0o600); err != nil {
			t.Fatal(err)
		}
		j := wakeJournalOpen(t, dir)
		entries, err := j.Pending()
		if !errors.Is(err, ErrWakeEntryUnreadable) || !strings.Contains(err.Error(), name) || len(entries) != 0 {
			t.Fatalf("%s: entries=%v err=%v", name, entries, err)
		}
		if err := j.Append(WakeEntry{EventID: "ev-good", Kind: "task.failed"}); err != nil {
			t.Fatal(err)
		}
		entries, err = j.Pending()
		if !errors.Is(err, ErrWakeEntryUnreadable) || len(entries) != 1 || entries[0].EventID != "ev-good" {
			t.Fatalf("%s with a good entry: entries=%v err=%v", name, entries, err)
		}
	}

	dir := filepath.Join(t.TempDir(), "wakes")
	j := wakeJournalOpen(t, dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Pending(); err == nil {
		t.Fatal("a folder that cannot be listed read as nothing there")
	}
}

// Source: delivery5-parts/D5-S02 Required: "A failed append never stops the event; keep the last error readable".
func TestWakeJournalFailedAppendStillPublishes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wakes")
	j := wakeJournalOpen(t, dir)
	m := &Manager{}
	defer m.lifecycleBus().Close()
	m.SetWakeJournal(j, wakeJournalAll)
	c := &collector{}
	m.Subscribe(LifecycleFilter{}, c.add)
	if err := j.LastError(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	wakeJournalFailTask(m, "t1")
	waitFor(t, "event published", func() bool { return len(c.snapshot()) == 1 })
	if j.LastError() == nil {
		t.Fatal("the failed append left no error to read")
	}
}

// Source: delivery5-parts/D5-S02 Required: "Nil: today's behaviour. Events forwarded from another computer are not journaled."
func TestWakeJournalSkipsUnwantedForwardedAndUnset(t *testing.T) {
	j := wakeJournalOpen(t, t.TempDir())
	m := recvManager(recvEnabled(), recvLocal)
	defer m.lifecycleBus().Close()
	c := &collector{}
	m.Subscribe(LifecycleFilter{}, c.add)

	wakeJournalFailTask(m, "before-set")
	m.SetWakeJournal(j, func(kind string) bool { return kind == PRDStatusKind(PRDCompleted) })
	wakeJournalFailTask(m, "unwanted")
	if err := m.ReceiveForwardedEvent(recvEnvelope(recvPRDEvent(), originChain())); err != nil {
		t.Fatal(err)
	}
	m.SetWakeJournal(nil, nil)
	m.emit(LifecycleEvent{Kind: PRDStatusKind(PRDCompleted), Level: LevelPRD, PRDID: "after-unset"})

	waitFor(t, "all events published", func() bool { return len(c.snapshot()) == 4 })
	if got := wakeJournalPending(t, j); len(got) != 0 {
		t.Fatalf("journaled = %+v", got)
	}
}

// Source: delivery5-parts/D5-S02 Required: "Append must take no Manager or store lock."
func TestWakeJournalAppendTakesNoManagerOrStoreLock(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := wakeJournalOpen(t, t.TempDir())
	m := &Manager{store: store}
	defer m.lifecycleBus().Close()
	m.SetWakeJournal(j, wakeJournalAll)

	m.mu.Lock()
	defer m.mu.Unlock()
	store.WithLock(func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.emit(LifecycleEvent{Kind: TaskStatusKind(TaskFailed), Level: LevelTask, PRDID: "prd-1", TaskID: "t1"})
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("emit waits for a Manager or store lock")
		}
	})
	if got := wakeJournalPending(t, j); len(got) != 1 {
		t.Fatalf("entries = %+v", got)
	}
}
