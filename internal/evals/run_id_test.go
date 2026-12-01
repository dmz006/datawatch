package evals

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRunReadsOnlyAPlainRunID(t *testing.T) {
	r := NewRunner(t.TempDir())
	saved, err := r.Execute(&Suite{Name: "s"})
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(r.RunsDir(), "..", "outside.json")
	if err := os.WriteFile(outside, []byte(`{"id":"outside"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)

	if run, err := r.LoadRun("../outside"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadRun = %+v, %v; want not found", run, err)
	}
	if !bytes.Contains(logged.Bytes(), []byte("run id refused")) || bytes.Contains(logged.Bytes(), []byte("outside")) {
		t.Fatalf("log = %q; want the refusal without the id", logged.String())
	}
	runs, err := r.ListRuns("", 0)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListRuns = %d runs, %v; want the saved run", len(runs), err)
	}
	if _, err := r.LoadRun(saved.ID); err != nil {
		t.Fatalf("LoadRun of a saved run: %v", err)
	}
}

func TestPersistRunWritesOnlyAPlainRunID(t *testing.T) {
	r := NewRunner(t.TempDir())
	if err := r.persistRun(&Run{ID: "../outside"}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("persistRun = %v; want refused", err)
	}
	if _, err := os.Stat(filepath.Join(r.RunsDir(), "..", "outside.json")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside the runs folder (stat: %v)", err)
	}
}
