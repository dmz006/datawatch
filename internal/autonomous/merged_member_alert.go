// Merged-member alert: the comm-channel alert the coordinator raises when it
// advances an Automaton's chain over a cancelled member whose branch is already
// merged. The unmerged and the manual-policy paths block the Automaton and
// raise the blocked alert instead, so they raise nothing here.
package autonomous

import "github.com/dmz006/datawatch/internal/alerts"

// mergedMemberAlert is what the alert names: the member, its branch, the
// default branch it was proved merged into and the proving commit.
type mergedMemberAlert struct {
	member, branch, base, commit string
}

// afterMergedMember raises the info alert for a chain advanced on a merged
// member. A nil n (any other step) raises nothing.
func (c *Coordinator) afterMergedMember(a *Automation, n *mergedMemberAlert) {
	if n == nil {
		return
	}
	name := a.Name
	if name == "" {
		name = a.ID
	}
	c.alert(alerts.CodeAutomatonAdvancedOnMergedMember.Notice(alerts.LevelInfo, name, n.member, n.branch, n.base, n.commit, a.ID))
}
