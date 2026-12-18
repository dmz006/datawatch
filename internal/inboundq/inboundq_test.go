package inboundq

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

func TestSavedItemSurvivesReopenUntilDone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	q, _ := Open(p, nil, 4)
	if _, err := q.Add("a", []byte(`{"x":1}`)); err != nil {
		t.Fatal(err)
	}
	q2, err := Open(p, nil, 4)
	if err != nil || len(q2.Pending()) != 1 {
		t.Fatalf("reopen: %v pending=%d", err, len(q2.Pending()))
	}
	if err := q2.Done("a"); err != nil {
		t.Fatal(err)
	}
	q3, _ := Open(p, nil, 4)
	if len(q3.Pending()) != 0 || !q3.Seen("a") {
		t.Fatal("handled item must not replay and must stay known")
	}
	if dup, _ := q3.Add("a", []byte(`{}`)); !dup {
		t.Fatal("a handled id must be a duplicate")
	}
}

func TestFullQueueAnswersAnError(t *testing.T) {
	q, _ := Open(filepath.Join(t.TempDir(), "q.json"), nil, 2)
	_, _ = q.Add("a", []byte(`1`))
	_, _ = q.Add("b", []byte(`2`))
	if _, err := q.Add("c", []byte(`3`)); !errors.Is(err, ErrFull) {
		t.Fatalf("want ErrFull, got %v", err)
	}
	if len(q.Pending()) != 2 {
		t.Fatal("a refused item must not be saved")
	}
}

func TestFailedSaveKeepsNothing(t *testing.T) {
	dir := t.TempDir()
	q, _ := Open(filepath.Join(dir, "missing", "q.json"), nil, 2)
	if _, err := q.Add("a", []byte(`1`)); err == nil {
		t.Fatal("a failed write must be an error")
	}
	if len(q.Pending()) != 0 {
		t.Fatal("unsaved item must not be pending")
	}
}

func TestSecureFileIsNotPlainText(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	key := bytes.Repeat([]byte{7}, 32)
	q, _ := Open(p, key, 2)
	_, _ = q.Add("a", []byte(`"secret-body"`))
	raw, _ := os.ReadFile(p)
	if bytes.Contains(raw, []byte("secret-body")) {
		t.Fatal("secure mode must encrypt the queue file")
	}
	q2, err := Open(p, key, 2)
	if err != nil || len(q2.Pending()) != 1 {
		t.Fatalf("reopen with key: %v", err)
	}
}

func alerts(q *Queue) *[]string {
	var got []string
	q.SetAlert(func(n alertspkg.Notice) {
		title, body := n.Text()
		got = append(got, n.Code()+"|"+string(n.Level())+"|"+title+"|"+body)
	})
	return &got
}

func TestStartedItemIsPausedNotRunAfterARestart(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	q, _ := Open(p, nil, 4)
	_, _ = q.Add("a", []byte(`1`))
	_, _ = q.Add("b", []byte(`2`))
	if err := q.Start("a"); err != nil {
		t.Fatal(err)
	}
	q2, _ := Open(p, nil, 4)
	got := alerts(q2)
	run := q2.Recover()
	if len(run) != 1 || run[0].ID != "b" {
		t.Fatalf("only the never-started item may run, got %v", run)
	}
	if pz := q2.Paused(); len(pz) != 1 || pz[0].ID != "a" || pz[0].Paused == "" {
		t.Fatalf("started item must be paused with a reason, got %v", pz)
	}
	if len(*got) != 1 || !strings.HasPrefix((*got)[0], "inbound_item_paused|warn|Saved inbound item paused|") {
		t.Fatalf("want one inbound_item_paused warn alert, got %v", *got)
	}
	q3, _ := Open(p, nil, 4)
	if len(q3.Paused()) != 1 || len(q3.Recover()) != 1 {
		t.Fatal("paused item must stay paused across another restart")
	}
}

func TestUnreadableFileIsKeptAsideAndAlerted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "q.json")
	if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	q, err := Open(p, nil, 4)
	if err != nil {
		t.Fatalf("an unreadable file must not stop the queue: %v", err)
	}
	got := alerts(q)
	if len(*got) != 1 || !strings.HasPrefix((*got)[0], "inbound_queue_unreadable|warn|Saved inbound items could not be read|") {
		t.Fatalf("want one inbound_queue_unreadable warn alert, got %v", *got)
	}
	kept, _ := os.ReadFile(p + ".unreadable")
	if string(kept) != "not json" {
		t.Fatalf("unreadable file must be kept untouched, got %q", kept)
	}
	if _, err := q.Add("a", []byte(`1`)); err != nil {
		t.Fatal(err)
	}
}

func TestSetAsideKeepsTheItemUntouched(t *testing.T) {
	q, _ := Open(filepath.Join(t.TempDir(), "q.json"), nil, 4)
	got := alerts(q)
	_, _ = q.Add("a", []byte(`"x"`))
	if err := q.SetAside("a", "unreadable saved item"); err != nil {
		t.Fatal(err)
	}
	pz := q.Paused()
	if len(pz) != 1 || string(pz[0].Data) != `"x"` || len(q.Pending()) != 0 || len(*got) != 1 {
		t.Fatalf("paused=%v pending=%v alerts=%v", pz, q.Pending(), *got)
	}
}
