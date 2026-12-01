package council

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRunReadsOnlyAPlainRunID(t *testing.T) {
	o := NewOrchestrator(t.TempDir())
	if err := o.persistRun(&Run{ID: "3f2b8c1e-9d4a-4f6b-8a7c-1e2d3c4b5a69"}); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(o.RunsDir(), "..", "outside.json")
	if err := os.WriteFile(outside, []byte(`{"id":"outside"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	if run, err := o.LoadRun("../outside"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadRun = %+v, %v; want not found", run, err)
	}
	if !bytes.Contains(logged.Bytes(), []byte("run id refused")) || bytes.Contains(logged.Bytes(), []byte("outside")) {
		t.Fatalf("log = %q; want the refusal without the id", logged.String())
	}
	runs, err := o.ListRuns(0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns = %d runs, %v; want the saved run", len(runs), err)
	}
	if _, err := o.LoadRun(runs[0].ID); err != nil {
		t.Fatalf("LoadRun of a saved run: %v", err)
	}
}

func TestPersistRunWritesOnlyAPlainRunID(t *testing.T) {
	o := NewOrchestrator(t.TempDir())
	if err := o.persistRun(&Run{ID: "../outside"}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("persistRun = %v; want refused", err)
	}
	if _, err := os.Stat(filepath.Join(o.RunsDir(), "..", "outside.json")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside the runs folder (stat: %v)", err)
	}
}

func TestCancelAndResumeRefuseAnUnsafeRunID(t *testing.T) {
	o := NewOrchestrator(t.TempDir())
	if err := os.MkdirAll(o.RunsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(o.RunsDir(), "..", "outside")
	outside := target + ".json"
	if err := os.WriteFile(outside, []byte(`{"id":"outside","running":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(outside)

	if o.Cancel("../outside") {
		t.Fatal("Cancel accepted an unsafe id")
	}

	hostile := `{"id":"../outside","running":true,"personas":["x"]}`
	if err := os.WriteFile(filepath.Join(o.RunsDir(), "3f2b8c1e-9d4a-4f6b-8a7c-1e2d3c4b5a69.json"), []byte(hostile), 0o600); err != nil {
		t.Fatal(err)
	}
	o.ResumeInterrupted()

	after, _ := os.ReadFile(outside)
	if !bytes.Equal(before, after) {
		t.Fatalf("a file outside the runs folder changed: %s", after)
	}
	if _, err := os.Stat(target + ".json.tmp"); !os.IsNotExist(err) {
		t.Fatalf("a temp file was written outside the runs folder (stat: %v)", err)
	}
	runs, err := o.ListRuns(0)
	if err != nil || len(runs) != 1 || runs[0].ID != "3f2b8c1e-9d4a-4f6b-8a7c-1e2d3c4b5a69" {
		t.Fatalf("ListRuns = %+v, %v; want the run under its file name id", runs, err)
	}
}
