package mergepipeline

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/changerecord"
	"github.com/dmz006/datawatch/internal/config"
)

// Source for every test here: docs/howto/merge-pipeline.md, the add-changelog-heading step.

func automatonWithRecord(t *testing.T, rec *changerecord.ChangeRecord) (m *autonomous.Manager, data, id string) {
	t.Helper()
	data = t.TempDir()
	m, err := autonomous.NewManager(data, autonomous.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	prd, err := m.CreatePRD("add the feature", t.TempDir(), "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec != nil {
		rec.AutomatonID = prd.ID
		if err := changerecord.Save(data, prd.ID, rec); err != nil {
			t.Fatal(err)
		}
	}
	return m, data, prd.ID
}

func storedRecord() *changerecord.ChangeRecord {
	return &changerecord.ChangeRecord{
		Title: "title of the record", Summary: "The stored summary.", Highlights: []string{"the stored highlight"},
	}
}

func releaseEntryFor(t *testing.T, rec autonomous.MergeRunRecorder, id string, prepare func(dir string)) (changelog, note string) {
	t.Helper()
	dir := t.TempDir()
	putFile(t, dir, "CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n\n## v1.2.3 — older\n")
	if prepare != nil {
		prepare(dir)
	}
	s := &runState{r: &Runner{Dir: dir, Recorder: rec}, req: RunRequest{Title: "Add the feature", AutomatonID: id}}
	note, err := s.insertReleaseEntry("1.2.4")
	if err != nil {
		t.Fatal(err)
	}
	return getFile(t, dir, "CHANGELOG.md"), note
}

const (
	entryFromRecord   = "# Changelog\n\n## [Unreleased]\n\n## v1.2.4 — Add the feature\n\nThe stored summary.\n\n- the stored highlight\n\n## v1.2.3 — older\n"
	entryWithoutDraft = "# Changelog\n\n## [Unreleased]\n\n## v1.2.4 — Add the feature\n\n\n## v1.2.3 — older\n"
)

func TestReleaseRunTakesTheChangelogEntryFromTheChangeRecord(t *testing.T) {
	m, _, id := automatonWithRecord(t, storedRecord())
	dir := newMergeRepo(t)
	r := &Runner{Resolver: resolverWithRecord(t, definitionWithoutReleaseValidator()), VersionFiles: testVersionFiles,
		Dir: dir, Project: "p", Ship: &fakeShip{}, Recorder: autonomous.NewAPI(m)}
	res, err := r.Run(context.Background(), RunRequest{Title: "Add the feature", Branches: []string{"feature"}, AutomatonID: id})
	if err != nil || res.Run.Result != autonomous.MergeRunOK {
		t.Fatalf("run: %v, result %q", err, res.Run.Result)
	}
	if got := runGit(t, dir, "show", "main:CHANGELOG.md") + "\n"; got != entryFromRecord {
		t.Errorf("released changelog:\n%s\nwant:\n%s", got, entryFromRecord)
	}
}

func TestReleaseEntryIsRenderedFromTheRecordWhenThereIsNoDraftFile(t *testing.T) {
	for name, prepare := range map[string]func(string){
		"no drafts folder":    nil,
		"empty drafts folder": func(dir string) { putFile(t, dir, "docs/plans/drafts/other.md", "x\n") },
	} {
		t.Run(name, func(t *testing.T) {
			m, _, id := automatonWithRecord(t, storedRecord())
			got, note := releaseEntryFor(t, m, id, prepare)
			if got != entryFromRecord || !strings.HasSuffix(note, "with the Automaton's drafted entry") {
				t.Errorf("note %q, changelog:\n%s", note, got)
			}
		})
	}
}

func TestDraftFileThatIsThereIsNotReplacedByTheRecord(t *testing.T) {
	const rel = "docs/plans/drafts/"
	for name, tc := range map[string]struct {
		prepare func(dir, path string)
		want    string
	}{
		"usable": {
			func(dir, path string) { putFile(t, dir, path, "## v0.0.0 — draft heading\n\n- the drafted line\n") },
			"# Changelog\n\n## [Unreleased]\n\n## v1.2.4 — Add the feature\n\n- the drafted line\n\n## v1.2.3 — older\n",
		},
		"empty":          {func(dir, path string) { putFile(t, dir, path, "") }, entryWithoutDraft},
		"second heading": {func(dir, path string) { putFile(t, dir, path, "text\n## v9.9.9 — more\n") }, entryWithoutDraft},
		"over the limit": {func(dir, path string) { putFile(t, dir, path, strings.Repeat("a", maxChangelogDraftBytes+1)) }, entryWithoutDraft},
		"cannot be read": {func(dir, path string) {
			if err := os.MkdirAll(filepath.Join(dir, path), 0o755); err != nil {
				t.Fatal(err)
			}
		}, entryWithoutDraft},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, id := automatonWithRecord(t, storedRecord())
			got, _ := releaseEntryFor(t, m, id, func(dir string) { tc.prepare(dir, rel+id+"-changelog.md") })
			if got != tc.want {
				t.Errorf("changelog:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestRenderedReleaseEntryKeepsTheDraftRules(t *testing.T) {
	for name, summary := range map[string]string{
		"second heading": "text\n## v9.9.9 — more",
		"over the limit": strings.Repeat("a", maxChangelogDraftBytes),
	} {
		t.Run(name, func(t *testing.T) {
			rec := storedRecord()
			rec.Summary = summary
			m, _, id := automatonWithRecord(t, rec)
			if got, note := releaseEntryFor(t, m, id, nil); got != entryWithoutDraft || !strings.Contains(note, "no changelog draft was found") {
				t.Errorf("note %q, changelog of %d bytes", note, len(got))
			}
		})
	}
}

func TestReleaseEntryStaysEmptyWithoutAStoredRecord(t *testing.T) {
	m, _, id := automatonWithRecord(t, nil)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	got, note := releaseEntryFor(t, m, id, nil)
	if got != entryWithoutDraft || !strings.Contains(note, "no changelog draft was found") {
		t.Errorf("note %q, changelog:\n%s", note, got)
	}
	if strings.Contains(logged.String(), "changelog entry") {
		t.Errorf("an Automaton with no record was logged as a failure: %s", logged.String())
	}
}

func TestReleaseEntryStaysEmptyAndLogsWhenTheRecordCannotBeRead(t *testing.T) {
	m, data, id := automatonWithRecord(t, storedRecord())
	if err := os.WriteFile(filepath.Join(data, "change-records", id+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	if got, _ := releaseEntryFor(t, m, id, nil); got != entryWithoutDraft {
		t.Errorf("changelog:\n%s", got)
	}
	if !strings.Contains(logged.String(), "changelog entry of Automaton "+id+": the change record could not be read") {
		t.Errorf("log: %q", logged.String())
	}
}

// Stand-in for a renderer that fails, which the built-in template cannot be made to do; no later real run.
type failingPreview struct{ *autonomous.Manager }

func (failingPreview) PreviewGeneratedArtefact(string, string) (*autonomous.GeneratedArtefactPreview, error) {
	return nil, errors.New("render fault")
}

func TestReleaseEntryStaysEmptyAndLogsWhenTheRecordCannotBeRendered(t *testing.T) {
	m, _, id := automatonWithRecord(t, storedRecord())
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	if got, _ := releaseEntryFor(t, failingPreview{m}, id, nil); got != entryWithoutDraft {
		t.Errorf("changelog:\n%s", got)
	}
	if !strings.Contains(logged.String(), "changelog entry of Automaton "+id+": render fault") {
		t.Errorf("log: %q", logged.String())
	}
}

func TestReleaseEntryStaysEmptyWhenTheChangelogDraftIsSwitchedOff(t *testing.T) {
	m, _, id := automatonWithRecord(t, storedRecord())
	m.SetGeneratedArtefacts(func() config.EffectiveGeneratedArtefactsSettings {
		return config.EffectiveGeneratedArtefactsSettings{ChangeRecord: true}
	})
	if got, _ := releaseEntryFor(t, m, id, nil); got != entryWithoutDraft {
		t.Errorf("changelog:\n%s", got)
	}
}

func TestReleaseEntryStaysEmptyWithARecorderThatHoldsNoRecords(t *testing.T) {
	if got, _ := releaseEntryFor(t, &memRecorder{}, "a1", nil); got != entryWithoutDraft {
		t.Errorf("changelog:\n%s", got)
	}
}
