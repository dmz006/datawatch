// The uses argument of llm_add and llm_update: the automated work an entry may
// be picked for.

package mcp

import mcpsdk "github.com/mark3labs/mcp-go/mcp"

func llmUsesOption() mcpsdk.ToolOption {
	return mcpsdk.WithArray("uses",
		mcpsdk.Description("Optional list of the automated work this LLM may be picked for: plan, task, check, helper. Scheduled, pipeline and agent session starts need task. On llm_update, omit to keep the stored list; an empty list restores the kind's default (claude-code, pi, pi-prompt: plan, task, check; ollama: helper; other kinds: nothing). Anything else is refused."),
		mcpsdk.WithStringItems(),
	)
}

// attachUses copies the caller's uses list, when one was given, into the LLM
// request body. Presence matters: an empty list must reach REST.
func attachUses(body map[string]any, req mcpsdk.CallToolRequest) error {
	uses, ok, err := stringListFromReq(req, "uses")
	if err != nil {
		return err
	}
	if ok {
		body["uses"] = uses
	}
	return nil
}
