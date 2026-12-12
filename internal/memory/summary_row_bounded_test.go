package memory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type savedRows struct {
	Backend
	contents []string
}

func (s *savedRows) Save(projectDir, content, summary, role, sessionID string, embedding []float32) (int64, error) {
	s.contents = append(s.contents, content)
	return int64(len(s.contents)), nil
}

// Design piece 48, memory holds lessons only: no whole task in the summary row, no empty hook save.
func TestSessionSummaryRowDoesNotHoldTheWholeTaskAndAnEmptyHookSaveWritesNothing(t *testing.T) {
	rec := &savedRows{}
	r := NewRetriever(rec, &fixedEmbedder{}, 5)
	task := strings.Repeat("t", 1<<20)
	if err := r.SaveSessionSummary("/work/proj", "sess-42", task, "done"); err != nil {
		t.Fatal(err)
	}
	if len(rec.contents) != 1 {
		t.Fatalf("saved %d rows, want 1", len(rec.contents))
	}
	row := rec.contents[0]
	if len(row) > 4096 {
		t.Errorf("summary row is %d bytes for a 1 MB task, want a head or a pointer", len(row))
	}
	if !strings.Contains(row, "sess-42") || !strings.Contains(row, "done") {
		t.Errorf("summary row (%d bytes) must still name the session and hold the summary", len(row))
	}

	dir := t.TempDir()
	transcript := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"message":{"role":"assistant","content":"hi"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	calls := filepath.Join(dir, "curl.calls")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/bash\necho \"$@\" >> " + calls + "\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	scripts := t.TempDir()
	EnsureHookScripts(scripts)
	cmd := exec.Command("bash", filepath.Join(scripts, "datawatch_precompact_hook.sh"))
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(`{"transcript_path":"` + transcript + `"}`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hook failed: %v: %s", err, out)
	}
	if b, err := os.ReadFile(calls); err == nil {
		t.Errorf("a transcript with no user message still posted a save: %s", b)
	}
}

// Positive control: a transcript with a user message must still post its topic.
func TestPreCompactHookPostsTheTopicWhenThereIsAUserMessage(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"message":{"role":"user","content":"fix the build"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	calls := filepath.Join(dir, "curl.calls")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/bash\necho \"$@\" >> " + calls + "\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	scripts := t.TempDir()
	EnsureHookScripts(scripts)
	cmd := exec.Command("bash", filepath.Join(scripts, "datawatch_precompact_hook.sh"))
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(`{"transcript_path":"` + transcript + `"}`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hook failed: %v: %s", err, out)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatalf("want one save with the topic, got none: %v", err)
	}
	if !strings.Contains(string(b), "remember: [pre-compact] Topics: fix the build") {
		t.Errorf("want one save with the topic, got %q", b)
	}
}
