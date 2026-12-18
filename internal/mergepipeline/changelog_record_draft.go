package mergepipeline

import (
	"errors"
	"log"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/changerecord"
	"github.com/dmz006/datawatch/internal/genartifacts"
)

type changeRecordDrafts interface {
	GeneratedChangeRecord(id string) (*changerecord.ChangeRecord, error)
	PreviewGeneratedArtefact(id, kind string) (*autonomous.GeneratedArtefactPreview, error)
}

// The daemon hands its API over as the Recorder, so losing a method here must stop the build.
var (
	_ changeRecordDrafts = (*autonomous.API)(nil)
	_ changeRecordDrafts = (*autonomous.Manager)(nil)
)

func (s *runState) recordedChangelogDraft(id string) []byte {
	src, ok := s.r.Recorder.(changeRecordDrafts)
	if !ok {
		return nil
	}
	// Checked first: the preview renders an empty record for an Automaton that has none.
	if _, err := src.GeneratedChangeRecord(id); err != nil {
		if !errors.Is(err, autonomous.ErrGeneratedNoChangeData) {
			log.Printf("[merge-pipeline] changelog entry of Automaton %s: the change record could not be read: %v", id, err)
		}
		return nil
	}
	preview, err := src.PreviewGeneratedArtefact(id, string(genartifacts.ChangelogDraft))
	if err != nil {
		log.Printf("[merge-pipeline] changelog entry of Automaton %s: %v", id, err)
		return nil
	}
	if !preview.Enabled {
		return nil
	}
	return []byte(preview.Content)
}
