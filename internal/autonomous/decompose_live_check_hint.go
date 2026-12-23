package autonomous

import "strings"

const liveCheckHint = "Start any sandbox daemon detached with its output redirected to a file, so the check cannot hang on an open pipe; stop the daemon when the check ends."

func applyLiveCheckHint(t *Task) {
	if !isLiveCheckTask(t) || strings.Contains(t.Spec, liveCheckHint) {
		return
	}
	if t.Spec == "" {
		t.Spec = liveCheckHint
		return
	}
	t.Spec = strings.TrimRight(t.Spec, "\n") + "\n\n" + liveCheckHint
}

func isLiveCheckTask(t *Task) bool {
	if NormalizeCeilingKind(t.Kind) == "smoke" {
		return true
	}
	title := strings.ToLower(t.Title)
	for _, w := range ceilingTitleKeywords["live_check"] {
		if strings.Contains(title, w) {
			return true
		}
	}
	return false
}
