package genartifacts

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/changerecord"
)

func renderDefault(t *testing.T, k Kind, rec *changerecord.ChangeRecord) string {
	t.Helper()
	got, warns, err := Render(k, rec, Options{Root: t.TempDir()})
	if err != nil || len(warns) != 0 {
		t.Fatalf("%s: err=%v warns=%v", k, err, warns)
	}
	return got
}

func recordWithBase() *changerecord.ChangeRecord {
	rec := fullRecord()
	rec.Title = "Add foo"
	rec.Summary = "Adds foo."
	rec.BaseRef = "0123456789abcdef"
	return rec
}

// Source: docs/howto/generated-artefacts.md, "Mobile app parity draft": the shipped draft names no product, release, app or branch.
func TestParityDraftDefaultNamesNoProductReleaseAppOrBranch(t *testing.T) {
	want := "# [sync] Add foo\n" +
		"\n## What changed\n\nAdds foo.\n\nBase: merge base (012345678)\n" +
		"\n## Settings added\n\n- `foo.bar`\n" +
		"\n## REST contract from routes added\n\n- `/api/foo`\n" +
		"\n## New locale keys with English values\n\n| Key | English |\n|---|---|\n| `foo.title` | Foo \\| title |\n" +
		"\n## Screens\n\n- `internal/server/web/app.js`\n"
	if got := renderDefault(t, ParityDraft, recordWithBase()); got != want {
		t.Errorf("parity draft:\n%s\nwant:\n%s", got, want)
	}
}

// Source: docs/howto/generated-artefacts.md, "Changelog entry draft": the base line reads `Base: merge base (<short sha>)` and names no branch.
func TestChangelogDraftBaseLineNamesNoBranch(t *testing.T) {
	got := renderDefault(t, ChangelogDraft, recordWithBase())
	want := "## vX.Y.Z — Add foo\n\nAdds foo.\n\nBase: merge base (012345678)\n\n- "
	if !strings.HasPrefix(got, want) {
		t.Errorf("changelog draft:\n%s\nwant prefix:\n%s", got, want)
	}
}

// Source: docs/howto/generated-artefacts.md, "Testing-tracker rows": the rows are preceded by the same `Base: merge base (<short sha>)` line.
func TestTrackerRowsBaseLineNamesNoBranch(t *testing.T) {
	got := renderDefault(t, TrackerRows, recordWithBase())
	if want := "Base: merge base (012345678)\n| "; !strings.HasPrefix(got, want) {
		t.Errorf("tracker rows:\n%s\nwant prefix:\n%s", got, want)
	}
}

// Source: docs/howto/generated-artefacts.md, "Registry row draft": the shipped row names no branch.
func TestRegistryRowDefaultNamesNoBranch(t *testing.T) {
	want := "| NNN | Add foo | draft, version taken at merge (next patch) | - |\n"
	if got := renderDefault(t, RegistryRow, recordWithBase()); got != want {
		t.Errorf("registry row:\n%q\nwant:\n%q", got, want)
	}
}

// Source: docs/howto/generated-artefacts.md, "Mobile app parity draft": the sections include Settings added.
func TestParityDescriptionNamesTheShippedSections(t *testing.T) {
	want := "Markdown parity issue draft: What changed, Settings added, REST contract, New locale keys, Screens."
	if got := Describe(ParityDraft); got != want {
		t.Errorf("Describe(ParityDraft) = %q, want %q", got, want)
	}
}
