package supervisorloop

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/secfile"
)

func TestWaitingWakesSurviveARestartAndAreNotTypedTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "supervisor_wake_memory.json")
	key := bytes.Repeat([]byte{7}, 32)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	typed := []WakeEvent{{Kind: "prd_done", AutomatonID: "a1", TaskID: "t1", Fingerprint: "done", At: now}}
	waiting := []WakeEvent{{Kind: "task_held", AutomatonID: "a2", TaskID: "t2", Fingerprint: "held", At: now}}

	m, err := NewPersistentWakeSendMemory(path, key)
	if err != nil {
		t.Fatal(err)
	}
	_, done := m.Select("s1", typed, nil, time.Hour, now)
	done()
	m.Hold(waiting)

	raw, err := secfile.ReadFile(path, nil)
	if err != nil {
		t.Fatalf("state file not written: %v", err)
	}
	if !secfile.IsEncrypted(raw) {
		t.Fatal("state file is not encrypted")
	}

	restarted, err := NewPersistentWakeSendMemory(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if got := restarted.Waiting(); got != 1 {
		t.Fatalf("waiting wakes after restart = %d, want 1", got)
	}
	again, _ := restarted.Select("s1", typed, nil, time.Hour, now.Add(time.Minute))
	if len(again) != 0 {
		t.Fatalf("an already typed batch was typed again after restart: %v", again)
	}
	if _, err := NewPersistentWakeSendMemory(path, bytes.Repeat([]byte{9}, 32)); err == nil {
		t.Fatal("a wrong key loaded the state file")
	}
}
