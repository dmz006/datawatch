package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The limit lives in the record, so a restart does not open a new hour.
func TestTheTestMessageLimitSurvivesARestart(t *testing.T) {
	h := newHarness(t)
	h.pass()
	send := func() error {
		_, err := h.e.TestMessage(context.Background())
		return err
	}
	if err := send(); err != nil {
		t.Fatalf("the first: %v", err)
	}
	h.open() // the daemon restarts; the saved send times must still count
	if err := send(); !errors.Is(err, ErrTestTooSoon) {
		t.Fatalf("at once again after a restart: %v", err)
	}
	sent := 0
	for i := 0; i < 8; i++ { // once a minute, restarting between the tries
		h.now = h.now.Add(time.Minute)
		h.open()
		if err := send(); err == nil {
			sent++
		} else if !errors.Is(err, ErrTestTooSoon) {
			t.Fatalf("minute %d after a restart: %v", i+1, err)
		}
	}
	if sent != testsPerHour-1 {
		t.Fatalf("accepted %d more in the first hour across restarts, want %d", sent, testsPerHour-1)
	}
	if n := h.sender.count(); n != testsPerHour {
		t.Fatalf("sent %d in the first hour, want %d", n, testsPerHour)
	}
	h.now = h.now.Add(time.Hour)
	if err := send(); err != nil {
		t.Fatalf("one hour later, from the saved record: %v", err)
	}
	if n := h.sender.count(); n != testsPerHour+1 {
		t.Fatalf("sent %d, want %d", n, testsPerHour+1)
	}
}

// A test message that cannot be counted cannot be sent either: a restart must
// not let the hour start again.
func TestTheTestMessageIsRefusedWhenItsCountCannotBeSaved(t *testing.T) {
	h := newHarness(t)
	h.pass()
	h.diskOK = false
	if _, err := h.e.TestMessage(context.Background()); !errors.Is(err, ErrCannotRecord) {
		t.Fatalf("%v", err)
	}
	if n := h.sender.count(); n != 0 {
		t.Fatalf("sent %d without a saved count", n)
	}
}

// While the record cannot be read the check is red and the test message is
// refused without overwriting whatever the record is; it is the operator's to
// repair.
func TestTheTestMessageIsRefusedAndTheRecordIsKeptWhileBroken(t *testing.T) {
	h := newHarness(t)
	h.pass()
	broken := []byte("{ not a record")
	if err := os.WriteFile(filepath.Join(h.dir, stateFileName), broken, 0o600); err != nil {
		t.Fatalf("corrupt the record: %v", err)
	}
	h.open()
	if _, err := h.e.TestMessage(context.Background()); !errors.Is(err, ErrRecords) {
		t.Fatalf("%v", err)
	}
	if n := h.sender.count(); n != 0 {
		t.Fatalf("sent %d while the record cannot be read", n)
	}
	data, err := os.ReadFile(filepath.Join(h.dir, stateFileName))
	if err != nil || string(data) != string(broken) {
		t.Fatalf("the broken record was touched: %q %v", data, err)
	}
}
