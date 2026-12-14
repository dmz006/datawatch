package autonomous

import "time"

type screenStartCheck struct {
	sessionID string
	pane      func(sessionID string) (string, error)
	tracker   *StartTracker
}

// NewScreenStartCheck judges an adopted session's start from its screen. The screen is read only
// through the caller's reader and stays in the check, so the wait gets a verdict and never the text.
func NewScreenStartCheck(sessionID string, pane func(sessionID string) (string, error), limit time.Duration, launchedAt, lastLife time.Time) StartCheck {
	return &screenStartCheck{sessionID: sessionID, pane: pane, tracker: NewAdoptedStartTracker(limit, launchedAt, lastLife)}
}

func (c *screenStartCheck) Observe(now time.Time, state string) (SessionStartObservation, bool) {
	in := StartInput{Now: now, State: state}
	if state == sessionStateWaitingInput {
		pane, err := c.pane(c.sessionID)
		if err != nil || pane == "" {
			// No evidence either way this tick; the window keeps running.
			return SessionStartObservation{}, false
		}
		in.Pane = pane
	}
	return c.tracker.Observe(in), true
}

func (c *screenStartCheck) FailureTail() []string { return c.tracker.FailureTail() }
