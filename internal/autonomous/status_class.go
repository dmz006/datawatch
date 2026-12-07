package autonomous

type StatusClass string

const (
	StatusClassOpen  StatusClass = "open"
	StatusClassBuilt StatusClass = "built" // built and waiting to land
	StatusClassEnded StatusClass = "ended"
)

// Failed is open because it has a way out, as the status table words it.
var prdStatusClasses = map[PRDStatus]StatusClass{
	PRDDraft:              StatusClassOpen,
	PRDPlanning:           StatusClassOpen,
	PRDNeedsReview:        StatusClassOpen,
	PRDApproved:           StatusClassOpen,
	PRDRevisionsAsked:     StatusClassOpen,
	PRDActive:             StatusClassOpen,
	PRDRunning:            StatusClassOpen,
	PRDPaused:             StatusClassOpen,
	PRDHeld:               StatusClassOpen,
	PRDBlocked:            StatusClassOpen,
	PRDFailed:             StatusClassOpen,
	PRDBuiltAwaitingProof: StatusClassBuilt,
	PRDCompleted:          StatusClassEnded,
	PRDRejected:           StatusClassEnded,
	PRDCancelled:          StatusClassEnded,
	PRDArchived:           StatusClassEnded,
}

// ClassOfPRDStatus answers open for an unknown value, so it is never taken as done.
func ClassOfPRDStatus(s PRDStatus) StatusClass {
	if c, ok := prdStatusClasses[NormalizePRDStatus(s)]; ok {
		return c
	}
	return StatusClassOpen
}
