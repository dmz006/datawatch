package gitguard

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Tool and dependency caches are never source, even where a repository has committed files in them.
var cacheDirs = []string{".cache", ".ollama", ".gradle", ".android", "node_modules"}

type trackedFolders struct {
	root    string
	timeout time.Duration
	ctx     context.Context
	cancel  context.CancelFunc
	known   map[string]bool
}

func (t *trackedFolders) close() {
	if t.cancel != nil {
		t.cancel()
	}
}

// Every listed folder on the way must hold tracked files, or output in build/dist/ would ride in on build/.
func (t *trackedFolders) allow(listed []string, full string) bool {
	rel, err := filepath.Rel(t.root, full)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts[:len(parts)-1] {
		if !slices.Contains(listed, part) {
			continue
		}
		if slices.Contains(cacheDirs, part) || !t.tracksFileIn(strings.Join(parts[:i+1], "/")) {
			return false
		}
	}
	return true
}

func (t *trackedFolders) tracksFileIn(folder string) bool {
	if tracked, asked := t.known[folder]; asked {
		return tracked
	}
	if t.ctx == nil {
		t.ctx, t.cancel = context.Background(), func() {}
		if t.timeout > 0 {
			t.ctx, t.cancel = context.WithTimeout(t.ctx, t.timeout)
		}
	}
	// The trailing slash keeps a tracked file named like the folder from counting.
	cmd := exec.CommandContext(t.ctx, "git", "-c", "core.fsmonitor=false", "--literal-pathspecs", "-C", t.root, "ls-files", "-z", "--", folder+"/") // #nosec G204 -- fixed arguments; folder follows "--" as a literal pathspec
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	tracked := err == nil && len(out) > 0
	if t.known == nil {
		t.known = map[string]bool{}
	}
	t.known[folder] = tracked
	return tracked
}
