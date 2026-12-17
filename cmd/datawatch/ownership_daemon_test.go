//go:build !windows

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Source: docs/howto/automaton-worktree-cleanup.md, "What the ownership pass finds": things made before the ledger are counted, one finding per kind.
func TestDaemonWritesOwnershipFindingsAtStartup(t *testing.T) {
	v := startupVariant{
		tempFolders: []string{"datawatch-orphan"},
		extraYAML:   "autonomous:\n  enabled: true\nprojects:\n  alpha:\n    dir: /work/alpha\n",
	}
	d := startStartupDaemonAs(t, v, "")
	d.waitFor("a no-owner finding in the plan records", func() bool {
		found := false
		_ = filepath.WalkDir(filepath.Join(d.data, "plan-records", "finding"), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), "made before the ledger have no row") {
				found = true
			}
			return nil
		})
		return found
	})
}
