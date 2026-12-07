package server

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/git"
	"github.com/dmz006/datawatch/internal/mergepipeline"
)

type mergeFailureKind string

const (
	mergeFailureWork    mergeFailureKind = "work"
	mergeFailureProject mergeFailureKind = "project"
)

var mergeCheckExit = regexp.MustCompile(`^exit (\d+)\n`)

// classifyMergeRunFailure blames the work only on a refusal it recognises, because work blamed
// wrongly is sent back; every other failure is the project's or the run's.
func classifyMergeRunFailure(res mergepipeline.RunResult, err error) mergeFailureKind {
	if res.Pushed {
		return mergeFailureProject
	}
	if err != nil && (errors.Is(err, mergepipeline.ErrNoQuestionChannel) || mergeConflictUnsettled(err.Error())) {
		return mergeFailureWork
	}
	// The failed steps are read too: a held push after a failed check returns no error.
	merged := false
	for _, st := range res.Run.Steps {
		// A redo starts again on a new main that this work is not merged into yet.
		if st.Source == "redo" {
			merged = false
		}
		kind := mergepipeline.Kind(st.Kind)
		if st.Result == autonomous.MergeStepOK && kind == mergepipeline.KindShip && strings.HasPrefix(st.Detail, "merged: ") {
			merged = true
		}
		if st.Result != autonomous.MergeStepFailed {
			continue
		}
		if mergeVersionRefused(st.Detail) || mergePushRefused(st.Detail) || (merged && mergeCheckRefused(kind, st.Detail)) {
			return mergeFailureWork
		}
	}
	return mergeFailureProject
}

func mergeConflictUnsettled(msg string) bool {
	return strings.Contains(msg, "hit a conflict that was not settled") ||
		strings.Contains(msg, "this conflict would be put to the operator")
}

// The script also exits 1 when main itself is wrong, so only its words about the branch count.
func mergeVersionRefused(detail string) bool {
	return strings.HasPrefix(detail, "version check failed for ") &&
		(strings.Contains(detail, "REFUSED: branch ") || strings.Contains(detail, " at branch tip ("))
}

// A check that ran and said no exits below 126; above that the shell could not run it or it was killed.
func mergeCheckRefused(kind mergepipeline.Kind, detail string) bool {
	if kind != mergepipeline.KindTest && kind != mergepipeline.KindLint && kind != mergepipeline.KindCustom {
		return false
	}
	m := mergeCheckExit.FindStringSubmatch(detail)
	if m == nil || mergeCheckUnrunnable(detail) {
		return false
	}
	code, err := strconv.Atoi(m[1])
	return err == nil && code > 0 && code < 126
}

// mergePushRefused is the secret scan, or the project's outgoing check (authors, content), saying no.
func mergePushRefused(detail string) bool {
	if strings.Contains(detail, ": "+string(git.PushFailSecret)+": ") {
		return true
	}
	return strings.Contains(detail, ": "+string(git.PushFailCheck)+": outgoing check refused the push") &&
		strings.Contains(detail, "did not pass: exit status ") && !mergeCheckUnrunnable(detail)
}

// make reports its own exit code, so a missing tool shows only in its error line.
func mergeCheckUnrunnable(detail string) bool {
	return strings.Contains(detail, "] Error 126") || strings.Contains(detail, "] Error 127")
}
