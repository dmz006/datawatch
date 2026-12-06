package autonomous

import "strings"

const levelsAboveHeader = "--- Goals above this work ---"

func levelsAboveBlock(auto *Automation, task *Task) string {
	var goal, requirement string
	if auto != nil {
		goal = strings.TrimSpace(auto.Goal)
	}
	if task != nil {
		requirement = strings.TrimSpace(task.Requirement)
	}
	if goal == "" && requirement == "" {
		return ""
	}
	lines := []string{levelsAboveHeader}
	if goal != "" {
		lines = append(lines, "Automation goal: "+goal)
	}
	if requirement != "" {
		lines = append(lines, "This task serves: "+requirement)
	}
	return strings.Join(lines, "\n")
}

// appendLevelsAbove leaves a prompt that already holds the header alone, so
// a retried task or a resumed plan is never given a second copy.
func appendLevelsAbove(prompt string, auto *Automation, task *Task) string {
	block := levelsAboveBlock(auto, task)
	if block == "" || strings.Contains(prompt, levelsAboveHeader) {
		return prompt
	}
	return prompt + "\n\n" + block
}
