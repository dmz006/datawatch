package statusmodel

import (
	"slices"
	"strings"
)

// ResolveAutomation takes the member blocks as f.Parts. A stored completed that
// the members do not bear out reads cannot tell, never completed.
func ResolveAutomation(f Facts) Detail {
	var d Detail
	if f.Status == "completed" && !slices.Contains(f.Causes, fact(FactUnreadable)) && !allEnded(f.Parts) {
		d = unknown(LevelAutomation, f, "the Automation is stored as completed but its members have not all finished")
	} else {
		d = resolve(LevelAutomation, f.Status, f.Causes, f)
	}
	d.ParentLine = parentLine(d, f.Parts)
	return d
}

func ResolveMember(f Facts) Detail { return resolve(LevelMember, f.Status, f.Causes, f) }

// ResolvePlan takes the blocks of the linked work as f.Parts and lets them decide
// the status. A hold or a drop is the operator's own word, so it stays.
func ResolvePlan(f Facts) Detail {
	status := f.Status
	if len(f.Parts) > 0 && status != "deferred" && status != "cancelled" {
		if slices.ContainsFunc(f.Parts, func(p Detail) bool { return p.Code == codeCannotTell }) {
			return unknown(LevelPlan, f, "linked work cannot be told")
		}
		status = planStatusFromLinked(f.Parts, status)
	}
	d := resolve(LevelPlan, status, f.Causes, f)
	d.ParentLine = parentLine(d, f.Parts)
	return d
}

// ResolveSession drops every cause but unreadable: a session ending says
// nothing about whether its work is done.
func ResolveSession(f Facts) Detail {
	var causes []Cause
	if slices.Contains(f.Causes, fact(FactUnreadable)) {
		causes = []Cause{fact(FactUnreadable)}
	}
	return resolve(LevelSession, f.Status, causes, f)
}

func allEnded(parts []Detail) bool {
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(p Detail) bool { return p.Kind != KindEnded })
}

// planStatusFromLinked follows planrecords.DerivePlanStatus: held or waiting
// work leaves the plan open, and blocked work wins over running work.
func planStatusFromLinked(linked []Detail, stored string) string {
	var blocked, doing, completed int
	for _, p := range linked {
		switch {
		case strings.HasPrefix(p.Code, "blocked") || p.Code == "failed":
			blocked++
		case p.Kind == KindDoing:
			doing++
		case p.Kind == KindEnded && strings.HasPrefix(p.Code, "completed"):
			completed++
		}
	}
	switch {
	case blocked > 0:
		return "blocked"
	case doing > 0:
		return "in_progress"
	case completed == len(linked) && stored == "shipped":
		return "shipped"
	case completed == len(linked):
		return "done"
	}
	return "open"
}
