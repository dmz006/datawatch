package scan

import "testing"

// Source: deep-review/02-design.md, "Nothing in the pack names datawatch": a new installation scans with no project rule of datawatch's.
func TestDefaultScanIsSilentOnAPlanWithoutAParitySection(t *testing.T) {
	ctx := &PRDParityContext{Stories: []StoryParityInfo{{ID: "s1", Title: "Add login", Description: "Add a login form."}}}
	findings := ProjectRulesScanner{Rules: DefaultConfig().ProjectRules, PRDContext: ctx}.mustScan(t, t.TempDir())
	if len(findings) != 0 {
		t.Fatalf("the shipped scan config raised findings on a project that configured no rule: %+v", findings)
	}
}

// Source: deep-review/02-design.md, "Nothing in the pack names datawatch": a parity section in another project's plan is held to nothing until that project adds the rule.
func TestDefaultScanDoesNotHoldStoriesToAParitySection(t *testing.T) {
	ctx := &PRDParityContext{
		ParentSurfaceText: "REST, MCP",
		Stories:           []StoryParityInfo{{ID: "s1", Title: "Add login", Description: "Touches REST only."}},
	}
	findings := ProjectRulesScanner{Rules: DefaultConfig().ProjectRules, PRDContext: ctx}.mustScan(t, t.TempDir())
	if len(findings) != 0 {
		t.Fatalf("the shipped scan config held a story to the parent plan's parity section: %+v", findings)
	}
}
