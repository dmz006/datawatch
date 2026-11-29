package autonomous

// Title kinds recorded in PRD.TitleKind.
const (
	// TitleKindTyped marks a title a person typed: at creation, or by
	// editing it afterwards. Planning never replaces it.
	TitleKindTyped = "typed"
	// TitleKindPlanned marks a title that planning named. Re-planning may
	// replace it.
	TitleKindPlanned = "planned"
)

// applyPlannedTitle sets the planner's title on prd unless a person typed the
// title. Caller holds the store lock. A blank planner title changes nothing.
func applyPlannedTitle(prd *PRD, title string) {
	if title == "" || prd.TitleKind == TitleKindTyped {
		return
	}
	prd.Title = title
	prd.TitleKind = TitleKindPlanned
}
