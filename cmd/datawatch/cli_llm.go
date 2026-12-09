// v7.0.0 S2 — CLI for the LLM-inference registry.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/spf13/cobra"
)

func newLLMCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "llm",
		Short: "Manage LLM-inference registry (v7.0.0 S2)",
		Long: `LLMs are named definitions (kind, model, ordered ComputeNode failover).
Consumers (Council, /api/ask, persona wizard, agent spawn) call LLMs by name;
the dispatcher routes through the configured Nodes with adapter-specific
protocols. Adapters today: ollama, openwebui, opencode, claude.`,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List every LLM",
		RunE:  func(*cobra.Command, []string) error { return daemonGet("/api/llms") },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <name>",
		Short: "Fetch one LLM",
		Args:  cobra.ExactArgs(1),
		RunE:  func(_ *cobra.Command, args []string) error { return daemonGet("/api/llms/" + args[0]) },
	})
	cmd.AddCommand(newLLMAddCmd(false))
	cmd.AddCommand(newLLMAddCmd(true))
	cmd.AddCommand(&cobra.Command{
		Use:   "delete <name>",
		Short: "Remove an LLM",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return daemonJSON(http.MethodDelete, "/api/llms/"+args[0], nil)
		},
	})
	testCmd := &cobra.Command{
		Use:   "test <name>",
		Short: "Send one inference probe through this LLM (verifies reachability + adapter)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt, _ := cmd.Flags().GetString("prompt")
			body := map[string]any{}
			if prompt != "" {
				body["prompt"] = prompt
			}
			return daemonJSON(http.MethodPost, "/api/llms/"+args[0]+"/test", body)
		},
	}
	testCmd.Flags().String("prompt", "", "prompt text (default: short reachability probe)")
	cmd.AddCommand(testCmd)
	cmd.AddCommand(newLLMEnableCmd(true))
	cmd.AddCommand(newLLMEnableCmd(false))
	cmd.AddCommand(newLLMModelsCmd())
	cmd.AddCommand(newLLMInUseCmd())
	cmd.AddCommand(newLLMRefreshModelsCmd())
	cmd.AddCommand(newLLMReassignCmd())
	cmd.AddCommand(newLLMForceDeleteCmd())
	cmd.AddCommand(newLLMClassifierCmd())
	return cmd
}

func newLLMEnableCmd(enable bool) *cobra.Command {
	use := "enable <name>"
	short := "Enable an LLM (PATCH /api/llms/{name}/enabled enabled=true)"
	if !enable {
		use = "disable <name>"
		short = "Disable an LLM — dispatcher refuses to route through it until re-enabled"
	}
	c := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"enabled": enable}
			if pretest, _ := cmd.Flags().GetBool("pretest"); pretest && enable {
				body["pretest"] = true
			}
			return daemonJSON(http.MethodPatch, "/api/llms/"+args[0]+"/enabled", body)
		},
	}
	if enable {
		c.Flags().Bool("pretest", false, "run a one-shot reachability probe before flipping enabled=true")
	}
	return c
}

func newLLMAddCmd(update bool) *cobra.Command {
	var (
		kind, model, computeNodesCSV, apiKeyRef, tagsCSV string
		timeoutSeconds, consoleCols, consoleRows         int
		costInput, costOutput                            float64
		binary, outputMode, inputMode                    string
		autoGitInit, autoGitCommit                       bool
		skipPerms, channelEnabled, autoAccept            bool
		permMode, defaultEffort, fallbackChainCSV        string
		planTier                                         string
		verificationMode                                 string
		billingGroup                                     string
		billingMode                                      string
		maxInflight                                      int
		roles                                            []string
		fallthroughTarget                                bool
		usesCSV                                          string
	)
	use := "add <name>"
	short := "Add a new LLM"
	method := http.MethodPost
	urlBuilder := func(_ string) string { return "/api/llms" }
	if update {
		use = "update <name>"
		short = "Update an existing LLM"
		method = http.MethodPut
		urlBuilder = func(name string) string { return "/api/llms/" + name }
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(rcmd *cobra.Command, args []string) error {
			body := map[string]any{"name": args[0]}
			// plan_tier — validate locally so a typo fails fast with an
			// actionable message instead of a 400 deep in the daemon.
			if planTier != "" && !inference.ValidPlanTier(inference.PlanTier(planTier)) {
				return fmt.Errorf("invalid --plan-tier %q (expected one of: pro, max_5x, max_20x, api; empty = unset)", planTier)
			}
			if planTier != "" {
				body["plan_tier"] = planTier
			}
			// verification_mode — validate locally; absent flag = keep stored.
			if verificationMode != "" {
				if !inference.ValidVerificationMode(inference.VerificationMode(verificationMode)) {
					return fmt.Errorf("invalid --verification-mode %q (expected classify or generate; empty = generate)", verificationMode)
				}
				body["verification_mode"] = verificationMode
			}
			// billing_mode — validated with the shared validator so the error
			// matches REST. Only sent when the flag is passed.
			if rcmd.Flags().Changed("billing-mode") {
				bm := strings.TrimSpace(billingMode)
				if err := config.ValidateBillingMode(bm); err != nil {
					return err
				}
				body["billing_mode"] = bm
			}
			// billing_group — operator label grouping LLM entries that share
			// one cloud/billing account. Only sent when the operator passed
			// the flag: absent = keep the stored value, empty string = clear.
			if rcmd.Flags().Changed("billing-group") {
				body["billing_group"] = billingGroup
			}
			budget, budgetSet, err := llmBudgetFromFlags(rcmd.Flags())
			if err != nil {
				return err
			}
			if budgetSet {
				body["budget"] = budget
			}
			// fallthrough_target — only sent when the flag is passed: absent =
			// keep the stored value, --fallthrough-target=false = clear it.
			if rcmd.Flags().Changed("fallthrough-target") {
				body["fallthrough_target"] = fallthroughTarget
			}
			// uses — absent flag keeps the stored list; an empty value restores
			// the kind's default.
			if rcmd.Flags().Changed("uses") {
				body["uses"] = append([]string{}, splitCSV(usesCSV)...)
			}
			if rcmd.Flags().Changed("role") {
				body["roles"] = llmRolesFromFlag(roles)
			}
			if !update || rcmd.Flags().Changed("max-inflight") {
				if maxInflight < 0 {
					return fmt.Errorf("--max-inflight must be >= 0")
				}
				body["max_inflight"] = maxInflight
			}
			// kind/model/timeout_seconds get a sensible flag default
			// ("ollama", "", 0) for `add`, where a brand-new entry needs
			// some value for each — but that same default made every
			// `update` call silently reset these three fields even when
			// the operator never touched the flag, since unlike every
			// other field here they were sent unconditionally rather
			// than gated behind "non-empty". Found live 2026-10-16: `llm
			// update <name> --compute-nodes ...` (no --kind passed)
			// reset a real pi/pi-prompt entry's kind back to "ollama",
			// silently launching the wrong backend for an autonomous
			// task. For `update`, only send these three when the
			// operator actually passed the flag.
			if !update || rcmd.Flags().Changed("kind") {
				body["kind"] = kind
			}
			if !update || rcmd.Flags().Changed("model") {
				body["model"] = model
			}
			if !update || rcmd.Flags().Changed("timeout-seconds") {
				body["timeout_seconds"] = timeoutSeconds
			}
			if apiKeyRef != "" {
				body["api_key_ref"] = apiKeyRef
			}
			if computeNodesCSV != "" {
				nodes := []string{}
				for _, n := range strings.Split(computeNodesCSV, ",") {
					if n = strings.TrimSpace(n); n != "" {
						nodes = append(nodes, n)
					}
				}
				body["compute_nodes"] = nodes
			}
			if tagsCSV != "" {
				body["tags"] = splitCSV(tagsCSV)
			}
			if costInput > 0 {
				body["cost_per_1k_input"] = costInput
			}
			if costOutput > 0 {
				body["cost_per_1k_output"] = costOutput
			}
			if binary != "" {
				body["binary"] = binary
			}
			if consoleCols > 0 {
				body["console_cols"] = consoleCols
			}
			if consoleRows > 0 {
				body["console_rows"] = consoleRows
			}
			if outputMode != "" {
				body["output_mode"] = outputMode
			}
			if inputMode != "" {
				body["input_mode"] = inputMode
			}
			if autoGitInit {
				body["auto_git_init"] = true
			}
			if autoGitCommit {
				body["auto_git_commit"] = true
			}
			if skipPerms {
				body["skip_permissions"] = true
			}
			if channelEnabled {
				body["channel_enabled"] = true
			}
			if autoAccept {
				body["auto_accept_disclaimer"] = true
			}
			if permMode != "" {
				body["permission_mode"] = permMode
			}
			if defaultEffort != "" {
				body["default_effort"] = defaultEffort
			}
			if fallbackChainCSV != "" {
				body["fallback_chain"] = splitCSV(fallbackChainCSV)
			}
			return daemonJSON(method, urlBuilder(args[0]), body)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "ollama", "ollama | openwebui | opencode | claude | claude-code | aider | pi | pi-prompt | goose | gemini | shell")
	cmd.Flags().StringVar(&model, "model", "", "model name (e.g. llama3:8b, claude-sonnet-5)")
	cmd.Flags().StringVar(&computeNodesCSV, "compute-nodes", "", "comma-separated ordered ComputeNode names for failover (local kinds only)")
	cmd.Flags().StringVar(&apiKeyRef, "api-key-ref", "", "literal key OR ${secret:name} reference (cloud kinds)")
	cmd.Flags().IntVar(&timeoutSeconds, "timeout-seconds", 0, "per-call timeout (0 = adapter default; local 300s, cloud 60s)")
	cmd.Flags().StringVar(&tagsCSV, "tags", "", "comma-separated tags")
	cmd.Flags().Float64Var(&costInput, "cost-per-1k-input", 0, "USD per 1k input tokens (cloud accounting)")
	cmd.Flags().Float64Var(&costOutput, "cost-per-1k-output", 0, "USD per 1k output tokens")
	// Session-backend fields (B/C/D)
	cmd.Flags().StringVar(&binary, "binary", "", "path to the backend binary (session-backend kinds)")
	cmd.Flags().IntVar(&consoleCols, "console-cols", 0, "terminal width in columns (0 = session default)")
	cmd.Flags().IntVar(&consoleRows, "console-rows", 0, "terminal height in rows (0 = session default)")
	cmd.Flags().StringVar(&outputMode, "output-mode", "", "output display mode: terminal | log | chat")
	cmd.Flags().StringVar(&inputMode, "input-mode", "", "input mode: tmux | none")
	cmd.Flags().BoolVar(&autoGitInit, "auto-git-init", false, "initialize git repo in project dir if missing")
	cmd.Flags().BoolVar(&autoGitCommit, "auto-git-commit", false, "commit before/after each session")
	// Claude-code-specific fields
	cmd.Flags().BoolVar(&skipPerms, "skip-permissions", false, "pass --dangerously-skip-permissions (claude-code only)")
	cmd.Flags().BoolVar(&channelEnabled, "channel-enabled", false, "enable MCP channel bridge (claude-code only)")
	cmd.Flags().BoolVar(&autoAccept, "auto-accept-disclaimer", false, "auto-accept startup disclaimers (claude-code only)")
	cmd.Flags().StringVar(&permMode, "permission-mode", "", "permission mode: plan | acceptEdits | auto | bypassPermissions | dontAsk (claude-code only)")
	cmd.Flags().StringVar(&defaultEffort, "default-effort", "", "default effort: quick | normal | thorough (claude-code only)")
	cmd.Flags().StringVar(&fallbackChainCSV, "fallback-chain", "", "comma-separated profile fallback chain (claude-code only)")
	cmd.Flags().StringVar(&planTier, "plan-tier", "", "subscription plan tier: pro | max_5x | max_20x | api (empty = unset; the daemon's autonomous.plan_tier_max_inflight table then caps this LLM's inflight unless --max-inflight > 0 wins)")
	cmd.Flags().StringVar(&verificationMode, "verification-mode", "", "how this LLM judges when used as a verifier: classify | generate (default generate when unset)")
	cmd.Flags().StringVar(&billingMode, "billing-mode", "", "how this LLM is paid for: api (metered pay-per-token) | allowance (bundled plan allowance that resets on a schedule) | local (local inference at zero marginal cost); empty = resolve from the usage billing profile")
	cmd.Flags().StringVar(&billingGroup, "billing-group", "", "label grouping LLM entries that share one cloud/billing account across federated peers (label only; empty = no group; empty = clears on update)")
	addLLMBudgetFlags(cmd)
	cmd.Flags().StringArrayVar(&roles, "role", nil, "workload role this LLM serves (repeatable). On update, omitting --role keeps the stored roles; a single empty --role=\"\" clears them")
	cmd.Flags().BoolVar(&fallthroughTarget, "fallthrough-target", false, "allow autonomous workers to fall through to this LLM when their requested pool is full (needs autonomous.capacity_fallthrough on; default false; omit on update to keep the stored value, --fallthrough-target=false clears it)")
	cmd.Flags().StringVar(&usesCSV, "uses", "", "automated work this LLM may be picked for, comma-separated: plan, task, check, helper; scheduled, pipeline and agent session starts need task (default by kind: claude-code, pi, pi-prompt plan,task,check; ollama helper; others nothing). Omit on update to keep the stored list; --uses= restores the default")
	cmd.Flags().IntVar(&maxInflight, "max-inflight", 0, "explicit inflight cap on this LLM (>= 0; 0 = use the plan_tier table or the kind default; > 0 wins over both)")
	return cmd
}

// newLLMModelsCmd — llm models list|add|remove
func newLLMModelsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models <subcommand>",
		Short: "Manage enabled models for an LLM",
	}
	// models list <llm-name>
	cmd.AddCommand(&cobra.Command{
		Use:   "list <llm-name>",
		Short: "List enabled models for an LLM",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return daemonGet("/api/llms/" + args[0] + "/models")
		},
	})
	// models add <llm-name> --node <cn> --model <m>
	addCmd := &cobra.Command{
		Use:   "add <llm-name>",
		Short: "Add an enabled model (and optionally bind to a compute node)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			node, _ := cmd.Flags().GetString("node")
			model, _ := cmd.Flags().GetString("model")
			// GET the entry, append the model (with any per-model rates),
			// PUT it back — the same path the MCP llm_add_model tool uses.
			raw, err := daemonGetBody("/api/llms/" + args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if err := json.Unmarshal(raw, &body); err != nil {
				return err
			}
			entry := map[string]any{"model": model}
			if node != "" {
				entry["node"] = node
			}
			for _, k := range []string{"in_per_k", "out_per_k", "cache_read_per_k", "cache_write_per_k"} {
				flag := strings.ReplaceAll(k, "_", "-")
				if cmd.Flags().Changed(flag) {
					v, _ := cmd.Flags().GetFloat64(flag)
					entry[k] = v
				}
			}
			models, _ := body["models"].([]any)
			body["models"] = append(models, entry)
			return daemonJSON(http.MethodPut, "/api/llms/"+args[0], body)
		},
	}
	addCmd.Flags().String("node", "", "compute node name (leave empty for SaaS kinds)")
	addCmd.Flags().String("model", "", "model name (required)")
	addCmd.Flags().Float64("in-per-k", 0, "optional USD per 1K input tokens for this model (unset = per-backend cost_rates)")
	addCmd.Flags().Float64("out-per-k", 0, "optional USD per 1K output tokens for this model")
	addCmd.Flags().Float64("cache-read-per-k", 0, "optional USD per 1K cache-read tokens (provider-dependent)")
	addCmd.Flags().Float64("cache-write-per-k", 0, "optional USD per 1K cache-write tokens (provider-dependent)")
	_ = addCmd.MarkFlagRequired("model")
	cmd.AddCommand(addCmd)
	// models remove <llm-name> --node <cn> --model <m>
	rmCmd := &cobra.Command{
		Use:   "remove <llm-name>",
		Short: "Remove an enabled model from an LLM",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			node, _ := cmd.Flags().GetString("node")
			model, _ := cmd.Flags().GetString("model")
			// The daemon has no remove route: GET the entry, drop the pair,
			// PUT it back, the same way `models add` does.
			raw, err := daemonGetBody("/api/llms/" + args[0])
			if err != nil {
				return err
			}
			body := map[string]any{}
			if err := json.Unmarshal(raw, &body); err != nil {
				return err
			}
			models, _ := body["models"].([]any)
			kept := make([]any, 0, len(models))
			for _, m := range models {
				pair, _ := m.(map[string]any)
				pairNode, _ := pair["node"].(string)
				pairModel, _ := pair["model"].(string)
				if pairModel == model && (node == "" || pairNode == node) {
					continue
				}
				kept = append(kept, m)
			}
			body["models"] = kept
			if len(kept) < len(models) {
				dropSingleModel(body, model, kept)
			}
			return daemonJSON(http.MethodPut, "/api/llms/"+args[0], body)
		},
	}
	rmCmd.Flags().String("node", "", "compute node name (required for multi-node LLMs)")
	rmCmd.Flags().String("model", "", "model name (required)")
	_ = rmCmd.MarkFlagRequired("model")
	cmd.AddCommand(rmCmd)
	return cmd
}

// dropSingleModel clears the legacy `model` when it names the model just removed and no kept pair uses it,
// because the daemon rebuilds the list from `model` whenever the list is empty.
func dropSingleModel(body map[string]any, removed string, kept []any) {
	single, _ := body["model"].(string)
	if single != removed {
		return
	}
	for _, m := range kept {
		if pair, _ := m.(map[string]any); pair["model"] == single {
			return
		}
	}
	body["model"] = ""
}

// newLLMInUseCmd — llm in-use <name> [--filter <text>] [--page N] [--size N]
func newLLMInUseCmd() *cobra.Command {
	var filter string
	var page, size int
	cmd := &cobra.Command{
		Use:   "in-use <name>",
		Short: "Show active sessions, automata, and personas using this LLM",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			qs := fmt.Sprintf("?page=%d&size=%d", page, size)
			if filter != "" {
				qs += "&filter=" + filter
			}
			return daemonGet("/api/llms/" + args[0] + "/in_use" + qs)
		},
	}
	cmd.Flags().StringVar(&filter, "filter", "", "AND substring filter across name/state columns")
	cmd.Flags().IntVar(&page, "page", 1, "page number (1-based)")
	cmd.Flags().IntVar(&size, "size", 5, "page size (5, 10, or 50)")
	return cmd
}

// newLLMRefreshModelsCmd — llm refresh-models <name>
func newLLMRefreshModelsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh-models <name>",
		Short: "Trigger a model-list refresh from all compute nodes for this LLM",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return daemonJSON(http.MethodPost, "/api/llms/"+args[0]+"/refresh_models", nil)
		},
	}
}

// newLLMReassignCmd — llm reassign <name> --to-llm <other> [--to-model <m>]
func newLLMReassignCmd() *cobra.Command {
	var toLLM, toModel string
	cmd := &cobra.Command{
		Use:   "reassign <name>",
		Short: "Reassign all active bindings from this LLM to another",
		Long: `Updates every active session, automaton, and persona currently using <name>
to use the target LLM instead. Running sessions pick up the change on
their next LLM call; waiting_input / planning sessions switch immediately.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			body := map[string]any{"to_llm": toLLM}
			if toModel != "" {
				body["to_model"] = toModel
			}
			return daemonJSON(http.MethodPost, "/api/llms/"+args[0]+"/reassign", body)
		},
	}
	cmd.Flags().StringVar(&toLLM, "to-llm", "", "target LLM name (required)")
	cmd.Flags().StringVar(&toModel, "to-model", "", "specific model within the target LLM (optional)")
	_ = cmd.MarkFlagRequired("to-llm")
	return cmd
}

// newLLMForceDeleteCmd — llm force-delete <name>
func newLLMForceDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "force-delete <name>",
		Short: "Cancel all active bindings then delete (destructive — terminates in-progress work)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			body := map[string]any{"confirm": "yes I understand this terminates active work"}
			return daemonJSON(http.MethodPost, "/api/llms/"+args[0]+"/force_delete", body)
		},
	}
}

var _ = fmt.Sprintf
