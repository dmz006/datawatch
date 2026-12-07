package projprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/dmz006/datawatch/internal/planrecords"
)

// FileHash is the hash an evidence entry records for a file. It reads through root so a
// link cannot lead the reader out of the project.
func FileHash(root *os.Root, file string) (string, error) {
	info, err := root.Stat(file)
	if err != nil {
		return "", err
	}
	// Opening a pipe would wait for a writer.
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("project profile: %s is not a regular file", file)
	}
	f, err := root.Open(file)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// CheckDrift compares the files an approved profile was read from with the project folder dir.
// A difference raises a finding and marks the profile changed; the approved values stay.
func (s *Store) CheckDrift(project, dir, actor string) (Record, error) {
	cur, err := s.Get(project)
	if err != nil || cur.State != StateApproved || cur.Approved == nil {
		return cur, err
	}
	// A folder that cannot be opened says nothing about its files, so it is not a change.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return cur, fmt.Errorf("project profile: the folder of %s cannot be opened: %w", project, err)
	}
	defer func() { _ = root.Close() }()
	changed := changedEvidence(root, cur.Approved.Content.Provenance)
	if len(changed) == 0 {
		return cur, nil
	}
	// The finding is written first: if that fails the profile stays approved and is checked again.
	_, err = s.records.Create(planrecords.Record{
		Kind: planrecords.KindFinding, Project: project, Actor: actor,
		Title: fmt.Sprintf("Project files changed since profile version %d was approved at %s", cur.Approved.Version, cur.Approved.At),
		Body: "These files changed, were removed or can no longer be read. The approved profile values still apply.\n\n" +
			strings.Join(changed, "\n"),
	})
	var raised *planrecords.ErrTitleConflict
	if err != nil && !errors.As(err, &raised) {
		return cur, fmt.Errorf("project profile: the finding for %s was not written: %w", project, err)
	}
	return s.MarkChanged(project, actor)
}

func changedEvidence(root *os.Root, all map[string]Provenance) []string {
	var out []string
	for field, pv := range all {
		for _, e := range pv.Evidence {
			if now, err := FileHash(root, e.File); err != nil || now != e.FileHash {
				out = append(out, "- "+field+": "+e.File)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
