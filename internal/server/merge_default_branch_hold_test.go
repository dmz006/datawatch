//go:build unix

package server

import (
	"context"
	"strings"
	"testing"
)

// Source: the writer card's rule that a branch which cannot be read is reported, as the local main was before this change.
func TestMergeDefaultBranchMissingLocalMainIsReportedNotSkipped(t *testing.T) {
	repo := newPostShipRepo(t)
	commit := strings.TrimSpace(postShipGit(t, repo, "rev-parse", "HEAD"))
	postShipGit(t, repo, "checkout", "-q", "--detach")
	postShipGit(t, repo, "update-ref", "-d", "refs/heads/main")
	if got := mainHoldsMore(context.Background(), repo, "main", commit); !strings.Contains(got, "main cannot be read") {
		t.Errorf("no local main: %q, want the cannot-be-read reason", got)
	}
}
