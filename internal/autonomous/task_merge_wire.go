// Production wiring for the task merge: the model that resolves a
// non-additive conflict goes through the planning model the Manager already
// has (its DecomposeFn), and the verification that gates the answer is the
// task's own verification script run in the merged tree.
package autonomous

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/runner"
	"github.com/dmz006/datawatch/internal/workarea"
)

// mergeVerifyTimeout bounds the verification script run on a merged tree.
const mergeVerifyTimeout = 10 * time.Minute

// A variable so a test can see what the check asks to have run.
var mergeCheckRunner runner.Runner = runner.Local{}

// installDefaultMergeResolver wires the planning-model resolver and the
// script verification when the Manager has a planning model. An explicit
// SetMergeResolver afterwards replaces them.
func (m *Manager) installDefaultMergeResolver() {
	if m.decompose == nil {
		return
	}
	m.SetMergeResolver(m.planningModelMergeResolve, scriptMergeVerify)
}

// planningModelMergeResolve asks the planning model for the resolved content
// of every conflicted file. The answer is a JSON object path -> content.
func (m *Manager) planningModelMergeResolve(_ context.Context, req MergeResolveRequest) (map[string]string, error) {
	var b strings.Builder
	b.WriteString("Resolve the git merge conflicts below. Merge the intent of BOTH sides; drop nothing.\n")
	b.WriteString("Answer with ONLY a raw JSON object mapping each file path to its full resolved content, with no conflict markers, no markdown fences and no prose.\n\n")
	for _, f := range req.Files {
		fmt.Fprintf(&b, "=== FILE %s ===\n--- BASE ---\n%s\n--- PRD BRANCH ---\n%s\n--- TASK BRANCH ---\n%s\n\n", f.Path, f.Base, f.Ours, f.Theirs)
	}
	resp, err := m.decompose(DecomposeRequest{Spec: b.String(), Model: req.Model, ProjectDir: req.Dir, PRDID: req.PRD.ID})
	if err != nil {
		return nil, err
	}
	return parseMergeAnswer(resp)
}

// parseMergeAnswer extracts the path -> content object from a model reply.
func parseMergeAnswer(resp string) (map[string]string, error) {
	s := strings.TrimSpace(resp)
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("model answer has no JSON object")
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(s[start:end+1]), &out); err != nil {
		return nil, fmt.Errorf("model answer is not a path->content object: %w", err)
	}
	return out, nil
}

// scriptMergeVerify runs the task's verification script in the merged tree.
// With no script there is nothing to prove the model's resolution, so it is
// refused and the task is held for the operator.
func scriptMergeVerify(ctx context.Context, prd *PRD, t *Task, dir string) error {
	script := strings.TrimSpace(t.VerificationScript)
	if script == "" {
		return fmt.Errorf("task has no verification script to check the resolution")
	}
	if filepath.IsAbs(script) || strings.Contains(script, "..") {
		return fmt.Errorf("verification script path %q is outside the worktree", script)
	}
	ctx, cancel := context.WithTimeout(ctx, mergeVerifyTimeout)
	defer cancel()
	res, err := mergeCheckRunner.Run(ctx, runner.Command{
		In:   workarea.Place{Machine: workarea.MachineLocal, Path: dir},
		Argv: []string{"sh", filepath.Join(dir, script)},
		Kind: runner.KindCheck,
	})
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(res.Output))
	}
	return nil
}
