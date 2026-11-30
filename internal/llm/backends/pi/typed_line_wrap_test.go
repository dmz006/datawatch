package pi

import (
	"strings"
	"testing"
)

// The interactive pi launch line is typed into the pane and echoed back by the
// shell. A terminal wraps that echo at its column width, and the one-shot
// finish check reads any row that starts with DATAWATCH_COMPLETE: or
// DATAWATCH_PI_FAILED: as the worker's result. So the typed text must never
// hold either marker in one piece, whatever the wrap width or the project path
// length. The wrap only inserts row breaks, so a marker that is absent from
// the typed text can never appear in a row.
func TestInteractiveTypedLine_WrapNeverReadsAsCompletionOrFailure(t *testing.T) {
	markers := []string{"DATAWATCH_COMPLETE", "DATAWATCH_PI_FAILED"}
	rowStarts := []string{"DATAWATCH_COMPLETE:", "DATAWATCH_PI_FAILED:"}
	for pathLen := 0; pathLen <= 139; pathLen++ {
		projectDir := strings.Repeat("p", pathLen)
		cmd, err := buildInteractiveCmd("pi", "prov/model-a", "", "do the thing", projectDir, "cs-abc")
		if err != nil {
			t.Fatalf("buildInteractiveCmd (path length %d): %v", pathLen, err)
		}
		typed := "$ " + cmd
		for _, m := range markers {
			if strings.Contains(typed, m) {
				t.Fatalf("typed launch line (path length %d) holds the literal %s: %s", pathLen, m, typed)
			}
		}
		for width := 40; width <= 200; width++ {
			var rows []string
			for start := 0; start < len(typed); start += width {
				end := min(start+width, len(typed))
				rows = append(rows, typed[start:end])
			}
			if strings.Join(rows, "") != typed {
				t.Fatalf("wrap at width %d lost text for path length %d", width, pathLen)
			}
			for _, row := range rows {
				trimmed := strings.TrimSpace(row)
				for _, s := range rowStarts {
					if strings.HasPrefix(trimmed, s) {
						t.Fatalf("wrap at width %d, path length %d: a row reads as %q: %q", width, pathLen, s, row)
					}
				}
			}
		}
	}
}
