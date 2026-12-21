// protected_paths_baseline.go: protected files with uncommitted work are recorded
// before a task's first worker, so that a further change still counts as its.
package autonomous

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/platformcontext"
)

// ProtectedBaseline is the record; empty Files means nothing protected was
// edited when it was taken.
type ProtectedBaseline struct {
	Files map[string]ProtectedFileMark `json:"files,omitempty"`
	Held  bool                         `json:"held,omitempty"`
}

// ProtectedFileMark is one recorded path.
type ProtectedFileMark struct {
	// Content is "sha256:<hex>", "link:<target>" or "absent".
	Content string `json:"content"`
	// Staged is the path's git index entry, empty when it has none.
	Staged string `json:"staged,omitempty"`
	// Untracked paths are relative to the task directory, others to the
	// repository root.
	Untracked bool `json:"untracked,omitempty"`
}

// dropProtectedBaseline is the reset rule: a task that is or was held keeps its
// record, any other takes a new one at its next attempt.
func dropProtectedBaseline(t *Task) {
	if t.ProtectedBaseline == nil {
		return
	}
	if t.ProtectedPathHold != nil {
		t.ProtectedBaseline.Held = true
	}
	if !t.ProtectedBaseline.Held {
		t.ProtectedBaseline = nil
	}
}

func holdBaseline(t *Task) {
	if t.ProtectedBaseline != nil {
		t.ProtectedBaseline.Held = true
	}
}

func endHeldBaseline(t *Task) {
	if t.ProtectedBaseline != nil && t.ProtectedBaseline.Held {
		t.ProtectedBaseline = nil
	}
}

const protectedMarkAbsent = "absent"

var errNotAFile = errors.New("not a file or a symbolic link")

// protectedFiles reads protected files the same way at capture and at compare.
type protectedFiles struct {
	run        driftGitRunner
	dir, top   string
	rulesFiles map[string]bool
	written    []string
}

func (m *Manager) protectedFiles(ctx context.Context, dir, rulesFile string) protectedFiles {
	f := protectedFiles{
		run: m.baseCommitRunner(), dir: dir, top: dir,
		rulesFiles: checkpointCandidates(rulesFile), written: m.daemonRulesText(dir),
	}
	// git diff names paths from the repository root, which dir may be below.
	if out, err := f.run(ctx, dir, "rev-parse", "--show-toplevel"); err == nil {
		if top := strings.TrimSpace(out); filepath.IsAbs(top) {
			f.top = top
		}
	}
	return f
}

// mark reads rel.
func (f protectedFiles) mark(ctx context.Context, rel string, untracked bool) (ProtectedFileMark, error) {
	root := f.top
	if untracked {
		root = f.dir
	}
	out := ProtectedFileMark{Untracked: untracked}
	var err error
	if out.Content, err = f.content(root, rel); err != nil {
		return out, err
	}
	entry, err := f.run(ctx, root, "ls-files", "--stage", "--", ":(literal)"+rel)
	out.Staged = strings.TrimSpace(entry)
	return out, err
}

func (f protectedFiles) content(root, rel string) (string, error) {
	full := root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		full = filepath.Join(full, part)
		info, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return protectedMarkAbsent, nil
		}
		if err != nil {
			return "", err
		}
		last := i == len(parts)-1
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(full)
			if err != nil {
				return "", err
			}
			// A link on the way is recorded with its position, never followed.
			return "link:" + strings.Join(parts[:i+1], "/") + " -> " + target, nil
		}
		if last && !info.Mode().IsRegular() {
			return "", errNotAFile
		}
	}
	body, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	if !f.rulesFiles[rel] {
		return contentHash(string(body)), nil
	}
	return contentHash(platformcontext.ComparableDaemonText(string(body), f.written)), nil
}

func contentHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// captureProtectedBaseline returns nil when no record is to be taken: the task
// has one or has started, the check is off, or there is no readable commit.
func (m *Manager) captureProtectedBaseline(ctx context.Context, prd *PRD, t *Task) *ProtectedBaseline {
	var taken bool
	m.store.WithLock(func() { taken = t.ProtectedBaseline != nil || t.BaseSHA != "" })
	if taken || m.Config().Automation.EffectiveProtectedPathsAction() == config.ProtectedPathsActionOff {
		return nil
	}
	dir := m.resolveTaskProjectDir(prd, t)
	if dir == "" {
		return nil
	}
	if _, err := m.baseCommitRunner()(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		return nil
	}
	rulesFile, _ := m.rulesAndContextFiles(dir)
	patterns := m.Config().Automation.EffectiveProtectedPaths(rulesFile)
	record, err := m.protectedFiles(ctx, dir, rulesFile).record(ctx, patterns)
	if err != nil {
		if ctx.Err() == nil {
			m.recordProtectedPathsCheckSkipped(prd, t,
				"the protected files with uncommitted work could not be recorded: "+protectedPathsCause(err))
		}
		return nil
	}
	return record
}

func (f protectedFiles) record(ctx context.Context, patterns []string) (*ProtectedBaseline, error) {
	record := &ProtectedBaseline{Files: map[string]ProtectedFileMark{}}
	// The tracked listings come first: a path git no longer tracks but still
	// lists as changed is read from the repository root.
	for _, list := range []struct {
		untracked bool
		args      []string
	}{
		{false, []string{"diff", "--name-only", "--no-renames", "HEAD"}},
		{false, []string{"diff", "--name-only", "--no-renames", "--cached", "HEAD"}},
		{true, []string{"ls-files", "--others", "--exclude-standard"}},
	} {
		out, err := f.run(ctx, f.dir, list.args...)
		if err != nil {
			return nil, err
		}
		for _, p := range MatchProtectedPaths(gitPathLines(out), patterns) {
			rel := normalizeDriftPath(p)
			if _, seen := record.Files[rel]; rel == "" || seen {
				continue
			}
			mark, err := f.mark(ctx, rel, list.untracked)
			// What cannot be compared is left unrecorded, so it counts.
			if errors.Is(err, errNotAFile) {
				continue
			}
			if err != nil {
				return nil, err
			}
			record.Files[rel] = mark
		}
	}
	return record, nil
}

// earlierWork is what the gate knows of the work that was there before a task.
// The zero value, a task with no record, changes nothing.
type earlierWork struct {
	record *ProtectedBaseline
	// edited lists the recorded protected paths that no longer match.
	edited []string
	// theirs holds the recorded and pre-task paths, which the gate never
	// rewrites.
	theirs map[string]bool
}

func (m *Manager) earlierWork(ctx context.Context, dir, rulesFile string, patterns []string, t *Task) earlierWork {
	var w earlierWork
	var pre []string
	m.store.WithLock(func() {
		w.record = t.ProtectedBaseline
		pre = append(append(pre, t.PreTaskDirtyFiles...), t.PreTaskUntrackedFiles...)
	})
	if w.record == nil {
		return w
	}
	w.theirs = map[string]bool{}
	for _, p := range pre {
		w.theirs[normalizeDriftPath(p)] = true
	}
	files := m.protectedFiles(ctx, dir, rulesFile)
	for rel, was := range w.record.Files {
		w.theirs[rel] = true
		if len(MatchProtectedPaths([]string{rel}, patterns)) == 0 {
			continue
		}
		now, err := files.mark(ctx, rel, was.Untracked)
		// A path that cannot be read is not shown to be unchanged.
		if err != nil || now.Staged != was.Staged || now.Content != was.Content {
			w.edited = append(w.edited, rel)
		}
	}
	slices.Sort(w.edited)
	return w
}

// counts reports whether a pre-task path that no commit touched is still to be
// judged: a protected one that the record does not show as unchanged.
func (w earlierWork) counts(rel string, patterns []string) bool {
	if w.record == nil || len(MatchProtectedPaths([]string{rel}, patterns)) == 0 {
		return false
	}
	_, recorded := w.record.Files[rel]
	return !recorded || slices.Contains(w.edited, rel)
}

// split parts hits into the task's alone and those that hold earlier work.
func (w earlierWork) split(hits []string) (own, theirs []string) {
	for _, p := range hits {
		if w.theirs[normalizeDriftPath(p)] {
			theirs = append(theirs, p)
			continue
		}
		own = append(own, p)
	}
	return own, theirs
}

// recordedPaths returns the paths that held uncommitted work before the task.
func recordedPaths(record *ProtectedBaseline, paths []string) []string {
	if record == nil {
		return nil
	}
	var out []string
	for _, p := range paths {
		if _, ok := record.Files[normalizeDriftPath(p)]; ok {
			out = append(out, p)
		}
	}
	return out
}
