package autonomous

import (
	"strings"
	"testing"
)

// docs/howto/automation-chains.md section 10: only a draft entry qualifies; the refusal of any other must not claim it started.
func TestReturnToDraftRefusalDoesNotClaimAStartThatNeverHappened(t *testing.T) {
	for name, a := range map[string]*Automation{
		"cursor":         {ID: "a1", CurrentMemberID: "m0"},
		"active cursors": {ID: "a1", ActiveCursors: []string{"m0"}},
	} {
		err := checkReturnable(a)
		if err == nil || strings.Contains(err.Error(), "so it was started") || !strings.Contains(err.Error(), "not waiting on a draft member") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
