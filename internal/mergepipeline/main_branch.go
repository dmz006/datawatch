package mergepipeline

import (
	"bytes"
	"context"
	"os/exec"
	"strings"

	"github.com/dmz006/datawatch/internal/proclimit"
)

// A run requires the checked-out branch to equal the branch returned here, so the checked-out branch alone never decides it.
func MainBranchFor(ctx context.Context, dir, recorded string) string {
	if recorded != "" {
		return recorded
	}
	const prefix = "refs/remotes/origin/"
	cmd := exec.CommandContext(ctx, "git", "symbolic-ref", "-q", prefix+"HEAD") // #nosec G204 -- fixed binary and arguments
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	err := proclimit.Run(ctx, cmd)
	if name, ok := strings.CutPrefix(strings.TrimSpace(out.String()), prefix); err == nil && ok && name != "" {
		return name
	}
	return DefaultMainBranch
}
