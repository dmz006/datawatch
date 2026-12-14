package session

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// chunkedTmux sends the task through the real typing layer (TmuxManager, which
// splits it at tmuxSendChunk) while FakeTmux still plays the pane.
type chunkedTmux struct {
	*FakeTmux
}

func (c *chunkedTmux) SendKeys(session, keys string) error {
	if err := (&TmuxManager{}).SendKeys(session, keys); err != nil {
		return err
	}
	tdrSetPane(c.FakeTmux, session, "❯ [Pasted text #1 +500 lines]")
	return c.FakeTmux.SendKeys(session, keys)
}

func (c *chunkedTmux) SendKeysGuarded(session, keys string, settle time.Duration, veto func(pane string) bool) error {
	if err := (&TmuxManager{}).SendKeysGuarded(session, keys, settle, veto); err != nil {
		return err
	}
	tdrSetPane(c.FakeTmux, session, "❯ [Pasted text #1 +500 lines]")
	return c.FakeTmux.SendKeys(session, keys)
}

// rawRecordingTmux puts a tmux on PATH that stores every `send-keys -l` argument
// byte for byte in dir/chunks (one file each, in order) and every call in dir/calls.
func rawRecordingTmux(t *testing.T) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake tmux wrapper uses /bin/sh")
	}
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "chunks"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		`d="` + dir + `"` + "\n" +
		`case "$1" in display-message) exit 0;; capture-pane) cat "$d"/chunks/* 2>/dev/null; exit 0;; esac` + "\n" +
		`if [ "$4" = "-l" ]; then n=$(ls "$d/chunks" | wc -l); printf '%s' "$5" > "$d/chunks/$(printf %03d "$n")"; echo chunk >> "$d/calls"; fi` + "\n" +
		`if [ "$4" = "Enter" ] || [ "$3" = "Enter" ]; then echo Enter >> "$d/calls"; fi` + "\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// docs/howto/sessions-deep-dive.md "Type the text, in chunks if it is large": a large task arrives whole.
func TestAThirtyKilobyteTaskIsSentWholeAndInOrder(t *testing.T) {
	lines := make([]string, 500)
	for i := range lines {
		lines[i] = fmt.Sprintf("Step %04d of the pasted task: keep this line whole and in its place.", i+1)
		lines[i] = lines[i][:59]
	}
	lines[len(lines)-1] += "."
	task := strings.Join(lines, "\n")
	if len(task) != 30000 {
		t.Fatalf("test setup: task is %d bytes, want 30000", len(task))
	}

	dir := rawRecordingTmux(t)
	mgr, fake := newTestManagerWithFake(t)
	sess := tdrSaveWaiting(t, mgr, "big1")
	mgr.store.Mutate(func() { sess.BackendFamily, sess.DaemonDeliversTask, sess.Task = "claude-code", true, task })
	tdrSetPane(fake, sess.TmuxSession, tdIdlePane)
	fake.NoEcho = true
	mgr.tmux = &chunkedTmux{FakeTmux: fake}
	c := tdrInstallFakeClock(t, mgr, time.Unix(0, 0).UTC())
	mgr.sleepFn = c.sleep
	if !mgr.ClaimTaskDelivery(sess.FullID) {
		t.Fatal("ClaimTaskDelivery lost the claim")
	}
	if err := mgr.DeliverOneShotTask(sess.FullID, task, 1, 5*time.Second, 100*time.Millisecond); err != nil {
		t.Fatalf("DeliverOneShotTask: %v (%s)", err, mgr.TaskDeliveryFailure(sess.FullID))
	}

	files, err := filepath.Glob(filepath.Join(dir, "chunks", "*"))
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) > tmuxSendChunk {
			t.Errorf("chunk %d is %d bytes, above tmuxSendChunk %d", i, len(b), tmuxSendChunk)
		}
		got.Write(b)
	}
	wantChunks := (len(task) + tmuxSendChunk - 1) / tmuxSendChunk
	if len(files) != wantChunks {
		t.Errorf("task typed in %d chunks, want %d (30000 bytes at %d per chunk)", len(files), wantChunks, tmuxSendChunk)
	}
	if got.String() != task {
		off := 0
		for off < len(got.String()) && off < len(task) && got.String()[off] == task[off] {
			off++
		}
		t.Fatalf("typed text differs from the task at byte offset %d (typed %d bytes, task %d bytes)", off, got.Len(), len(task))
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	wantCalls := strings.Repeat("chunk\n", wantChunks) + "Enter\n"
	if string(calls) != wantCalls {
		t.Errorf("tmux calls = %q, want %d chunks then one Enter", calls, wantChunks)
	}
	if n := taskSends(fake, sess.TmuxSession, task); n != 1 {
		t.Errorf("task reached the typing layer %d times, want exactly 1", n)
	}
	if snap := mgr.store.Snapshot(sess); snap.TaskVerifiedAt == nil {
		t.Error("the task was typed whole but never verified on the pane")
	}
}
