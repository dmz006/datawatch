package main

import (
	"path/filepath"
	"strings"
)

// isVerifierOutputFile reports whether rel is the verdict file a checker
// writes into the project folder (.verify-output-<hash>.json). It is datawatch's
// own scratch file, not work the task produced.
func isVerifierOutputFile(rel string) bool {
	base := filepath.Base(rel)
	return strings.HasPrefix(base, ".verify-output-") && strings.HasSuffix(base, ".json")
}

// verifierNewUntrackedFiles returns the untracked files the verifier should
// list as "New files created": the files git reports as untracked now that
// were not untracked before the task started, without datawatch's own checker
// verdict files.
func verifierNewUntrackedFiles(listed, preTask []string) []string {
	preUntracked := make(map[string]struct{}, len(preTask))
	for _, f := range preTask {
		preUntracked[f] = struct{}{}
	}
	var out []string
	for _, f := range listed {
		if f == "" || isVerifierOutputFile(f) {
			continue
		}
		if _, existed := preUntracked[f]; existed {
			continue
		}
		out = append(out, f)
	}
	return out
}
