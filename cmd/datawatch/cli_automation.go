// `datawatch automation ...` CLI subcommands: list, get, create, activate and
// the operator controls pause, resume, cancel, skip, insert, remove, edges and
// approve, and the LLM settings set-llm and set-verification-llm. Sibling of the automation_* MCP tools and the "automation" comm
// verbs. list/get/create call GET and POST /api/automations; activate calls
// POST /api/automations/{id}/activate; each control calls its own
// POST /api/automations/{id}/{pause,resume,cancel,skip_member,insert_member,
// remove_member,reorder_edges,approve_insert,set_llm,set_verification_llm,set_budget} and
// prints the updated Automation, with its budget block when it has a budget policy.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/inference"
)

func newAutomationCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "automation",
		Short: "Automation (chained Automatons) management",
		Long: `Manage Automations.

Subcommands:
  list                List Automations
  get <id>            Show one Automation (members, edges, active cursors, budget)
  create              Create a draft Automation (members from a JSON file or inline JSON)
  update <id>         Update an Automation (--name, --description, --entry-member, --members)
  delete <id>         Delete an Automation
  status              Show the Automation rows of the loop status (current member, idle time, spend)
  activate <id>       Start a draft Automation
  return-to-draft <id>  Return a blocked Automation (no member started) to draft
  shipped <id>        Record the shipped state (--release R --commit C; --at TIME, --source merge_step|backfill optional)
  pause <id>          Pause a running Automation
  resume <id>         Resume a paused Automation
  cancel <id>         Cancel an Automation (--cancel-in-flight true|false is required)
  skip <id> <member>  Skip a member that has not started, following one edge
  insert <id> <prd>   Insert a member (--reason is required; --urgent, --after;
                      --pending-item ID inserts a pending item instead of an Automaton)
  remove <id> <member>  Remove a member that has not started
  edges <id> <member> Rewire a member's on_complete, on_blocked and on_failed edges
  rename-stage <id> <from> <to>  Rename a member stage to a new name (auto-tag record migrates)
  approve <id> <member>  Approve an agent-inserted member
  set-llm <id>        Set the execution and planning LLM (--backend, --model, --effort,
                      --planning-backend, --planning-model; an empty value clears)
  set-verification-llm <id>  Set the verification LLM (--backend, --model, --effort;
                      an empty value clears)
  set-budget <id>     Set, replace or clear the budget policy of an Automation or one member
  set-effort-ceiling <id>  Set or clear the per-task-kind effort ceiling of an Automation
  set-decision-assistant <id>  Set or clear the local-model decision assistant (off by default;
                      --backend, --model, --mode shadow|live, --hooks, --threshold hook=value,
                      --member, --clear)
  import-graph <graph-id>  Turn an orchestrator graph into a draft Automation (--dry-run previews it)
  onboarding-report   Show what is configured, what is missing and what to try next (--format text|json)
  requirements-report Show the backend requirements report (Ollama minimums, node versions, backends; --format text|json)
  model-consent       Model-pull consent policy: get | set (--model, --deny, --publisher, --clear)

Every control takes --actor, --reason and --expected-version; when the flag
is omitted the CLI reads the current version first, and a stale expected
version is refused with HTTP 409.`,
	}
	cmd.AddCommand(newAutomationListCmd())
	cmd.AddCommand(newAutomationGetCmd())
	cmd.AddCommand(newAutomationCreateCmd())
	cmd.AddCommand(newAutomationUpdateCmd())
	cmd.AddCommand(newAutomationDeleteCmd())
	cmd.AddCommand(newAutomationStatusCmd())
	cmd.AddCommand(newAutomationActivateCmd())
	cmd.AddCommand(newAutomationReturnToDraftCmd())
	cmd.AddCommand(newAutomationShippedCmd())
	cmd.AddCommand(newAutomationPauseCmd())
	cmd.AddCommand(newAutomationResumeCmd())
	cmd.AddCommand(newAutomationCancelCmd())
	cmd.AddCommand(newAutomationSkipCmd())
	cmd.AddCommand(newAutomationInsertCmd())
	cmd.AddCommand(newAutomationRemoveCmd())
	cmd.AddCommand(newAutomationEdgesCmd())
	cmd.AddCommand(newAutomationRenameStageCmd())
	cmd.AddCommand(newAutomationApproveCmd())
	cmd.AddCommand(newAutomationSetLLMCmd())
	cmd.AddCommand(newAutomationSetVerificationLLMCmd())
	cmd.AddCommand(newAutomationSetBudgetCmd())
	cmd.AddCommand(newAutomationSetEffortCeilingCmd())
	cmd.AddCommand(newAutomationSetDecisionAssistantCmd())
	cmd.AddCommand(newAutomationSetMaxParallelCmd())
	cmd.AddCommand(newAutomationSetStageGateCmd())
	cmd.AddCommand(newAutomationImportGraphCmd())
	cmd.AddCommand(newAutomationOnboardingReportCmd())
	cmd.AddCommand(newAutomationRequirementsReportCmd())
	cmd.AddCommand(newAutomationModelConsentCmd())
	return cmd
}

func newAutomationListCmd() *cobra.Command {
	var asJSON bool
	var shippedSel string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Automations (narrow with --shipped true|false on the shipped state)",
		Long: `List Automations.

--shipped true keeps only Automations that carry shipped state (a
non-empty merge commit — their non-skipped member PRs all landed); --shipped
false only ones that do not. With neither set, the server's
autonomous.shipped.filter_default view applies (all / shipped / unshipped).
Shipped state never changes the stored status, which stays as recorded
(a cancelled Automation whose work landed is "cancelled" here and shipped
in the shipped view).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := automationListPath(shippedSel)
			if err != nil {
				return err
			}
			raw, err := automationAPI(http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			if asJSON {
				fmt.Println(string(raw))
				return nil
			}
			var list []automationView
			if err := json.Unmarshal(raw, &list); err != nil {
				return fmt.Errorf("decode automation list: %w", err)
			}
			return printAutomationList(os.Stdout, list)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the raw REST response")
	cmd.Flags().StringVar(&shippedSel, "shipped", "", "true|false: keep only Automations with / without shipped state (default: the server's autonomous.shipped.filter_default view)")
	return cmd
}

// automationListPath builds the automation list endpoint path from the
// --shipped flag: empty / all = the daemon's default view (autonomous.
// shipped.filter_default); true / false = shipped state only / everything
// else. Shipped is the Automation's own merge commit — orthogonal to the
// stored status.
func automationListPath(shipped string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(shipped)); v {
	case "", "all":
		return "/api/automations", nil
	case "true", "false":
		return "/api/automations?shipped=" + v, nil
	default:
		return "", fmt.Errorf("--shipped must be true or false, got %q (shipped means the Automation's work has landed; it is independent of status)", shipped)
	}
}

func newAutomationGetCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "get <id>",
		Short: "Show one Automation (members, edges, active cursors)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := automationAPI(http.MethodGet, "/api/automations/"+url.PathEscape(args[0]), nil)
			if err != nil {
				return err
			}
			if asJSON {
				fmt.Println(string(raw))
				return nil
			}
			var a automationView
			if err := json.Unmarshal(raw, &a); err != nil {
				return fmt.Errorf("decode automation: %w", err)
			}
			return printAutomation(os.Stdout, a)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the raw REST response")
	return cmd
}

func newAutomationCreateCmd() *cobra.Command {
	var name, description, entry, members, goal string
	var stageGate bool
	var maxParallel int
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a draft Automation (members from a JSON file or inline JSON)",
		Long: `Create a draft Automation. --members takes a JSON array of members, either
inline (the value starts with "[") or as the path of a file that holds it.
Members may be prd, fork, join, automation (nested) or decision_wait kinds; the
automation_create MCP tool documents each member field. A decision_wait member
carries "question" (what it asks the operator) and holds only its own branch until
the answer arrives; a fork member may carry "max_parallel". The Automation stays a
draft until activate.
--stage-gate makes member stages a gate: a staged member waits while an earlier
stage still has unfinished members (off by default, where a stage is only a label).
--max-parallel N runs at most N members at once; a member that would start past the
limit waits for a free slot (0 or omitted: no limit).
See docs/howto/automation-chains.md for the limit, the stage gate and decision waits.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"name": name}
			if description != "" {
				body["description"] = description
			}
			if cmd.Flags().Changed("goal") {
				body["goal"] = goal
			}
			if entry != "" {
				body["entry_member_id"] = entry
			}
			if members != "" {
				parsed, err := automationMembersArg(members)
				if err != nil {
					return err
				}
				body["members"] = parsed
			}
			if cmd.Flags().Changed("stage-gate") {
				body["stage_gate"] = stageGate
			}
			if cmd.Flags().Changed("max-parallel") {
				if maxParallel < 0 {
					return fmt.Errorf("--max-parallel must not be negative (0 means no limit)")
				}
				body["max_parallel"] = maxParallel
			}
			raw, err := automationAPI(http.MethodPost, "/api/automations", body)
			if err != nil {
				return err
			}
			var a automationView
			if err := json.Unmarshal(raw, &a); err != nil {
				return fmt.Errorf("decode created automation: %w", err)
			}
			fmt.Printf("created automation %s (%s, %d members)\n", a.ID, a.Status, len(a.Members))
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Automation name (required)")
	cmd.Flags().StringVar(&description, "description", "", "Optional description")
	cmd.Flags().StringVar(&goal, "goal", "", "Goal of the Automation")
	cmd.Flags().StringVar(&entry, "entry-member", "", "Member ID where the chain starts")
	cmd.Flags().StringVar(&members, "members", "", "Members as a JSON array: inline, or the path of a file")
	cmd.Flags().BoolVar(&stageGate, "stage-gate", false, "Hold a staged member until every earlier stage has finished (default off: a stage is only a label)")
	cmd.Flags().IntVar(&maxParallel, "max-parallel", 0, "Most members that run at once; a member past the limit waits for a free slot (0 or omitted: no limit)")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func newAutomationUpdateCmd() *cobra.Command {
	var f automationControlFlags
	var name, description, entry, members, goal string
	var stageGate bool
	var maxParallel int
	var autoTags, autoTagsAutomationTemplate, autoTagsStageTemplate, autoTagsKindTemplate string
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an Automation (name, description, entry member, members, auto-tags)",
		Long: `Update an Automation. Only the flags that are set are sent, so every other
field stays as it is. --members takes a JSON array, either inline (the value
starts with "[") or as the path of a file that holds it; it replaces the member set.
Auto-tags: --auto-tags on|off switches per-Automation tag assignment, and
--auto-tags-automation-template, --auto-tags-stage-template and
--auto-tags-kind-template set the per-Automation label templates (empty or unset
keeps the daemon default; templates may use {date}, {time}, {automation}, {stage}).
--stage-gate=true holds a staged member until every earlier stage has finished;
--stage-gate=false makes a stage only a label again. --max-parallel N runs at most
N members at once; --max-parallel 0 clears the limit. --description ""
and --goal "" clear those values; a flag you leave out keeps its value. To change only the stage gate or the limit on a running Automation,
set-stage-gate and set-max-parallel do just that.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := f.body(cmd)
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("description") {
				body["description"] = description
			}
			if cmd.Flags().Changed("goal") {
				body["goal"] = goal
			}
			if cmd.Flags().Changed("entry-member") {
				body["entry_member_id"] = entry
			}
			if cmd.Flags().Changed("members") {
				parsed, err := automationMembersArg(members)
				if err != nil {
					return err
				}
				body["members"] = parsed
			}
			if cmd.Flags().Changed("stage-gate") {
				body["stage_gate"] = stageGate
			}
			if cmd.Flags().Changed("max-parallel") {
				if maxParallel < 0 {
					return fmt.Errorf("--max-parallel must not be negative (0 means no limit)")
				}
				body["max_parallel"] = maxParallel
			}
			tags, err := automationAutoTagsArg(cmd, autoTags, autoTagsAutomationTemplate, autoTagsStageTemplate, autoTagsKindTemplate)
			if err != nil {
				return err
			}
			if tags != nil {
				body["auto_tags"] = tags
			}
			raw, err := automationAPI(http.MethodPut, "/api/automations/"+url.PathEscape(args[0]), body)
			if err != nil {
				return err
			}
			var a automationView
			if err := json.Unmarshal(raw, &a); err != nil {
				return fmt.Errorf("decode automation: %w", err)
			}
			return printAutomation(os.Stdout, a)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&name, "name", "", "New name")
	cmd.Flags().StringVar(&description, "description", "", "New description")
	cmd.Flags().StringVar(&goal, "goal", "", "New goal (--goal \"\" clears it); omitted keeps the stored value")
	cmd.Flags().StringVar(&entry, "entry-member", "", "New entry member ID")
	cmd.Flags().StringVar(&members, "members", "", "New members as a JSON array: inline, or the path of a file")
	cmd.Flags().BoolVar(&stageGate, "stage-gate", false, "Stage gate on or off (--stage-gate=false turns it off); omitted keeps the stored value")
	cmd.Flags().IntVar(&maxParallel, "max-parallel", 0, "Most members that run at once (0 clears the limit); omitted keeps the stored value")
	cmd.Flags().StringVar(&autoTags, "auto-tags", "", "Auto-tag this Automation: on or off")
	cmd.Flags().StringVar(&autoTagsAutomationTemplate, "auto-tags-automation-template", "", "Automation label template (empty keeps the daemon default)")
	cmd.Flags().StringVar(&autoTagsStageTemplate, "auto-tags-stage-template", "", "Stage label template (empty keeps the daemon default)")
	cmd.Flags().StringVar(&autoTagsKindTemplate, "auto-tags-kind-template", "", "Kind label template (empty keeps the daemon default)")
	return cmd
}

// automationAutoTagsArg assembles the auto_tags object the Automation update
// takes, from the four --auto-tags* flags; it returns nil when none of them
// was set, which leaves the Automation's override untouched. An empty template
// flag clears that template back to the daemon default; the flags may be sent
// one at a time, so only the flags that were set are included.
func automationAutoTagsArg(cmd *cobra.Command, enabled, autoTpl, stageTpl, kindTpl string) (map[string]any, error) {
	tags := map[string]any{}
	if cmd.Flags().Changed("auto-tags") {
		on, ok := map[string]bool{"on": true, "true": true, "off": false, "false": false}[strings.ToLower(strings.TrimSpace(enabled))]
		if !ok {
			return nil, fmt.Errorf("--auto-tags takes on or off (got %q)", enabled)
		}
		tags["enabled"] = on
	}
	if cmd.Flags().Changed("auto-tags-automation-template") {
		tags["automation_template"] = autoTpl
	}
	if cmd.Flags().Changed("auto-tags-stage-template") {
		tags["stage_template"] = stageTpl
	}
	if cmd.Flags().Changed("auto-tags-kind-template") {
		tags["kind_template"] = kindTpl
	}
	if len(tags) == 0 {
		return nil, nil
	}
	return tags, nil
}

func newAutomationDeleteCmd() *cobra.Command {
	var actor, reason string
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an Automation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if actor != "" {
				body["actor"] = actor
			}
			if reason != "" {
				body["reason"] = reason
			}
			if _, err := automationAPI(http.MethodDelete, "/api/automations/"+url.PathEscape(args[0]), body); err != nil {
				return err
			}
			fmt.Printf("deleted automation %s\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&actor, "actor", "", "Who is deleting (default operator)")
	cmd.Flags().StringVar(&reason, "reason", "", "Reason, recorded in the audit trail")
	return cmd
}

func newAutomationStatusCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the Automation rows of the loop status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := automationAPI(http.MethodGet, "/api/autonomous/status", nil)
			if err != nil {
				return err
			}
			var st struct {
				Automations []automationStatusRow `json:"automations"`
			}
			if err := json.Unmarshal(raw, &st); err != nil {
				return fmt.Errorf("decode status: %w", err)
			}
			if asJSON {
				out, _ := json.MarshalIndent(st.Automations, "", "  ")
				fmt.Println(string(out))
				return nil
			}
			return printAutomationStatus(os.Stdout, st.Automations)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the automations rows as JSON")
	return cmd
}

// automationStatusRow is one entry of automations[] in GET /api/autonomous/status.
type automationStatusRow struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	CurrentMemberID string `json:"current_member_id"`
	CurrentPRDTitle string `json:"current_prd_title"`
	// PendingMembers is the PENDING column. The daemon now counts held agent
	// inserts (pending inserts) in pending_members as well as members that
	// have not started, so this column includes the inserts.
	PendingMembers int     `json:"pending_members"`
	IdleSeconds    int64   `json:"idle_seconds"`
	BlockedReason  string  `json:"blocked_reason"`
	SpentUSD       float64 `json:"spent_usd"`
	CeilingDisplay string  `json:"ceiling_display"`
	// PendingInserts are the row's held inserts awaiting an operator's
	// approval; empty when the row has none.
	PendingInserts []autonomous.PendingInsert `json:"pending_inserts"`
	// The run-shape limits and what they hold back: waiting members keep their
	// cursor and are not blocked.
	MaxParallel        int      `json:"max_parallel"`
	RunningMembers     int      `json:"running_members"`
	StageGate          bool     `json:"stage_gate"`
	WaitingForSlot     []string `json:"waiting_for_slot"`
	WaitingForStage    []string `json:"waiting_for_stage"`
	WaitingForOperator []string `json:"waiting_for_operator"`
}

// automationWaitingText summarizes what a status row holds back, e.g.
// "2 for a slot, 1 for you"; "-" when nothing waits.
func automationWaitingText(r automationStatusRow) string {
	var parts []string
	if n := len(r.WaitingForSlot); n > 0 {
		parts = append(parts, fmt.Sprintf("%d for a slot", n))
	}
	if n := len(r.WaitingForStage); n > 0 {
		parts = append(parts, fmt.Sprintf("%d for a stage", n))
	}
	if n := len(r.WaitingForOperator); n > 0 {
		parts = append(parts, fmt.Sprintf("%d for you", n))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

func printAutomationStatus(w io.Writer, rows []automationStatusRow) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "no Automations")
		return err
	}
	// The WAITING column appears only when some row holds a member back under a
	// limit, a stage gate or a decision wait, so a plain chain reads as before.
	showWaiting := false
	for _, r := range rows {
		showWaiting = showWaiting || automationWaitingText(r) != "-"
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if showWaiting {
		_, _ = fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tCURRENT\tPENDING\tWAITING\tIDLE\tSPEND\tBLOCKED")
	} else {
		_, _ = fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tCURRENT\tPENDING\tIDLE\tSPEND\tBLOCKED")
	}
	for _, r := range rows {
		current := dashIfEmpty(r.CurrentMemberID)
		if r.CurrentPRDTitle != "" {
			current = r.CurrentMemberID + " (" + r.CurrentPRDTitle + ")"
		}
		idle := "-"
		if r.IdleSeconds > 0 {
			idle = (time.Duration(r.IdleSeconds) * time.Second).String()
		}
		spend := "-"
		if r.CeilingDisplay != "" {
			spend = fmt.Sprintf("$%.2f / %s", r.SpentUSD, r.CeilingDisplay)
		}
		if showWaiting {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\n", r.ID, r.Name, r.Status, current, r.PendingMembers, automationWaitingText(r), idle, spend, dashIfEmpty(r.BlockedReason))
			continue
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n", r.ID, r.Name, r.Status, current, r.PendingMembers, idle, spend, dashIfEmpty(r.BlockedReason))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	// Below the table, each row that has pending inserts gets a blank line,
	// a "Pending inserts of <id> (<name>):" header and the shared
	// writePendingInserts table (member id, PRD, reason, approve command).
	// Rows without pending inserts print nothing extra.
	for _, r := range rows {
		if len(r.PendingInserts) == 0 {
			continue
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "Pending inserts of %s (%s):\n", r.ID, r.Name); err != nil {
			return err
		}
		if err := writePendingInserts(w, r.ID, r.PendingInserts); err != nil {
			return err
		}
	}
	return nil
}

func newAutomationActivateCmd() *cobra.Command {
	var actor, reason string
	cmd := &cobra.Command{
		Use:   "activate <id>",
		Short: "Activate a draft Automation (starts its entry member)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if actor != "" {
				body["actor"] = actor
			}
			if reason != "" {
				body["reason"] = reason
			}
			return guardrailAPIPost("/api/automations/"+url.PathEscape(args[0])+"/activate", body)
		},
	}
	cmd.Flags().StringVar(&actor, "actor", "", "Who is activating (default operator)")
	cmd.Flags().StringVar(&reason, "reason", "", "Reason, recorded in the audit trail")
	return cmd
}

// newAutomationReturnToDraftCmd is `automation return-to-draft <id>`: it
// returns a blocked Automation — one that went blocked before any member
// started — back to the draft the operator can still edit. It posts to
// /return_to_draft through the shared control flags (when --expected-version
// is omitted the CLI reads the current version first), and a refusal comes
// back as the daemon's 409 message.
func newAutomationReturnToDraftCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "return-to-draft <id>",
		Short: "Return a blocked Automation (no member started) to draft",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAutomationControl(args[0], "return-to-draft", f.body(cmd))
		},
	}
	f.register(cmd)
	return cmd
}

// newAutomationShippedCmd is the `automation shipped <id>` parity sibling of
// `autonomous shipped record <id> --automation`: it records the shipped state
// of one Automation (release, merge commit, merge time, source) through
// POST /api/automations/{id}/shipped. Status is never touched.
func newAutomationShippedCmd() *cobra.Command {
	rec := &shippedRecordArgs{automation: true}
	cmd := &cobra.Command{
		Use:   "shipped <id>",
		Short: "Record the Automation's shipped state (release, merge commit, time, source)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			rec.id = args[0]
			return rec.run()
		},
	}
	cmd.Flags().StringVar(&rec.release, "release", "", "Release the work was merged into, e.g. v1.2.0")
	cmd.Flags().StringVar(&rec.commit, "commit", "", "Merge commit (required)")
	cmd.Flags().StringVar(&rec.at, "at", "", "Merge time, RFC 3339 (default now)")
	cmd.Flags().StringVar(&rec.source, "source", "", "merge_step or backfill (default backfill)")
	return cmd
}

// automationControlFlags holds the flags every control subcommand shares.
type automationControlFlags struct {
	actor, reason   string
	expectedVersion int64
}

func (f *automationControlFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.actor, "actor", "", "Who is acting (default operator)")
	cmd.Flags().StringVar(&f.reason, "reason", "", "Reason, recorded in the audit trail")
	cmd.Flags().Int64Var(&f.expectedVersion, "expected-version", 0, "Refuse (HTTP 409) unless the Automation is at this version; when the flag is omitted the CLI reads the current version first")
}

// body starts the request body with the shared fields that were set.
func (f *automationControlFlags) body(cmd *cobra.Command) map[string]any {
	body := map[string]any{}
	if f.actor != "" {
		body["actor"] = f.actor
	}
	if f.reason != "" {
		body["reason"] = f.reason
	}
	if cmd.Flags().Changed("expected-version") {
		body["expected_version"] = f.expectedVersion
	}
	return body
}

// automationControlOps maps each control subcommand to the REST sub-path it posts to.
var automationControlOps = map[string]string{
	"pause":           "pause",
	"resume":          "resume",
	"cancel":          "cancel",
	"skip":            "skip_member",
	"insert":          "insert_member",
	"remove":          "remove_member",
	"edges":           "reorder_edges",
	"approve":         "approve_insert",
	"return-to-draft": "return_to_draft",
	"rename-stage":    "stages/rename",

	"set-llm":              "set_llm",
	"set-verification-llm": "set_verification_llm",
	"set-budget":           "set_budget",
	"set-effort-ceiling":   "set_effort_ceiling",

	"set-decision-assistant": "set_decision_assistant",
	"set-max-parallel":       "set_max_parallel",
	"set-stage-gate":         "set_stage_gate",
}

// resolveAutomationVersion reads the Automation's current stored version via
// GET /api/automations/<id>. A failure (for example a 404 for an unknown
// Automation) is returned as the error.
func resolveAutomationVersion(id string) (int64, error) {
	raw, err := automationAPI(http.MethodGet, "/api/automations/"+url.PathEscape(id), nil)
	if err != nil {
		return 0, err
	}
	var a automationView
	if err := json.Unmarshal(raw, &a); err != nil {
		return 0, fmt.Errorf("decode automation: %w", err)
	}
	return a.Version, nil
}

// postAutomationControl posts a control request for a subcommand verb and
// prints the updated Automation.
func postAutomationControl(id, verb string, body map[string]any) error {
	raw, err := automationAPI(http.MethodPost, "/api/automations/"+url.PathEscape(id)+"/"+automationControlOps[verb], body)
	if err != nil {
		return err
	}
	var a automationView
	if err := json.Unmarshal(raw, &a); err != nil {
		return fmt.Errorf("decode automation: %w", err)
	}
	return printAutomation(os.Stdout, a)
}

// runAutomationControl posts a control request for a subcommand verb and
// prints the updated Automation. Without an explicit expected_version (the
// flag omitted) it is an implicit version: read the stored version with
// resolveAutomationVersion, send it, and if the POST is refused with a 409
// version mismatch re-read the version and post again exactly once. A GET
// failure is returned without any POST. An explicit expected_version
// (including an explicit 0) is sent as is: no GET and no retry, so a stale
// explicit version is still refused with the daemon's 409 message. The
// caller's body map is never modified.
func runAutomationControl(id, verb string, body map[string]any) error {
	if _, explicit := body["expected_version"]; explicit {
		return postAutomationControl(id, verb, body)
	}
	version, err := resolveAutomationVersion(id)
	if err != nil {
		return err
	}
	sent := make(map[string]any, len(body)+1)
	for k, v := range body {
		sent[k] = v
	}
	sent["expected_version"] = version
	err = postAutomationControl(id, verb, sent)
	if !isAutomationVersionConflict(err) {
		return err
	}
	fresh, getErr := resolveAutomationVersion(id)
	if getErr != nil {
		return getErr
	}
	sent["expected_version"] = fresh
	return postAutomationControl(id, verb, sent)
}

// isAutomationVersionConflict reports whether err is the daemon's
// optimistic-lock refusal for a control POST.
func isAutomationVersionConflict(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "HTTP 409") && strings.Contains(msg, "version mismatch")
}

func newAutomationPauseCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "pause <id>",
		Short: "Pause a running Automation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAutomationControl(args[0], "pause", f.body(cmd))
		},
	}
	f.register(cmd)
	return cmd
}

func newAutomationResumeCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "resume <id>",
		Short: "Resume a paused Automation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAutomationControl(args[0], "resume", f.body(cmd))
		},
	}
	f.register(cmd)
	return cmd
}

func newAutomationCancelCmd() *cobra.Command {
	var f automationControlFlags
	var cancelInFlight string
	cmd := &cobra.Command{
		Use:   "cancel <id> --cancel-in-flight <true|false>",
		Short: "Cancel an Automation; --cancel-in-flight says what happens to members already running",
		Long: `Cancel an Automation. --cancel-in-flight is required and has no default:
true ends the sessions of members that are running now, false lets them finish
while no further member starts.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("cancel-in-flight") {
				return fmt.Errorf("--cancel-in-flight true|false is required: say whether members already running are cancelled")
			}
			choice, err := strconv.ParseBool(cancelInFlight)
			if err != nil {
				return fmt.Errorf("--cancel-in-flight must be true or false, got %q", cancelInFlight)
			}
			body := f.body(cmd)
			body["cancel_in_flight"] = choice
			return runAutomationControl(args[0], "cancel", body)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&cancelInFlight, "cancel-in-flight", "", "Required: true cancels members running now, false lets them finish")
	return cmd
}

func newAutomationSkipCmd() *cobra.Command {
	var f automationControlFlags
	var edge string
	cmd := &cobra.Command{
		Use:   "skip <id> <member-id>",
		Short: "Skip a member that has not started and follow one of its edges",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch edge {
			case "on_complete", "on_blocked", "on_failed":
			default:
				return fmt.Errorf("--edge must be on_complete, on_blocked or on_failed, got %q", edge)
			}
			body := f.body(cmd)
			body["member_id"] = args[1]
			body["edge"] = edge
			return runAutomationControl(args[0], "skip", body)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&edge, "edge", "on_complete", "Edge to follow after the skipped member: on_complete, on_blocked or on_failed")
	return cmd
}

func newAutomationInsertCmd() *cobra.Command {
	var f automationControlFlags
	var urgent bool
	var after, stage, pendingItem, kind, question string
	cmd := &cobra.Command{
		Use:   "insert <id> [<prd-id> | --pending-item <item-id> | --kind decision-wait --question <text>]",
		Short: "Insert a member into a running Automation",
		Long: `Insert a member that runs the given Automaton (prd-id), or, with --pending-item,
a member that waits on a pending item until an Automaton is attached to it
(datawatch autonomous pending-item-attach). Give the Automaton or the pending
item, not both. --reason is required and becomes the member's added reason.
See docs/howto/automation-chains.md ("Wait for an operator answer on a branch").
--urgent takes the urgent lane (one urgent member at a time); --after places the
member after the named member; --stage records a stage label on the member.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(f.reason) == "" {
				return fmt.Errorf("--reason is required to insert a member")
			}
			item := strings.TrimSpace(pendingItem)
			wait, err := insertDecisionWait(kind, question)
			if err != nil {
				return err
			}
			switch {
			case wait && (len(args) == 2 || item != ""):
				return fmt.Errorf("a decision-wait insert takes --question, not an Automaton ID or --pending-item")
			case wait:
			case len(args) == 2 && item != "":
				return fmt.Errorf("give an Automaton ID or --pending-item, not both")
			case len(args) == 1 && item == "":
				return fmt.Errorf("give the Automaton ID to insert, --pending-item <item-id>, or --kind decision-wait --question <text>")
			}
			body := f.body(cmd)
			member := map[string]any{}
			switch {
			case wait:
				member["kind"] = "decision_wait"
				member["question"] = strings.TrimSpace(question)
			case item != "":
				member["pending_item_id"] = item
			default:
				member["prd_id"] = args[1]
			}
			if stage = strings.TrimSpace(stage); stage != "" {
				member["stage"] = stage
			}
			body["member"] = member
			body["urgent"] = urgent
			if after != "" {
				body["after"] = after
			}
			return runAutomationControl(args[0], "insert", body)
		},
	}
	f.register(cmd)
	cmd.Flags().BoolVar(&urgent, "urgent", false, "Use the urgent lane")
	cmd.Flags().StringVar(&after, "after", "", "Member ID to insert after")
	cmd.Flags().StringVar(&stage, "stage", "", "Stage label to record on the inserted member")
	cmd.Flags().StringVar(&pendingItem, "pending-item", "", "Pending item ID to insert instead of an Automaton (sends pending_item_id)")
	cmd.Flags().StringVar(&kind, "kind", "", "Member kind to insert: decision-wait (with --question); leave unset for an Automaton or a pending item")
	cmd.Flags().StringVar(&question, "question", "", "The question a decision-wait member asks the operator (at most 4096 bytes)")
	return cmd
}

// insertDecisionWait reports whether the --kind and --question flags ask for a
// decision-wait insert. --kind takes decision-wait (decision_wait is accepted
// too); --question alone implies it. A kind without a question, a question with
// another kind, and any other kind are errors.
func insertDecisionWait(kind, question string) (bool, error) {
	k := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(kind, "_", "-")))
	q := strings.TrimSpace(question)
	switch k {
	case "", "decision-wait":
	default:
		return false, fmt.Errorf("--kind %q: only decision-wait can be inserted by kind (give an Automaton ID or --pending-item for the others)", kind)
	}
	if k == "decision-wait" && q == "" {
		return false, fmt.Errorf("--kind decision-wait needs --question <text>")
	}
	return q != "", nil
}

func newAutomationRemoveCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "remove <id> <member-id>",
		Short: "Remove a member that has not started",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := f.body(cmd)
			body["member_id"] = args[1]
			return runAutomationControl(args[0], "remove", body)
		},
	}
	f.register(cmd)
	return cmd
}

func newAutomationEdgesCmd() *cobra.Command {
	var f automationControlFlags
	var onComplete, onBlocked, onFailed string
	cmd := &cobra.Command{
		Use:   "edges <id> <member-id>",
		Short: "Rewire the outgoing edges of a member that has not started",
		Long: `Rewire a member's edges. At least one of --on-complete, --on-blocked and
--on-failed is required. All three edges are rewritten: one that is not named is
set to no next member (the chain stops there), so name every edge to keep.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			if !fl.Changed("on-complete") && !fl.Changed("on-blocked") && !fl.Changed("on-failed") {
				return fmt.Errorf("name at least one of --on-complete, --on-blocked, --on-failed")
			}
			body := f.body(cmd)
			body["member_id"] = args[1]
			body["on_complete"] = onComplete
			body["on_blocked"] = onBlocked
			body["on_failed"] = onFailed
			return runAutomationControl(args[0], "edges", body)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&onComplete, "on-complete", "", "Member that runs when this one completes (empty: stop)")
	cmd.Flags().StringVar(&onBlocked, "on-blocked", "", "Member that runs when this one is blocked (empty: stop)")
	cmd.Flags().StringVar(&onFailed, "on-failed", "", "Member that runs when this one fails (empty: stop)")
	return cmd
}

func newAutomationApproveCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "approve <id> <member-id>",
		Short: "Approve a member an agent inserted",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := f.body(cmd)
			body["member_id"] = args[1]
			return runAutomationControl(args[0], "approve", body)
		},
	}
	f.register(cmd)
	return cmd
}

func newAutomationRenameStageCmd() *cobra.Command {
	var f automationControlFlags
	cmd := &cobra.Command{
		Use:   "rename-stage <id> <from-stage> <to-stage>",
		Short: "Rename a member stage to a new name", Long: `Rename every member that occupies the stage <from-stage> to the stage
<to-stage> of an Automation (draft, active, paused or blocked). When auto tagging
is on, the stage's auto-tag record is migrated in place so already-tagged members
keep their tag. --reason and --expected-version are recorded as with other controls.`,
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := f.body(cmd)
			body["from"] = args[1]
			body["to"] = args[2]
			return runAutomationControl(args[0], "rename-stage", body)
		},
	}
	f.register(cmd)
	return cmd
}

// llmFlagKeys maps each LLM setting flag to its REST body key.
var llmFlagKeys = []struct{ flag, key string }{
	{"backend", "backend"},
	{"model", "model"},
	{"effort", "effort"},
	{"planning-backend", "planning_backend"},
	{"planning-model", "planning_model"},
}

// automationLLMBody builds the request body for set-llm and
// set-verification-llm. A key is sent only when its flag was given, so an
// empty value clears the field; at least one setting flag is required.
func automationLLMBody(cmd *cobra.Command, f *automationControlFlags, flags []string) (map[string]any, error) {
	body := f.body(cmd)
	set := 0
	for _, fk := range llmFlagKeys {
		var present bool
		for _, name := range flags {
			present = present || name == fk.flag
		}
		if !present || !cmd.Flags().Changed(fk.flag) {
			continue
		}
		v, _ := cmd.Flags().GetString(fk.flag)
		body[fk.key] = v
		set++
	}
	if set == 0 {
		names := make([]string, len(flags))
		for i, n := range flags {
			names[i] = "--" + n
		}
		return nil, fmt.Errorf("name at least one of %s (an empty value clears the field)", strings.Join(names, ", "))
	}
	return body, nil
}

func newAutomationSetLLMCmd() *cobra.Command {
	var f automationControlFlags
	var backend, model, effort, planningBackend, planningModel string
	flags := []string{"backend", "model", "effort", "planning-backend", "planning-model"}
	cmd := &cobra.Command{
		Use:   "set-llm <id>",
		Short: "Set the execution and planning LLM of an Automation",
		Long: `Set the LLM an Automation's members run with and the LLM that plans (decomposes)
them. At least one of --backend, --model, --effort, --planning-backend and
--planning-model is required. Only the flags given are sent; an empty value
(for example --model "") clears that field.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := automationLLMBody(cmd, &f, flags)
			if err != nil {
				return err
			}
			return runAutomationControl(args[0], "set-llm", body)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&backend, "backend", "", "Execution LLM backend (empty: clear)")
	cmd.Flags().StringVar(&model, "model", "", "Execution LLM model (empty: clear)")
	cmd.Flags().StringVar(&effort, "effort", "", "Execution LLM effort (empty: clear)")
	cmd.Flags().StringVar(&planningBackend, "planning-backend", "", "Planning LLM backend (empty: clear)")
	cmd.Flags().StringVar(&planningModel, "planning-model", "", "Planning LLM model (empty: clear)")
	return cmd
}

func newAutomationSetVerificationLLMCmd() *cobra.Command {
	var f automationControlFlags
	var backend, model, effort string
	flags := []string{"backend", "model", "effort"}
	cmd := &cobra.Command{
		Use:   "set-verification-llm <id>",
		Short: "Set the verification LLM of an Automation",
		Long: `Set the LLM that verifies an Automation's members. At least one of --backend,
--model and --effort is required. Only the flags given are sent; an empty value
(for example --model "") clears that field.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := automationLLMBody(cmd, &f, flags)
			if err != nil {
				return err
			}
			return runAutomationControl(args[0], "set-verification-llm", body)
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&backend, "backend", "", "Verification LLM backend (empty: clear)")
	cmd.Flags().StringVar(&model, "model", "", "Verification LLM model (empty: clear)")
	cmd.Flags().StringVar(&effort, "effort", "", "Verification LLM effort (empty: clear)")
	return cmd
}

// decisionAssistantThresholds parses repeated --threshold hook=value flags.
func decisionAssistantThresholds(specs []string) (map[string]float64, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	out := make(map[string]float64, len(specs))
	for _, spec := range specs {
		hook, val, ok := strings.Cut(spec, "=")
		if !ok || strings.TrimSpace(hook) == "" {
			return nil, fmt.Errorf("--threshold %q: want <hook>=<value>, such as budget_breach=0.95", spec)
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil {
			return nil, fmt.Errorf("--threshold %q: %q is not a number", spec, val)
		}
		out[strings.TrimSpace(hook)] = n
	}
	return out, nil
}

func newAutomationSetDecisionAssistantCmd() *cobra.Command {
	var f automationControlFlags
	var member, backend, model, mode string
	var hooks, thresholds []string
	var clear bool
	cmd := &cobra.Command{
		Use:   "set-decision-assistant <id>",
		Short: "Set or clear the local-model decision assistant of an Automation or one member",
		Long: `Set the optional decision assistant of an Automation, or of one member with
--member. It is off by default. The assistant is a configured backend and model
that picks among already-allowed options at the enabled hook points (empty_edge,
skip_member, insert_member, budget_breach); it never allows an action that is
otherwise disallowed, and below a hook's confidence threshold it escalates to
the operator.

--backend and --model are required together. --mode is shadow (the default;
records what the assistant would have done) or live (acts on a decision at or
above the threshold). --hooks lists the enabled hook points, comma separated.
--threshold hook=value (repeatable) overrides one hook's confidence threshold,
a number in (0,1]; the defaults are 0.9 and 0.95 for budget_breach. The flags
replace the whole setting. --clear, or an empty --backend, turns the assistant
off; --clear cannot be combined with the setting flags.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			setting := []string{"backend", "model", "mode", "hooks", "threshold"}
			named := false
			for _, n := range setting {
				named = named || fl.Changed(n)
			}
			if clear && named {
				return fmt.Errorf("--clear cannot be combined with --backend, --model, --mode, --hooks or --threshold")
			}
			if !clear && !named {
				return fmt.Errorf("name --backend and --model to set the decision assistant, or --clear to turn it off")
			}
			body := f.body(cmd)
			if member != "" {
				body["member_id"] = member
			}
			if clear {
				body["clear"] = true
				return runAutomationControl(args[0], "set-decision-assistant", body)
			}
			if fl.Changed("backend") && strings.TrimSpace(backend) == "" {
				// An empty backend turns the assistant off.
				body["backend"] = ""
				return runAutomationControl(args[0], "set-decision-assistant", body)
			}
			if strings.TrimSpace(backend) == "" || strings.TrimSpace(model) == "" {
				return fmt.Errorf("--backend and --model are required together (use --clear to turn the assistant off)")
			}
			body["backend"], body["model"] = backend, model
			if mode != "" {
				if mode != "shadow" && mode != "live" {
					return fmt.Errorf("--mode %q: want shadow or live", mode)
				}
				body["mode"] = mode
			}
			if len(hooks) > 0 {
				var list []string
				for _, h := range hooks {
					for _, p := range strings.Split(h, ",") {
						if p = strings.TrimSpace(p); p != "" {
							list = append(list, p)
						}
					}
				}
				body["hooks"] = list
			}
			th, err := decisionAssistantThresholds(thresholds)
			if err != nil {
				return err
			}
			if th != nil {
				body["thresholds"] = th
			}
			return runAutomationControl(args[0], "set-decision-assistant", body)
		},
	}
	f.register(cmd)
	fl := cmd.Flags()
	fl.StringVar(&member, "member", "", "Set the override of this member instead of the Automation's own setting")
	fl.StringVar(&backend, "backend", "", "Assistant LLM backend (empty: turn the assistant off)")
	fl.StringVar(&model, "model", "", "Assistant LLM model")
	fl.StringVar(&mode, "mode", "", "shadow (default; record only) or live (act at or above the threshold)")
	fl.StringSliceVar(&hooks, "hooks", nil, "Enabled hook points: empty_edge, skip_member, insert_member, budget_breach (comma separated)")
	fl.StringArrayVar(&thresholds, "threshold", nil, "Per-hook confidence threshold as <hook>=<value> (repeatable)")
	fl.BoolVar(&clear, "clear", false, "Turn the assistant off")
	return cmd
}

func newAutomationSetMaxParallelCmd() *cobra.Command {
	var f automationControlFlags
	var maxParallel int
	var member string
	cmd := &cobra.Command{
		Use:   "set-max-parallel <id> --max-parallel <n>",
		Short: "Set the most members of an Automation (or one fork's branches) that run at once",
		Long: `Set the most members of an Automation that run at once. 0 clears the limit (the
default: no limit). A member that would start past the limit is not started and
not blocked: it waits for a free slot and starts, in member order, when a running
member finishes. --member names a fork and limits that fork's branch members
instead; the smaller of the two limits applies.

This changes only the limit, so it is safe on a running Automation: on an active
one it takes effect at once (raising or clearing the limit starts waiting members,
lowering it never stops a running member). Allowed while the Automation is draft,
active, paused or blocked.

See docs/howto/automation-chains.md ("Limit how many run at once").`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("max-parallel") {
				return fmt.Errorf("--max-parallel is required: the most members that run at once, 0 for no limit")
			}
			if maxParallel < 0 {
				return fmt.Errorf("--max-parallel must not be negative (0 means no limit)")
			}
			body := f.body(cmd)
			body["max_parallel"] = maxParallel
			if member != "" {
				body["member_id"] = member
			}
			return runAutomationControl(args[0], "set-max-parallel", body)
		},
	}
	f.register(cmd)
	cmd.Flags().IntVar(&maxParallel, "max-parallel", 0, "Most members that run at once (0 clears the limit)")
	cmd.Flags().StringVar(&member, "member", "", "Fork member ID: limit that fork's branches instead of the whole Automation")
	return cmd
}

func newAutomationSetStageGateCmd() *cobra.Command {
	var f automationControlFlags
	var stageGate bool
	cmd := &cobra.Command{
		Use:   "set-stage-gate <id> --stage-gate=<true|false>",
		Short: "Turn an Automation's stage gate on or off",
		Long: `Turn the stage gate of an Automation on or off. On, a staged member is not
started while an earlier stage (ordered by first appearance in the member list)
still has unfinished members, and starts when that stage finishes; an unstaged
member is never held. Off (the default), a stage is only a label.

This changes only the gate, so it is safe on a running Automation: on an active
one it takes effect at once (turning the gate off starts held members; turning it
on holds members that have not started). Allowed while the Automation is draft,
active, paused or blocked.

See docs/howto/automation-chains.md ("Hold a later stage until an earlier one finishes").`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("stage-gate") {
				return fmt.Errorf("--stage-gate is required: --stage-gate=true holds a staged member until every earlier stage has finished, --stage-gate=false makes a stage only a label")
			}
			body := f.body(cmd)
			body["stage_gate"] = stageGate
			return runAutomationControl(args[0], "set-stage-gate", body)
		},
	}
	f.register(cmd)
	cmd.Flags().BoolVar(&stageGate, "stage-gate", false, "true holds a staged member until every earlier stage has finished; false makes a stage only a label")
	return cmd
}

// automationMembersArg reads the --members value: an inline JSON array when
// it starts with "[", otherwise the path of a file that holds one.
func automationMembersArg(v string) ([]map[string]any, error) {
	raw := strings.TrimSpace(v)
	if !strings.HasPrefix(raw, "[") {
		b, err := os.ReadFile(v) // #nosec G304 -- operator-supplied path to a members file
		if err != nil {
			return nil, fmt.Errorf("read --members file: %w", err)
		}
		raw = strings.TrimSpace(string(b))
	}
	var members []map[string]any
	if err := json.Unmarshal([]byte(raw), &members); err != nil {
		return nil, fmt.Errorf("--members must be a JSON array of members: %w", err)
	}
	return members, nil
}

// automationAPI calls the daemon REST API for the Automation verbs and
// returns the response body. A status of 400 or above is an error that
// carries the daemon's message.
func automationAPI(method, path string, body any) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, daemonURL()+path, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok := daemonToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := daemonClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// automationView is the part of the Automation REST record that the
// human-readable list and get output prints.
type automationView struct {
	ID            string                 `json:"id"`
	Name          string                 `json:"name"`
	Goal          string                 `json:"goal"`
	Status        string                 `json:"status"`
	EntryMemberID string                 `json:"entry_member_id"`
	ActiveCursors []string               `json:"active_cursors"`
	Version       int64                  `json:"version"`
	Members       []automationMemberView `json:"members"`
	// Budget is the computed budget view; absent when the Automation has no
	// budget policy in play.
	Budget *autonomous.BudgetView `json:"budget"`
	// PendingInserts are member inserts held for an operator's approval (agent
	// inserts that are not yet visible in the graph).
	PendingInserts []autonomous.PendingInsert `json:"pending_inserts"`
	// DecisionAssistant is the Automation-level decision assistant; absent when off.
	DecisionAssistant *autonomous.DecisionAssistant `json:"decision_assistant"`
	// MaxParallel is the most members that run at once (0 or absent: no limit)
	// and StageGate whether a member's stage holds it back (absent: a label only).
	MaxParallel int  `json:"max_parallel"`
	StageGate   bool `json:"stage_gate"`
	// MergeCommit is the Automation's shipped-state merge commit (empty =
	// not shipped). The stored status is independent of it: shipped state
	// never changes Status.
	MergeCommit string `json:"merge_commit,omitempty"`
}

// automationMemberView is one member of an Automation. The kind fields
// (prd_id, automation_id, fork_members, join_members, on_branch_failure)
// are set only for the kinds that use them.
type automationMemberView struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	PRDID           string   `json:"prd_id"`
	AutomationID    string   `json:"automation_id"`
	ForkMembers     []string `json:"fork_members"`
	JoinMembers     []string `json:"join_members"`
	OnBranchFailure string   `json:"on_branch_failure"`
	OnComplete      string   `json:"on_complete"`
	OnBlocked       string   `json:"on_blocked"`
	OnFailed        string   `json:"on_failed"`
	Status          string   `json:"status"`
	Stage           string   `json:"stage"`
	// MaxParallel is a fork's own limit on its branch members; Question is what
	// a decision_wait member asks the operator. The waiting flags are set by the
	// daemon while the member holds its cursor and has not run.
	MaxParallel        int    `json:"max_parallel"`
	Question           string `json:"question"`
	WaitingForSlot     bool   `json:"waiting_for_slot"`
	WaitingForStage    string `json:"waiting_for_stage"`
	WaitingForOperator bool   `json:"waiting_for_operator"`
}

func printAutomationList(w io.Writer, list []automationView) error {
	titled := false
	for _, a := range list {
		if strings.TrimSpace(a.MergeCommit) != "" {
			titled = true
			break
		}
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if titled {
		_, _ = fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tMEMBERS\tACTIVE\tSHIPPED")
		for _, a := range list {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\n", a.ID, a.Name, a.Status, len(a.Members), activeCursorsText(a.ActiveCursors), dashIfEmpty(a.MergeCommit))
		}
	} else {
		_, _ = fmt.Fprintln(tw, "ID\tNAME\tSTATUS\tMEMBERS\tACTIVE")
		for _, a := range list {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", a.ID, a.Name, a.Status, len(a.Members), activeCursorsText(a.ActiveCursors))
		}
	}
	return tw.Flush()
}

func printAutomation(w io.Writer, a automationView) error {
	_, _ = fmt.Fprintf(w, "ID:       %s\n", a.ID)
	_, _ = fmt.Fprintf(w, "Name:     %s\n", a.Name)
	if a.Goal != "" {
		_, _ = fmt.Fprintf(w, "Goal:     %s\n", a.Goal)
	}
	_, _ = fmt.Fprintf(w, "Status:   %s\n", a.Status)
	_, _ = fmt.Fprintf(w, "Version:  %d\n", a.Version)
	_, _ = fmt.Fprintf(w, "Entry:    %s\n", dashIfEmpty(a.EntryMemberID))
	_, _ = fmt.Fprintf(w, "Active:   %s\n", activeCursorsText(a.ActiveCursors))
	_, _ = fmt.Fprintf(w, "Members:  %d\n", len(a.Members))
	_, _ = fmt.Fprintf(w, "Assistant: %s\n", decisionAssistantText(a.DecisionAssistant))
	if a.MaxParallel > 0 {
		_, _ = fmt.Fprintf(w, "Max parallel: %d\n", a.MaxParallel)
	}
	if a.StageGate {
		_, _ = fmt.Fprintln(w, "Stage gate: on")
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "  MEMBER\tKIND\tTARGET\tON COMPLETE\tON BLOCKED\tON FAILED\tSTATUS")
	for _, m := range a.Members {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			m.ID, memberKindText(m), memberTargetText(m),
			edgeText(m.OnComplete), edgeText(m.OnBlocked), edgeText(m.OnFailed), memberStatusText(m))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if err := writePendingInserts(w, a.ID, a.PendingInserts); err != nil {
		return err
	}
	if a.Budget != nil {
		_, err := fmt.Fprint(w, autonomous.FormatAutomationBudgetText(*a.Budget))
		return err
	}
	return nil
}

// writePendingInserts prints the Automation's pending inserts: one "Pending
// inserts: none" line when there are none, otherwise a "Pending inserts: N"
// count line and a table. MEMBER is the insert's ID (the member ID the insert
// gets when approved), AUTOMATON the PRD it runs, REASON the recorded reason,
// and APPROVE WITH the exact command that approves it. It is a top-level
// helper reused by the status task.
func writePendingInserts(w io.Writer, automationID string, inserts []autonomous.PendingInsert) error {
	if len(inserts) == 0 {
		_, err := fmt.Fprintln(w, "Pending inserts: none")
		return err
	}
	if _, err := fmt.Fprintf(w, "Pending inserts: %d\n", len(inserts)); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "MEMBER\tAUTOMATON\tREASON\tAPPROVE WITH")
	for _, p := range inserts {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n",
			p.ID, dashIfEmpty(p.PRDID), dashIfEmpty(strings.Join(strings.Fields(p.Reason), " ")),
			fmt.Sprintf("datawatch automation approve %s %s", automationID, p.ID))
	}
	return tw.Flush()
}

// decisionAssistantText is the one-line summary of a decision assistant
// setting: "off", or backend/model, the mode and the enabled hooks.
func decisionAssistantText(d *autonomous.DecisionAssistant) string {
	if d == nil || d.Backend == "" {
		return "off"
	}
	hooks := "no hooks"
	if len(d.Hooks) > 0 {
		hooks = strings.Join(d.Hooks, ",")
	}
	return fmt.Sprintf("%s/%s (%s; %s)", d.Backend, d.Model, d.EffectiveMode(), hooks)
}

func memberKindText(m automationMemberView) string {
	if m.Kind == "" {
		return "prd"
	}
	return m.Kind
}

// memberTargetText names what a member runs: its Automaton, its nested
// Automation, or the branch members of a fork or join.
func memberTargetText(m automationMemberView) string {
	switch m.Kind {
	case "automation":
		return m.AutomationID
	case "fork":
		text := "branches " + strings.Join(m.ForkMembers, ",")
		if m.MaxParallel > 0 {
			text += fmt.Sprintf(" (max %d at once)", m.MaxParallel)
		}
		return text
	case "decision_wait":
		return "asks: " + strconv.Quote(truncateForTable(m.Question, 60))
	case "join":
		rule := m.OnBranchFailure
		if rule == "" {
			rule = "all_must_succeed"
		}
		return "branches " + strings.Join(m.JoinMembers, ",") + " (" + rule + ")"
	default:
		return m.PRDID
	}
}

// memberStatusText is the member's status for the table, with the reason it
// holds its cursor when it waits: for a free slot, for an earlier stage or for
// the operator's answer. Waiting is never shown as blocked.
func memberStatusText(m automationMemberView) string {
	switch {
	case m.WaitingForOperator:
		return "waiting for you"
	case m.WaitingForStage != "":
		return "waiting for stage " + m.WaitingForStage
	case m.WaitingForSlot:
		return "waiting for a free slot"
	}
	return dashIfEmpty(m.Status)
}

// truncateForTable cuts s to n runes (adding an ellipsis) so a long question
// keeps the member table on one line.
func truncateForTable(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func activeCursorsText(ids []string) string {
	if len(ids) == 0 {
		return "-"
	}
	return strings.Join(ids, ",")
}

func edgeText(next string) string {
	if next == "" {
		return "stop"
	}
	return next
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// automationBudgetPolicyFlags are the flags that describe a budget policy;
// --clear and a member's --estimated-cost-usd are checked against them.
var automationBudgetPolicyFlags = []string{
	"ceiling-type", "ceiling-value", "window", "pacing", "on-breach", "backend",
	"allocation-estimate", "peer-window", "reset-time", "reset-weekday", "reset-day", "reset-zone",
}

func newAutomationSetBudgetCmd() *cobra.Command {
	var f automationControlFlags
	var member, ceilingType, window, pacing, onBreach, backend string
	var peerWindow, resetTime, resetWeekday, resetZone string
	var ceilingValue, estimatedCost float64
	var resetDay int
	var allocationEstimate, clear bool
	cmd := &cobra.Command{
		Use:   "set-budget <id>",
		Short: "Set, replace or clear the budget policy of an Automation or one member",
		Long: `Set the budget policy of an Automation, or of one member with --member. The
policy flags replace the whole policy: --ceiling-type (dollar or allocation_pct),
--ceiling-value and --window (automation, day, week or month) are required
together; --pacing (none or even), --on-breach (pause or block), --backend,
--allocation-estimate, --peer-window and the reset anchors are optional.
--clear removes the policy and cannot be combined with them.

On a breach the Automation pauses and resumes by itself at the window reset only
when the reset time is known: a day, week or month window anchored at
--reset-time, --reset-weekday, --reset-day and --reset-zone or at the calendar
default, or a reset time read from a rate-limit message. When the reset time is
unknown it goes to blocked and waits for the operator. An alert is raised either
way.

--allocation-estimate adds an estimated share of the plan allocation; it is
always labelled estimated and never pauses or blocks. --peer-window names, comma
separated, the peers whose spend counts toward the ceiling; it is off by default
and a shared account is not confirmed automatically.

--estimated-cost-usd (with --member) declares the expected cost of the member's
Automaton; on its own it changes only the estimate and 0 removes it.

Flags are checked before any request is sent. --expected-version must match the
Automation's current version or the daemon refuses with HTTP 409.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fl := cmd.Flags()
			var peers []string
			if fl.Changed("peer-window") {
				for _, p := range strings.Split(peerWindow, ",") {
					peers = append(peers, strings.TrimSpace(p))
				}
			}
			in := automationBudgetFlagValues{
				changed: fl.Changed, member: strings.TrimSpace(member),
				ceilingType: ceilingType, ceilingValue: ceilingValue, window: window, pacing: pacing,
				onBreach: onBreach, backend: backend, allocationEstimate: allocationEstimate, peerWindow: peers,
				resetTime: resetTime, resetWeekday: resetWeekday, resetDay: resetDay, resetZone: resetZone,
				estimatedCost: estimatedCost, clear: clear,
			}
			fields, err := in.fields()
			if err != nil {
				return err
			}
			body := f.body(cmd)
			for k, v := range fields {
				body[k] = v
			}
			return runAutomationControl(args[0], "set-budget", body)
		},
	}
	f.register(cmd)
	fl := cmd.Flags()
	fl.StringVar(&member, "member", "", "Set the override of this member instead of the Automation's own policy")
	fl.StringVar(&ceilingType, "ceiling-type", "", "What the ceiling measures: dollar, or allocation_pct (an estimate only)")
	fl.Float64Var(&ceilingValue, "ceiling-value", 0, "The ceiling, a positive number in the unit of --ceiling-type")
	fl.StringVar(&window, "window", "", "Window the ceiling applies to: automation, day, week or month")
	fl.StringVar(&pacing, "pacing", "", "Pacing within the window: none (default) or even")
	fl.StringVar(&onBreach, "on-breach", "", "When the ceiling is reached: pause (default) or block")
	fl.StringVar(&backend, "backend", "", "LLM backend whose spend is measured (default: the members')")
	fl.BoolVar(&allocationEstimate, "allocation-estimate", false, "Show an estimated share of the plan allocation (never pauses or blocks)")
	fl.StringVar(&peerWindow, "peer-window", "", "Comma-separated peers whose spend counts toward the ceiling (off by default)")
	fl.StringVar(&resetTime, "reset-time", "", "Time of day the day, week or month window resets, 24h HH:MM")
	fl.StringVar(&resetWeekday, "reset-weekday", "", "Weekday a week window resets, monday..sunday")
	fl.IntVar(&resetDay, "reset-day", 0, "Day of the month a month window resets, 1..28")
	fl.StringVar(&resetZone, "reset-zone", "", "IANA zone of the reset, such as America/New_York")
	fl.Float64Var(&estimatedCost, "estimated-cost-usd", 0, "With --member: expected cost in dollars of the member's Automaton (0 removes it)")
	fl.BoolVar(&clear, "clear", false, "Remove the policy instead of setting one")
	return cmd
}

// automationBudgetFlagValues carries the parsed set-budget flags; changed
// reports whether a flag was given on the command line.
type automationBudgetFlagValues struct {
	changed func(name string) bool

	member, ceilingType, window, pacing, onBreach, backend string
	resetTime, resetWeekday, resetZone                     string
	ceilingValue, estimatedCost                            float64
	resetDay                                               int
	allocationEstimate, clear                              bool
	peerWindow                                             []string
}

// fields checks the flags against each other and returns the REST fields they
// stand for. Every error names the flag at fault, and nothing is sent when one
// is returned.
func (v automationBudgetFlagValues) fields() (map[string]any, error) {
	var given []string
	for _, name := range automationBudgetPolicyFlags {
		if v.changed(name) {
			given = append(given, "--"+name)
		}
	}
	costGiven := v.changed("estimated-cost-usd")
	out := map[string]any{}
	if v.member != "" {
		out["member_id"] = v.member
	}

	if v.clear {
		if costGiven {
			given = append(given, "--estimated-cost-usd")
		}
		if len(given) > 0 {
			return nil, fmt.Errorf("--clear removes the policy and cannot be combined with %s", strings.Join(given, ", "))
		}
		out["clear"] = true
		return out, nil
	}
	if costGiven {
		if v.member == "" {
			return nil, fmt.Errorf("--estimated-cost-usd applies to a member; name it with --member")
		}
		if v.estimatedCost < 0 {
			return nil, fmt.Errorf("--estimated-cost-usd %v must not be negative", v.estimatedCost)
		}
		out["estimated_cost_usd"] = v.estimatedCost
	}
	if len(given) == 0 {
		if !costGiven {
			return nil, fmt.Errorf("nothing to set: give --ceiling-type, --ceiling-value and --window, or --clear to remove the policy")
		}
		return out, nil
	}

	switch v.ceilingType {
	case "dollar", "allocation_pct":
	case "":
		return nil, fmt.Errorf("--ceiling-type is required with the policy flags: dollar or allocation_pct")
	default:
		return nil, fmt.Errorf("--ceiling-type must be dollar or allocation_pct, got %q", v.ceilingType)
	}
	if v.ceilingValue <= 0 {
		return nil, fmt.Errorf("--ceiling-value is required and must be positive, got %v", v.ceilingValue)
	}
	switch v.window {
	case "automation", "day", "week", "month":
	case "":
		return nil, fmt.Errorf("--window is required with the policy flags: automation, day, week or month")
	default:
		return nil, fmt.Errorf("--window must be automation, day, week or month, got %q", v.window)
	}
	switch v.pacing {
	case "", "none", "even":
	default:
		return nil, fmt.Errorf("--pacing must be none or even, got %q", v.pacing)
	}
	switch v.onBreach {
	case "", "pause", "block":
	default:
		return nil, fmt.Errorf("--on-breach must be pause or block, got %q", v.onBreach)
	}
	if err := v.checkResetAnchor(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, p := range v.peerWindow {
		switch {
		case p == "":
			return nil, fmt.Errorf("--peer-window entries must be non-empty")
		case seen[p]:
			return nil, fmt.Errorf("--peer-window lists %q more than once", p)
		}
		seen[p] = true
	}

	out["ceiling_type"], out["ceiling_value"], out["window"] = v.ceilingType, v.ceilingValue, v.window
	for k, s := range map[string]string{
		"pacing": v.pacing, "on_breach": v.onBreach, "backend": v.backend,
		"reset_time": v.resetTime, "reset_weekday": v.resetWeekday, "reset_zone": v.resetZone,
	} {
		if s != "" {
			out[k] = s
		}
	}
	if v.resetDay != 0 {
		out["reset_day"] = v.resetDay
	}
	if v.allocationEstimate {
		out["allocation_estimate"] = true
	}
	if len(v.peerWindow) > 0 {
		out["peer_window"] = v.peerWindow
	}
	return out, nil
}

// checkResetAnchor checks the reset flags: each must parse and each applies
// only to the windows that use it. The lifetime window has no reset.
func (v automationBudgetFlagValues) checkResetAnchor() error {
	resets := v.window == "day" || v.window == "week" || v.window == "month"
	if v.resetTime != "" {
		if !resets {
			return fmt.Errorf("--reset-time only applies to a day, week or month window")
		}
		if _, _, err := inference.ParseBudgetClock(v.resetTime); err != nil {
			return fmt.Errorf("--reset-time: %w", err)
		}
	}
	if v.resetZone != "" {
		if !resets {
			return fmt.Errorf("--reset-zone only applies to a day, week or month window")
		}
		if _, err := time.LoadLocation(v.resetZone); err != nil {
			return fmt.Errorf("--reset-zone %q is not a known IANA zone", v.resetZone)
		}
	}
	if v.resetWeekday != "" {
		if v.window != "week" {
			return fmt.Errorf("--reset-weekday only applies to a week window")
		}
		if _, ok := inference.ParseBudgetWeekday(v.resetWeekday); !ok {
			return fmt.Errorf("--reset-weekday %q must be monday..sunday", v.resetWeekday)
		}
	}
	if v.changed("reset-day") {
		if v.window != "month" {
			return fmt.Errorf("--reset-day only applies to a month window")
		}
		if v.resetDay < 1 || v.resetDay > 28 {
			return fmt.Errorf("--reset-day %d must be 1..28", v.resetDay)
		}
	}
	return nil
}

func newAutomationImportGraphCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "import-graph <graph-id>",
		Short: "Turn an orchestrator graph into a draft Automation",
		Long: `Convert an orchestrator graph into a draft Automation through
POST /api/automations/import-graph/{graph_id}. The graph is only read.
Prints the new Automation id; with --dry-run nothing is stored and the
Automation that would be created is printed as indented JSON. A graph that
cannot be expressed as an Automation is refused with the reason and a
non-zero exit.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := automationAPI(http.MethodPost, "/api/automations/import-graph/"+url.PathEscape(args[0]),
				map[string]any{"dry_run": dryRun})
			if err != nil {
				if reason, ok := strings.CutPrefix(err.Error(), "HTTP 422: "); ok {
					return fmt.Errorf("graph %s cannot be imported: %s", args[0], reason)
				}
				return err
			}
			if dryRun {
				var pretty bytes.Buffer
				if err := json.Indent(&pretty, raw, "", "  "); err != nil {
					return fmt.Errorf("unreadable reply: %w", err)
				}
				fmt.Println(pretty.String())
				return nil
			}
			var a struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &a); err != nil || a.ID == "" {
				return fmt.Errorf("unreadable reply: %s", strings.TrimSpace(string(raw)))
			}
			fmt.Println(a.ID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Show the Automation that would be created and store nothing")
	return cmd
}
