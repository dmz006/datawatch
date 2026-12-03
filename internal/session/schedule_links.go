package session

type ScheduleLinks struct {
	Project    string `json:"project,omitempty"`
	PlanID     string `json:"plan_id,omitempty"`
	Automation string `json:"automation_id,omitempty"`
	Automaton  string `json:"automaton_id,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
}

type ScheduleHoldFacts interface {
	AllPaused() bool
	ProjectPaused(project string) bool
	AutomationPaused(id string) bool
	AutomatonHeld(id string) bool
}

const (
	ScheduleLevelAll        = "all"
	ScheduleLevelProject    = "project"
	ScheduleLevelAutomation = "automation"
	ScheduleLevelAutomaton  = "automaton"
)

type ScheduleHeldLevel struct {
	Level string
	ID    string
	Hold  bool
}

func (l ScheduleLinks) HeldLevels(f ScheduleHoldFacts) []ScheduleHeldLevel {
	var held []ScheduleHeldLevel
	// "all" is datawatch itself, so it blocks without any saved link.
	if f.AllPaused() {
		held = append(held, ScheduleHeldLevel{Level: ScheduleLevelAll})
	}
	if l.Project != "" && f.ProjectPaused(l.Project) {
		held = append(held, ScheduleHeldLevel{Level: ScheduleLevelProject, ID: l.Project})
	}
	if l.Automation != "" && f.AutomationPaused(l.Automation) {
		held = append(held, ScheduleHeldLevel{Level: ScheduleLevelAutomation, ID: l.Automation})
	}
	if l.Automaton != "" && f.AutomatonHeld(l.Automaton) {
		held = append(held, ScheduleHeldLevel{Level: ScheduleLevelAutomaton, ID: l.Automaton, Hold: true})
	}
	return held
}
