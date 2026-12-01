package inboundq

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
