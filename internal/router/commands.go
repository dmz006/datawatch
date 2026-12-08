package router

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// CommandType identifies the type of a parsed Signal command.
type CommandType string

const (
	CmdNew               CommandType = "new"
	CmdList              CommandType = "list"
	CmdSessionGroups     CommandType = "session-groups" // "sessions groups [axis] [tag-prefix]"
	CmdStatus            CommandType = "status"
	CmdSend              CommandType = "send"
	CmdKill              CommandType = "kill"
	CmdPriority          CommandType = "priority"
	CmdTail              CommandType = "tail"
	CmdAttach            CommandType = "attach"
	CmdHistory           CommandType = "history"
	CmdSetup             CommandType = "setup"
	CmdVersion           CommandType = "version"
	CmdUpdateCheck       CommandType = "update"
	CmdRestart           CommandType = "restart"
	CmdSchedule          CommandType = "schedule"
	CmdOutputFilter      CommandType = "filter"
	CmdScheduleSpawn     CommandType = "schedule_spawn" // GH#128
	CmdAlerts            CommandType = "alerts"
	CmdStats             CommandType = "stats"
	CmdCapacity          CommandType = "capacity"
	CmdCapacityAdmission CommandType = "capacity-admission"
	CmdProgress          CommandType = "progress" // progress [automation=..] | progress trend [days]
	CmdTimeline          CommandType = "timeline" // timeline [project=..] [automaton=..] [stage=..] [kind=..] [tag=..]
	CmdConfigure         CommandType = "configure"
	CmdCopy              CommandType = "copy"
	CmdPrompt            CommandType = "prompt"
	CmdRemember          CommandType = "remember"
	CmdRecall            CommandType = "recall"
	CmdMemories          CommandType = "memories"
	CmdForget            CommandType = "forget"
	CmdLearnings         CommandType = "learnings"
	CmdKG                CommandType = "kg"
	CmdMemReindex        CommandType = "mem_reindex"
	CmdResearch          CommandType = "research"
	// v5.27.0 — mempalace alignment surfaces over chat (parity rule).
	//   "memory pin <id>"                — toggle pinned flag
	//   "memory sweep"                   — dry-run similarity-stale eviction
	//   "memory sweep apply [days]"      — actually evict (default 90 days)
	//   "memory spellcheck <text>"       — return suggestions
	//   "memory extract <text>"          — return SVO triples
	//   "memory schema"                  — schema_version table value
	CmdMemPin     CommandType = "mem_pin"
	CmdMemSweep   CommandType = "mem_sweep"
	CmdMemSpell   CommandType = "mem_spell"
	CmdMemExtract CommandType = "mem_extract"
	CmdMemSchema  CommandType = "mem_schema"
	// v5.27.2 — operator-asked subsystem reload over chat. Mirrors
	// the new POST /api/reload?subsystem=<name> + the CLI/MCP
	// surfaces. Empty subsystem = full config reload.
	CmdReload CommandType = "reload"
	// v5.27.10 (BL216) — channel bridge introspection over chat:
	//   "channel info" — daemon's resolved bridge kind/path + stale .mcp.json
	CmdChannelInfo CommandType = "channel_info"
	// BL362 — channel bridge diagnostics over chat:
	//   "channel diagnostics" — per-session ports, live /health probes, hints
	CmdChannelDiagnostics CommandType = "channel_diagnostics"
	CmdPipeline           CommandType = "pipeline"
	CmdHelp               CommandType = "help"
	// F10 sprint 2: read-only profile access over chat. Create/update/
	// delete deliberately NOT exposed here — too risky for a chat channel
	// to mint profiles; those stay on the API/MCP/CLI/UI paths.
	CmdProfile CommandType = "profile"
	// F10 sprint 3: agent operations over chat. Spawn + list + show +
	// logs + kill all exposed — a typo here is recoverable (kill the
	// wrong agent, try again), unlike accidentally editing a profile.
	CmdAgent CommandType = "agent"
	// F10 sprint 3.6: bind a session to a parent-spawned worker so
	// reads forward through the agent reverse proxy. Pass agent_id
	// of "" to unbind (we represent that on the wire as a literal
	// "-" or empty 2nd token; both accepted by the parser).
	CmdBind CommandType = "bind"
	// BL93/BL94: orphan session reconciler + import.
	//   "session reconcile"        — dry-run list of orphans
	//   "session reconcile apply"  — import every orphan
	//   "session import <id-or-dir>" — import a single dir
	CmdSession CommandType = "session"

	// Sprint Sx2 (v3.7.3) — comm-channel parity for v3.5–v3.7 REST
	// endpoints. The `rest` command pipes any HTTP verb+path through
	// the local loopback so every REST surface is reachable from chat.
	// Convenience shortcuts (cost / cooldown / audit / stale) pipe
	// through the same dispatcher with curated paths.
	CmdRest       CommandType = "rest"
	CmdCost       CommandType = "cost"
	CmdCostReport CommandType = "cost_report"
	CmdCostCharts CommandType = "cost_charts"
	CmdTrace      CommandType = "trace"
	CmdCooldown   CommandType = "cooldown"
	CmdStale      CommandType = "stale"
	// Operator pause: "pause [project=<p>] [peers=all|a,b] <reason>",
	// "pause status", "resume [all] [project=<p>] [peers=all|a,b]". Same
	// behaviour as REST / MCP / CLI.
	CmdDelivery CommandType = "delivery"
	// Requests (see requests_comm.go).
	CmdRequest CommandType = "request"
	CmdPause   CommandType = "pause"
	CmdResume  CommandType = "resume"
	// "Done when" lists (see acceptance_comm.go).
	CmdAcceptance CommandType = "acceptance"
	// BL428 Phase 4 — per-backend usage back-off, same verbs and arguments
	// as REST / MCP / CLI.
	CmdUsageBackoff CommandType = "usage_backoff"
	// Per-LLM dollar budget status, same data and field names as REST /
	// MCP / CLI.
	CmdBudget CommandType = "budget"
	// Account usage calculator, same data as REST / MCP / CLI.
	CmdUsage CommandType = "usage"
	CmdAudit CommandType = "audit"
	// Operator console one-glance over chat — the same five sections and the
	// same data as GET /api/dashboard/console. The dashboard.* config keys
	// (console.enabled, console.show_*) flow through the existing configure
	// command and path.
	CmdDashboardConsole CommandType = "dashboard console"
	CmdDashboardArc     CommandType = "dashboard arc"
	// Dashboard data over chat — work map, lane pulse and the six series.
	CmdDashboardData CommandType = "dashboard data"
	// Installable task and Automaton template packs: setting, list, install,
	// accept, remove and inputs, mirroring /api/packs.
	CmdPacks CommandType = "packs"

	// BL172 (S11) — federated observer peers. List + show + register +
	// delete a Shape B / C peer over chat. Mirror of the
	// /api/observer/peers/* REST surface so operators can manage
	// peers from Signal / Telegram without curl.
	//   "peers"                       — list
	//   "peers <name>"                — detail
	//   "peers <name> stats"          — last snapshot
	//   "peers register <name>[ shape] [version]"
	//   "peers delete <name>"
	CmdPeers CommandType = "peers"

	// BL197 (v4.9.2) — autonomous PRD lifecycle over chat. Mirror of
	// the /api/autonomous/prds/* REST surface so operators can run
	// PRDs from Signal / Telegram without curl.
	//   "autonomous status"
	//   "autonomous list"
	//   "autonomous get <prd-id>"
	//   "autonomous decompose <prd-id>"
	//   "autonomous run <prd-id>"
	//   "autonomous cancel <prd-id>"
	//   "autonomous learnings"
	//   "autonomous create <spec…> [--parent <automaton-id>]"
	// "prd" is also accepted as a shorter alias.
	CmdAutonomous CommandType = "autonomous"

	// Operator question channel over comm (decision item 23): the
	// /api/questions REST surface as chat verbs. The subverb parsing
	// and the bare-reply rule live in questions_comm.go.
	//   "question list"                              — open questions
	//   "question show <id>"                         — question + answer
	//   "question answer <id> <N|option-id> [quote…]" — answer one
	//   "question quality"                           — effective quality policy
	CmdQuestion CommandType = "question"

	// BL220-G4 — orchestrator graph lifecycle over chat.
	//   "orchestrator"               → list graphs
	//   "orchestrator config"        → show orchestrator config
	//   "orchestrator verdicts"      → list verdicts
	//   "orchestrator get <id>"      → detail
	//   "orchestrator create <title> <project>" → create graph
	//   "orchestrator plan <id>"     → plan graph
	//   "orchestrator run <id>"      → run graph
	//   "orchestrator delete <id>"   → delete graph
	CmdOrchestrator CommandType = "orchestrator"

	// BL220-G5 — plugin management over chat.
	//   "plugins"                    → list plugins
	//   "plugins get <name>"         → detail
	//   "plugins enable <name>"      → enable
	//   "plugins disable <name>"     → disable
	//   "plugins reload"             → rescan plugin dir
	//   "plugins test <name> <hook> [payload]" → invoke hook
	CmdPlugins CommandType = "plugins"

	// Service-plugin status over chat — every service-kind plugin gets it;
	// no per-plugin declaration needed.
	//   "plugin status <name>"       → state, mode, address, version, uptime,
	//                                  last check, open service event
	CmdPluginStatus CommandType = "plugin"

	// BL220-G8 — template lifecycle over chat.
	//   "templates"                  → list templates
	//   "templates get <name>"       → detail
	//   "templates delete <name>"    → delete
	CmdTemplates CommandType = "templates"

	// BL220-G17 — routing rules over chat.
	//   "routing"                    → list rules
	//   "routing test <task>"        → test which backend a task routes to
	CmdRouting CommandType = "routing"

	// BL331 parity — channel routing config over chat.
	//   "channel-routing"            → list rules
	//   "channel-routing add <pattern> <peer> [automata=<type>] [dir=<path>]" → add rule
	//   "channel-routing delete <n>" → delete rule at index n
	//   "channel-routing clear"      → clear all rules
	CmdChannelRouting CommandType = "channel-routing"

	// BL220-G9 — device alias management over chat.
	//   "device-alias"               → list aliases
	//   "device-alias add <alias> <server>" → add alias
	//   "device-alias delete <alias>" → delete alias
	CmdDeviceAlias CommandType = "device-alias"

	// BL220-G24 — splash/branding info over chat.
	//   "splash"                     → GET /api/splash/info
	CmdSplash CommandType = "splash"

	// BL220-G11 — detection/eBPF diagnostics over chat.
	//   "detection"                  → GET /api/diagnose (full health snapshot)
	CmdDetection CommandType = "detection"

	// BL220-G16 — full observer surface over chat (beyond peers).
	//   "observer"                   → stats summary
	//   "observer stats"             → GET /api/observer/stats
	//   "observer config"            → GET /api/observer/config
	//   "observer envelopes"         → GET /api/observer/envelopes
	//   "observer envelopes all-peers" → GET /api/observer/envelopes/all-peers
	//   "observer envelope <id>"     → GET /api/observer/envelope/<id>
	//   "observer pull status"      → GET /api/observer/pull
	CmdObserver CommandType = "observer"

	// BL220-G14 — analytics query over chat.
	//   "analytics"                  → GET /api/analytics (default range)
	//   "analytics <range>"          → GET /api/analytics?range=<range> (7d|14d|30d|90d)
	CmdAnalytics CommandType = "analytics"

	// BL219 — tooling artifact lifecycle over chat.
	//   "tooling status [backend]"   → GET /api/tooling/status
	//   "tooling gitignore <backend>" → POST /api/tooling/gitignore
	//   "tooling cleanup <backend>"  → POST /api/tooling/cleanup
	CmdTooling CommandType = "tooling"

	// BL242 (v6.4.0) — centralized secrets manager over chat (read-only).
	//   "secrets"             → list all secrets (no values)
	//   "secrets list"        → same
	//   "secrets get <name>"  → get value (audited)
	CmdSecrets CommandType = "secrets"

	// BL274 (v6.16.0) — Docs-as-MCP-Interface over chat.
	//   "docs search <query>"          → search corpus
	//   "docs read <path> [<anchor>]"  → fetch one section
	//   "docs list-howtos"             → list runnable howtos
	//   "docs apply <howto> [params]"  → plan-only (Sprint 1)
	//   "docs trust list|add|remove|pending|accept|dismiss|export"
	CmdDocs CommandType = "docs"

	// BL243 (v6.5.0) — Tailscale k8s sidecar status over chat.
	//   "tailscale status"  → aggregated status + node list
	//   "tailscale nodes"   → raw node list
	CmdTailscale CommandType = "tailscale"

	// BL255 (v6.7.0) — skills registry + sync over chat.
	//   "skills"                         → list synced
	//   "skills registry [list]"         → list registries
	//   "skills registry add <n> <url>"  → add registry
	//   "skills registry add-default"    → idempotent PAI default
	//   "skills registry connect <n>"    → shallow clone + browse cache
	//   "skills registry browse <n>"     → list available
	//   "skills registry sync <n> [a b|all]" → sync
	//   "skills registry unsync <n> [a b|all]" → unsync
	//   "skills registry delete <n>"
	//   "skills get <name>"              → get synced
	//   "skills load <name>"             → markdown content
	CmdSkills CommandType = "skills"

	// BL257 Phase 1 v6.8.0 — operator identity / Telos.
	//   "identity" / "identity show"     → print
	//   "identity get [field]"           → field readout
	//   "identity set <field> <value>"   → patch one field
	CmdIdentity CommandType = "identity"

	// BL258 v6.9.0 — Algorithm Mode 7-phase per-session harness.
	//   "algorithm"                            → list
	//   "algorithm <verb> <session-id> [...]"  → start/advance/edit/abort/reset/get
	CmdAlgorithm CommandType = "algorithm"

	// BL259 P1 v6.10.0 — Evals framework.
	//   "evals"                                → list suites
	//   "evals run <suite>"                    → execute
	//   "evals runs [<suite>]"                 → list runs
	//   "evals get-run <id>"                   → one run
	CmdEvals CommandType = "evals"

	// BL260 v6.11.0 — Council Mode multi-agent debate.
	//   "council"                              → list personas
	//   "council run <mode> <proposal>"        → execute
	//   "council runs"                         → list runs
	//   "council get-run <id>"                 → one run
	CmdCouncil CommandType = "council"

	// BL397 — native ACME/Let's Encrypt subsystem.
	//   "acme"                                 → cert state (same as "acme status")
	//   "acme status"                          → cert state for every configured domain
	//   "acme renew"                           → force a re-order now
	//   "acme verify"                          → DNS + directory reachability check
	CmdAcme CommandType = "acme"

	// v7.0.0 S1 — ComputeNode registry.
	//   "compute"                              → list nodes
	//   "compute node {list,get,add,update,delete,health,detail,drain,undrain} ..."
	CmdCompute CommandType = "compute"

	// v7.0.0 S2 — LLM-inference registry.
	//   "llm"                                  → list LLMs
	//   "llm {list,get,add,update,delete,test} ..."
	CmdLLM CommandType = "llm"

	// v7.0.0 alpha.5.x — scope-hierarchy memory.
	//   "memory scope {recall,borrow,seed,promote} ..."
	CmdMemory CommandType = "memory"

	// BL391 — multi-provider web search registry. Comm-channel surface is
	// deliberately read-only + enable/disable (full provider CRUD is
	// chat-unfriendly — same scope decision as council's "backends" list,
	// council.go:36); use REST/CLI/MCP/PWA for add/update/delete.
	//   "websearch"                           → usage stats summary
	//   "websearch providers"                 → list providers
	//   "websearch stats" / "history"         → usage detail
	//   "websearch enable|disable|test <name>"
	CmdWebSearch CommandType = "websearch"

	// BL303 S1 — structured session telemetry over chat.
	//   "telemetry <id>"              → GET /api/sessions/<id>/telemetry
	//   "telemetry list"              → list telemetry summary for all sessions
	CmdTelemetry CommandType = "telemetry"

	// BL303 S2 — guardrail library + profile management over chat.
	//   "guardrail library"                           → list library
	//   "guardrail profile list"                      → list profiles
	//   "guardrail profile create --name <n> [...]"   → create profile
	//   "guardrail profile get <id>"                  → get profile
	//   "guardrail profile update <id> [...]"         → update profile
	//   "guardrail profile delete <id>"               → delete profile
	//   "guardrail automaton set <id> [...]"          → per-Automaton override
	CmdGuardrail CommandType = "guardrail"

	// BL410 Phase 1 remediation — retry profile + per-Automaton
	// retry-policy management over chat, mirroring CmdGuardrail.
	//   "retry profile list"                          → list profiles
	//   "retry profile create <name> [infra=4,...]"   → create profile
	//   "retry profile get <id>"                      → get profile
	//   "retry profile delete <id>"                   → delete profile
	//   "retry automaton set <id> [...]"              → per-Automaton override
	CmdRetry CommandType = "retry"

	// Automation lifecycle over chat.
	// Automation lifecycle over chat: activate, list, get, status, shipped, pause,
	// resume, cancel, skip, insert, remove, edges, approve, rename-stage, set-llm,
	// set-verification-llm, set-decision-assistant, set-budget, set-effort-ceiling,
	// import-graph (see router.AutomationCommVerbs).
	//   "automation activate <id>" → start a draft Automation
	//   "automation rename-stage <id> <from> <to>" → rename a member stage
	CmdAutomation CommandType = "automation"

	// BL302 S1 — MCP resources over chat.
	//   "mcp resources"          → list resources
	//   "mcp read <uri>"         → read resource by URI
	//   "mcp templates"          → list resource templates
	CmdMCPRes CommandType = "mcp"

	// BL312 S1 — multi-server registry over chat.
	//   "server"                              → list
	//   "server list"                         → list
	//   "server add <name> <url> [token=<t>]" → add
	//   "server delete <name>"                → remove
	//   "server test <name>"                  → ping
	CmdServer CommandType = "server"

	// BL316 S2 — federation peer and group management over chat.
	//   "federation peers"                              → list peers
	//   "federation peer add <name> <url> [token=<t>]" → add peer
	//   "federation peer delete <name>"                 → remove peer
	//   "federation peer test <name>"                   → ping peer
	//   "federation groups"                             → list groups
	CmdFederation CommandType = "federation"

	// BL356 — session crash/exit hooks over chat.
	//   "exit_hook list"                              → list all hooks
	//   "exit_hook add name=<n> action=restart [cooldown=300]"
	//   "exit_hook add name=<n> action=notify notify_session=<s> [message=<m>]"
	//   "exit_hook delete id=<id>"                   → delete a hook
	//   "exit_hook enable id=<id>"                   → enable a hook
	//   "exit_hook disable id=<id>"                  → disable a hook
	CmdExitHook CommandType = "exit_hook"

	// BL357 — durable role-based work queue over chat.
	//   "queue push role=<r> [payload=<json>]"
	//   "queue claim role=<r> [lease=<sec>]" (claimed_by= is read and not used: the
	//    daemon takes who claims from the credential)
	//   "queue complete id=<id> [result=<json>]"
	//   "queue fail id=<id> error=<msg>"
	//   "queue list [role=<r>] [state=<s>]"
	CmdQueue CommandType = "queue"

	// BL358 — discussion push/subscribe over chat.
	//   "discussion_sub subscribe discussion_id=<id> session_name=<name>"
	//   "discussion_sub unsubscribe discussion_id=<id> session_name=<name>"
	//   "discussion_sub list"
	CmdDiscussionSub CommandType = "discussion_sub"

	// BL360 — structured agent result store over chat.
	//   "result put name=<n> payload=<json> [ttl=<sec>]"
	//   "result get name=<n>"
	//   "result list [prefix=<p>]"
	//   "result delete name=<n>"
	CmdResultStore CommandType = "result"

	// CmdScheduleResults — read surface for scheduled jobs' structured
	// result panel over chat (post stays on the CLI/MCP/API paths):
	//   "schedule-results"                → one line per schedule: last status, summary, age
	//   "schedule-results list"           → same as above
	//   "schedule-results <name>"         → recent history for one schedule
	//   "schedule-results history <name>" → same as above
	CmdScheduleResults CommandType = "schedule_results"

	// Project policy browsing over chat: `project policy <name> [automaton]`
	// — mirrors GET /api/projects/{name}/policy/effective.
	CmdProject CommandType = "project"

	// CmdOperation is any command produced from an operation definition.
	CmdOperation CommandType = "operation"

	CmdUnknown CommandType = "unknown"
)

// chatOps is empty until the first action moves off its hand-written verb.
var chatOps = opsRegistry()

// AgentVerb values set on a CmdAgent command.
const (
	AgentVerbSpawn = "spawn"
	AgentVerbList  = "list"
	AgentVerbShow  = "show"
	AgentVerbLogs  = "logs"
	AgentVerbKill  = "kill"
	AgentVerbAudit = "audit" // BL107
)

// ProfileKind / ProfileVerb values set on a CmdProfile command.
const (
	ProfileKindProject       = "project"
	ProfileKindCluster       = "cluster"
	ProfileVerbList          = "list"
	ProfileVerbShow          = "show"
	ProfileVerbSmoke         = "smoke"
	ProfileVerbAgentSettings = "agent-settings" // BL251
)

// Command is a parsed Signal message.
type Command struct {
	Type CommandType
	// ByAgent is set by the surface when the command is sent for a session; it
	// is never read from the text. A session it starts needs the task use.
	ByAgent   bool
	SessionID string // short or full ID
	Text      string // for new: and send:
	// RestartForce is set on a restart command whose message carries the word
	// force, so the restart proceeds even when running work would be interrupted.
	RestartForce bool
	TailN        int    // for tail command
	ProjectDir   string // for new: with explicit project directory
	Profile      string // named profile for "new <profile>: <task>"
	Server       string // target remote server for "new @server: <task>"

	// v7.0.0-alpha.21 (#259) — operator's session-creation pick from
	// the v7 unified registries. Parsed from "new: llm=<name>
	// compute=<node>: <task>" syntax. handleNew passes both through to
	// /api/sessions/start which performs validation and cascade-resolve.
	LLMRef         string
	ComputeNodeRef string

	// Chrome (v8.8.3) — parsed from "new: chrome=true: <task>".
	// When true, --chrome is forwarded to claude-code at launch.
	Chrome bool

	// Git — parsed from "new: git=true: <task>". When true, the started
	// session opts into git init/snapshot/commit. Default false.
	Git bool

	// BL347/BL351 — session lineage flags parsed from "new:" command.
	// ParentID: "new: parent=<hostname-hex>: <task>" — records calling session.
	// KillChildren: "new: kill_children=true: <task>" — cascade kill direct children.
	// KillChildrenRecursive: "new: kill_children_recursive=true: <task>" — cascade all descendants.
	ParentID              string
	KillChildren          bool
	KillChildrenRecursive bool

	// Priority — capacity-queue priority. Parsed from "new: priority=<int>: <task>"
	// and from "priority <session-id> <int>". HasPriority is true when a value
	// was given; PriorityErr is the validation message for a non-integer value.
	Priority    int
	HasPriority bool
	PriorityErr string

	// Model — explicit model for "new: model=<name>: <task>". ModelErr is set
	// when the model= prefix was given with an empty value.
	Model    string
	ModelErr string

	// F10 sprint 2 — CmdProfile fields.
	ProfileKind string // "project" | "cluster"
	ProfileVerb string // "list" | "show" | "smoke"
	ProfileName string // required for show / smoke

	// F10 sprint 3 — CmdAgent fields.
	AgentVerb        string // "spawn" | "list" | "show" | "logs" | "kill"
	AgentID          string // for show / logs / kill
	AgentProject     string // for spawn: "agent spawn <project> <cluster> [<task>]"
	AgentClusterName string
	AgentTask        string

	// F10 sprint 3.6 — CmdBind fields.
	BindAgentID string // empty means unbind

	// BL93/BL94 — CmdSession fields.
	SessionVerb          string // "reconcile" | "import" | "summarize" | "restart" | "guardrail-approve"
	SessionArg           string // for reconcile: "apply" | ""; for import: the dir/id; for summarize: the session id; for guardrail-approve: session id
	SessionRestartTask   string // BL359 — optional task override for "session restart"
	SessionGuardrailName string // GH#153 — guardrail name for "session guardrail-approve"
	SessionGuardrailNote string // GH#153 — optional operator note for "session guardrail-approve"

	// Sprint Sx2 — CmdRest fields.
	//   Method:  GET | POST | PUT | DELETE
	//   Path:    /api/...
	//   Body:    raw JSON body (for POST/PUT)
	RestMethod string
	RestPath   string
	RestBody   string

	// Sprint Sx2 — CmdCooldown fields.
	//   CooldownVerb: "status" | "set" | "clear"
	//   CooldownSeconds: only for "set" — pause duration in seconds
	//   CooldownReason: optional operator note for "set"
	CooldownVerb    string
	CooldownSeconds int
	CooldownReason  string

	// BL428 Phase 4 — CmdUsageBackoff fields.
	//   UsageBackoffVerb: "status" | "set" | "clear" | "recheck"
	//   UsageBackoffBackend: backend for set; for clear "" or "all" = every flag
	//   UsageBackoffMinutes / UsageBackoffUntil: set deadline — minutes (>= 1)
	//     or an RFC3339 time; the parser fills whichever the operator gave
	//   UsageBackoffReason: optional operator note for set
	//   UsageBackoffModels: optional models=a,b parameter for set/clear —
	//     set with it holds only those models of the backend, and clear with
	//     it removes only those models from the flag (dropping it when that
	//     empties the list); whole-backend flags and clear-all are untouched
	UsageBackoffVerb    string
	UsageBackoffBackend string
	UsageBackoffMinutes int
	UsageBackoffUntil   string
	UsageBackoffReason  string
	UsageBackoffModels  []string

	// CmdDelivery field: the subcommand; its arguments are in Text.
	DeliveryVerb string

	// CmdPause / CmdResume fields.
	//   PauseVerb: "set" | "status" (CmdPause only)
	//   PauseProject: project name or directory; "" = the global pause
	//   PauseReason: why (set; required)
	//   PauseAll: resume every pause, global and per project
	//   PausePeers / PauseAllPeers: also send the action to these federation
	//     peers, or to all of them
	PauseVerb     string
	PauseProject  string
	PauseReason   string
	PauseAll      bool
	PausePeers    []string
	PauseAllPeers bool

	// CmdBudget fields. BudgetLLM names one LLM; empty = every budgeted LLM.
	BudgetLLM string
	// BudgetVerb is "invalid" when the arguments could not be parsed.
	BudgetVerb string

	// CmdUsage fields (the usage calculator's comm grammar). UsageVerb is
	// one of "advice", "reading", "extra", "work" or "invalid"; "" is a
	// bare `usage`, answered with the advice, as is "advice".
	UsageVerb     string
	UsageVariant  string   // advice: variant=<one of pace-gauge|burn-ledger|lane-planner|weekly-trend>
	UsagePolicy   string   // advice: policy=<one of pace|pace-with-safety|burn|lane-budget|use-all|finish-early>
	UsageLanes    int      // advice: lanes= (the what-if count; 0 is valid)
	UsageLanesSet bool     // advice: lanes= was given
	UsagePercent  float64  // reading: the weekly percentage
	UsageSession  *float64 // reading: session= (the secondary percentage)
	UsageLLM      string   // reading: llm= (the paid LLM entry; empty is the first entry)
	UsagePoints   float64  // extra / work: the points figure
	UsageClear    bool     // work: clear the typed figure

	// BL353 — schedule targeting fields.
	SessionName  string // for schedule: resolve session by name at fire time
	CronExpr     string // for schedule: 5-field cron expression
	ScheduleName string // for schedule: human-readable label for the entry

	// GH#128 — schedule spawn fields.
	SpawnTask      string // task prompt for spawned session
	SpawnDir       string // working directory
	SpawnBackend   string // LLM backend name
	SpawnLLMRef    string // unified registry ref
	SpawnModel     string // model override
	SpawnEffort    string // quick/normal/thorough
	SpawnOneShot   bool   // auto-terminate on DATAWATCH_COMPLETE:
	SpawnEphemeral bool   // reap workspace on delete
	SpawnGit       bool   // opt in to git init/snapshot/commit (default false)

	// BL356 — CmdExitHook fields.
	ExitHookVerb          string // "list" | "add" | "delete" | "enable" | "disable"
	ExitHookID            string // for delete/enable/disable
	ExitHookName          string // for add: session name to watch
	ExitHookAction        string // for add: "restart" or "notify"
	ExitHookNotifySession string // for add/notify: target session name
	ExitHookMessage       string // for add/notify: message text
	ExitHookCooldown      int    // for add: cooldown seconds

	// RequestVerb is the word after "request".
	RequestVerb string

	// BL357 — CmdQueue fields.
	QueueVerb         string // "push" | "claim" | "complete" | "fail" | "list"
	QueueRole         string // for push/claim/list: role filter/target
	QueueID           string // for complete/fail: item id
	QueuePayload      string // for push: JSON payload string
	QueueClaimedBy    string // for claim: session identifier
	QueueLeaseSeconds int    // for claim: lease duration
	QueueResult       string // for complete: JSON result string
	QueueError        string // for fail: error message
	QueueState        string // for list: state filter

	// BL358 — CmdDiscussionSub fields.
	DiscussionSubVerb         string // "subscribe" | "unsubscribe" | "list"
	DiscussionSubDiscussionID string // for subscribe/unsubscribe: discussion scope ID
	DiscussionSubSessionName  string // for subscribe/unsubscribe: session name

	// BL360 — CmdResultStore fields.
	ResultVerb    string // "put" | "get" | "list" | "delete"
	ResultName    string // for put/get/delete: entry name/key
	ResultPayload string // for put: JSON payload string
	ResultTTL     int    // for put: TTL in seconds (0=no expiry)
	ResultPrefix  string // for list: prefix filter

	// CmdScheduleResults fields.
	ScheduleResultsVerb string // "" | "list" | "history"
	ScheduleResultsName string // for history: schedule name
}

// SessionVerb values.
const (
	SessionVerbReconcile        = "reconcile"
	SessionVerbImport           = "import"
	SessionVerbSummarize        = "summarize"
	SessionVerbSelf             = "self"              // BL349
	SessionVerbOrphaned         = "orphaned"          // BL350
	SessionVerbRestart          = "restart"           // BL359
	SessionVerbGuardrailApprove = "guardrail-approve" // GH#153
	SessionVerbTags             = "tags"              // list the tags sessions carry (with counts)
)

// parseBL353ScheduleParams parses a BL353 key=value style schedule command.
// Supports: session_name=<n> command=<cmd> [cron=<expr>] [name=<sched-name>] [at=<HH:MM>]
func parseBL353ScheduleParams(text string) Command {
	params := make(map[string]string)
	// Simple key=value parser; values may be quoted or unquoted up to next key=
	parts := strings.Fields(text)
	for _, p := range parts {
		if idx := strings.Index(p, "="); idx > 0 {
			k := p[:idx]
			v := p[idx+1:]
			params[k] = v
		}
	}
	// Handle command= which may be multi-word: find "command=" in original text
	if idx := strings.Index(text, "command="); idx >= 0 {
		val := text[idx+8:]
		// Trim up to next known key
		for _, key := range []string{" cron=", " name=", " at=", " session_name=", " session_id="} {
			if ki := strings.Index(val, key); ki >= 0 {
				val = val[:ki]
			}
		}
		params["command"] = strings.TrimSpace(val)
	}
	cmd := Command{Type: CmdSchedule}
	cmd.SessionID = params["session_id"]
	cmd.SessionName = params["session_name"]
	cmd.CronExpr = params["cron"]
	cmd.ScheduleName = params["name"]
	at := params["at"]
	cmdText := params["command"]
	cmd.Text = at + " " + cmdText
	return cmd
}

// parseScheduleSpawnParams parses a "schedule spawn" key=value command (GH#128).
// Supported keys: task= dir= backend= llm-ref= model= effort= cron= at= name= session-name=
func parseScheduleSpawnParams(text string) Command {
	params := make(map[string]string)
	parts := strings.Fields(text)
	for _, p := range parts {
		if idx := strings.Index(p, "="); idx > 0 {
			k := p[:idx]
			v := p[idx+1:]
			params[k] = v
		}
	}
	spawnKeys := []string{" task=", " dir=", " backend=", " llm-ref=", " model=", " effort=", " cron=", " at=", " name=", " session-name=", " one-shot=", " ephemeral=", " git="}
	// Handle task= which may be multi-word
	if idx := strings.Index(text, "task="); idx >= 0 {
		val := text[idx+5:]
		for _, key := range spawnKeys {
			if key == " task=" {
				continue
			}
			if ki := strings.Index(val, key); ki >= 0 {
				val = val[:ki]
			}
		}
		params["task"] = strings.TrimSpace(val)
	}
	// Handle cron= which may be 5-field (contains spaces)
	if idx := strings.Index(text, "cron="); idx >= 0 {
		val := text[idx+5:]
		for _, key := range spawnKeys {
			if key == " cron=" {
				continue
			}
			if ki := strings.Index(val, key); ki >= 0 {
				val = val[:ki]
			}
		}
		params["cron"] = strings.TrimSpace(val)
	}
	cmd := Command{Type: CmdScheduleSpawn}
	cmd.SpawnTask = params["task"]
	cmd.SpawnDir = params["dir"]
	cmd.SpawnBackend = params["backend"]
	cmd.SpawnLLMRef = params["llm-ref"]
	cmd.SpawnModel = params["model"]
	cmd.SpawnEffort = params["effort"]
	cmd.CronExpr = params["cron"]
	cmd.ScheduleName = params["name"]
	cmd.SessionName = params["session-name"] // spawned session name
	cmd.Text = params["at"]
	cmd.SpawnOneShot = true // default true for spawn
	if v, ok := params["one-shot"]; ok {
		cmd.SpawnOneShot = v != "false" && v != "0"
	}
	if v, ok := params["ephemeral"]; ok {
		cmd.SpawnEphemeral = v == "true" || v == "1"
	}
	if v, ok := params["git"]; ok {
		cmd.SpawnGit = v == "true" || v == "1"
	}
	return cmd
}

// Parse parses a Signal message text into a Command.
// Returns CmdUnknown if the message doesn't match any known command.
func Parse(text string) Command {
	text = strings.TrimSpace(text)
	if cmd, ok := parseOperation(text); ok {
		return cmd
	}
	lower := strings.ToLower(text)

	switch {
	case strings.HasPrefix(lower, "new:"):
		rest := strings.TrimSpace(text[4:])
		// Support: "new: @server: task" — route to remote server
		if strings.HasPrefix(rest, "@") {
			if idx := strings.Index(rest, ": "); idx > 0 {
				return Command{
					Type:   CmdNew,
					Server: strings.TrimSpace(rest[1:idx]),
					Text:   strings.TrimSpace(rest[idx+2:]),
				}
			}
		}
		// Support: "new: /absolute/path: task description"
		if strings.HasPrefix(rest, "/") {
			if idx := strings.Index(rest, ": "); idx > 0 {
				return Command{
					Type:       CmdNew,
					ProjectDir: strings.TrimSpace(rest[:idx]),
					Text:       strings.TrimSpace(rest[idx+2:]),
				}
			}
		}
		// v7.0.0-alpha.21 (#259) — "new: llm=<name> [compute=<node>]: <task>"
		// v8.8.3 — extended with chrome=true.
		// v8.10.0 — extended with parent=<id> and kill_children=true.
		// v8.10.3 — extended with kill_children_recursive=true (BL351).
		// Strip leading key=value tokens before the ": <task>" separator.
		// Recognised keys: llm, compute, chrome, git, parent, kill_children, kill_children_recursive.
		// Unknown keys are left alone (the entire prefix becomes part of the
		// task), preserving back-compat.
		knownPrefixes := []string{"llm=", "compute=", "chrome=", "git=", "parent=", "kill_children=", "kill_children_recursive=", "priority=", "model="}
		hasKnown := false
		for _, p := range knownPrefixes {
			if strings.HasPrefix(rest, p) {
				hasKnown = true
				break
			}
		}
		if hasKnown && strings.Contains(rest, ": ") {
			idx := strings.Index(rest, ": ")
			prefix := rest[:idx]
			tail := strings.TrimSpace(rest[idx+2:])
			llmRef, computeRef, parentID := "", "", ""
			chrome, git, killChildren, killChildrenRecursive := false, false, false, false
			priority, hasPriority, priorityErr := 0, false, ""
			model, modelErr := "", ""
			ok := true
			for _, tok := range strings.Fields(prefix) {
				switch {
				case strings.HasPrefix(tok, "llm="):
					llmRef = strings.TrimPrefix(tok, "llm=")
				case strings.HasPrefix(tok, "compute="):
					computeRef = strings.TrimPrefix(tok, "compute=")
				case tok == "chrome=true":
					chrome = true
				case tok == "chrome=false":
					// explicit false → leave chrome=false, still valid
				case tok == "git=true":
					git = true
				case tok == "git=false":
					// explicit false → leave git=false, still valid
				case strings.HasPrefix(tok, "parent="):
					parentID = strings.TrimPrefix(tok, "parent=")
				case strings.HasPrefix(tok, "priority="):
					hasPriority = true
					p, perr := session.ParsePriority(strings.TrimPrefix(tok, "priority="))
					if perr != nil {
						priorityErr = perr.Error()
					}
					priority = p
				case strings.HasPrefix(tok, "model="):
					model = strings.TrimSpace(strings.TrimPrefix(tok, "model="))
					if model == "" {
						modelErr = "model= needs a value (e.g. model=sonnet)"
					}
				case tok == "kill_children=true":
					killChildren = true
				case tok == "kill_children=false":
					// explicit false → leave killChildren=false, still valid
				case tok == "kill_children_recursive=true":
					killChildrenRecursive = true
				case tok == "kill_children_recursive=false":
					// explicit false → leave killChildrenRecursive=false, still valid
				default:
					ok = false
				}
			}
			if ok && (llmRef != "" || chrome || git || parentID != "" || killChildren || killChildrenRecursive || hasPriority || model != "" || modelErr != "") {
				return Command{
					Type:                  CmdNew,
					Text:                  tail,
					LLMRef:                llmRef,
					ComputeNodeRef:        computeRef,
					Chrome:                chrome,
					Git:                   git,
					ParentID:              parentID,
					KillChildren:          killChildren,
					KillChildrenRecursive: killChildrenRecursive,
					Priority:              priority,
					HasPriority:           hasPriority,
					PriorityErr:           priorityErr,
					Model:                 model,
					ModelErr:              modelErr,
				}
			}
		}
		return Command{Type: CmdNew, Text: rest}

	case lower == "sessions groups" || strings.HasPrefix(lower, "sessions groups "):
		// Count summary per group over the session-list grouping read
		// (GET /api/sessions?group_by=...&tag_prefix=...). Axis defaults to
		// tag; the second token is the tag prefix (tag axis).
		rest := strings.TrimSpace(text[len("sessions groups"):])
		return Command{Type: CmdSessionGroups, Text: rest}

	case lower == "list" || strings.HasPrefix(lower, "list ") ||
		lower == "sessions" || strings.HasPrefix(lower, "sessions "):
		cmd := Command{Type: CmdList}
		prefix := 5
		if strings.HasPrefix(lower, "sessions") {
			prefix = 9
		}
		if lower != "list" && lower != "sessions" {
			cmd.Text = strings.TrimSpace(text[prefix:])
		}
		return cmd

	case strings.HasPrefix(lower, "status "):
		return Command{Type: CmdStatus, SessionID: strings.TrimSpace(text[7:])}

	case lower == "telemetry list" || lower == "telemetry":
		return Command{Type: CmdTelemetry, Text: "list"}

	case strings.HasPrefix(lower, "telemetry "):
		return Command{Type: CmdTelemetry, SessionID: strings.TrimSpace(text[10:])}

	case lower == "guardrail" || strings.HasPrefix(lower, "guardrail "):
		rest := ""
		if strings.HasPrefix(lower, "guardrail ") {
			rest = strings.TrimSpace(text[10:])
		}
		return Command{Type: CmdGuardrail, Text: rest}

	case lower == "retry" || strings.HasPrefix(lower, "retry "):
		rest := ""
		if strings.HasPrefix(lower, "retry ") {
			rest = strings.TrimSpace(text[6:])
		}
		return Command{Type: CmdRetry, Text: rest}

	case lower == "automation" || strings.HasPrefix(lower, "automation "):
		rest := ""
		if strings.HasPrefix(lower, "automation ") {
			rest = strings.TrimSpace(text[len("automation "):])
		}
		return Command{Type: CmdAutomation, Text: rest}

	// BL302 S1 — MCP resources over chat.
	case lower == "mcp" || strings.HasPrefix(lower, "mcp "):
		rest := ""
		if strings.HasPrefix(lower, "mcp ") {
			rest = strings.TrimSpace(text[4:])
		}
		return Command{Type: CmdMCPRes, Text: rest}

	case strings.HasPrefix(lower, "send "):
		// format: "send <id>: <text>"
		rest := text[5:]
		if idx := strings.Index(rest, ":"); idx >= 0 {
			return Command{
				Type:      CmdSend,
				SessionID: strings.TrimSpace(rest[:idx]),
				Text:      strings.TrimSpace(rest[idx+1:]),
			}
		}
		return Command{Type: CmdUnknown}

	case strings.HasPrefix(lower, "kill "):
		return Command{Type: CmdKill, SessionID: strings.TrimSpace(text[5:])}

	case lower == "priority" || strings.HasPrefix(lower, "priority "):
		// format: "priority <session-id> <int>"
		cmd := Command{Type: CmdPriority}
		if fields := strings.Fields(text); len(fields) > 1 {
			cmd.SessionID = fields[1]
			if len(fields) > 2 {
				cmd.HasPriority = true
				p, perr := session.ParsePriority(fields[2])
				if perr != nil {
					cmd.PriorityErr = perr.Error()
				}
				cmd.Priority = p
			}
		}
		return cmd

	case strings.HasPrefix(lower, "bind "):
		// format: "bind <session-id> <agent-id>" ; "-" or omitted
		// second arg means unbind.
		parts := strings.Fields(text[5:])
		cmd := Command{Type: CmdBind}
		if len(parts) >= 1 {
			cmd.SessionID = parts[0]
		}
		if len(parts) >= 2 && parts[1] != "-" {
			cmd.BindAgentID = parts[1]
		}
		return cmd

	case strings.HasPrefix(lower, "tail "):
		// format: "tail <id> [n]"
		parts := strings.Fields(text[5:])
		cmd := Command{Type: CmdTail, TailN: 20}
		if len(parts) >= 1 {
			cmd.SessionID = parts[0]
		}
		if len(parts) >= 2 {
			fmt.Sscanf(parts[1], "%d", &cmd.TailN) //nolint:errcheck
		}
		return cmd

	case strings.HasPrefix(lower, "attach "):
		return Command{Type: CmdAttach, SessionID: strings.TrimSpace(text[7:])}

	case strings.HasPrefix(lower, "history "):
		return Command{Type: CmdHistory, SessionID: strings.TrimSpace(text[8:])}

	case strings.HasPrefix(lower, "setup ") || lower == "setup":
		return Command{Type: CmdSetup, Text: strings.TrimSpace(text[5:])}

	case lower == "version" || lower == "about":
		return Command{Type: CmdVersion}

	// restart [force] — the word force lets the restart proceed past a
	// running-work refusal. See docs/howto/restart-with-work-running.md.
	case lower == "restart" || strings.HasPrefix(lower, "restart "):
		return Command{Type: CmdRestart, RestartForce: restartMessageHasForce(lower)}

	case lower == "update check" || lower == "update":
		return Command{Type: CmdUpdateCheck}

	// F10: read-only profile access
	//   "profile project list"
	//   "profile cluster list"
	//   "profile project show <name>"
	//   "profile cluster smoke <name>"
	// F10 sprint 3 — agent lifecycle from chat.
	//   agent list
	//   agent show <id>
	//   agent logs <id>
	//   agent kill <id>
	//   agent spawn <project> <cluster> [task…]
	case lower == "agent" || strings.HasPrefix(lower, "agent "):
		rest := strings.TrimSpace(strings.TrimPrefix(text, "agent"))
		parts := strings.Fields(rest)
		if len(parts) < 1 {
			return Command{Type: CmdAgent}
		}
		verb := strings.ToLower(parts[0])
		cmd := Command{Type: CmdAgent, AgentVerb: verb}
		switch verb {
		case AgentVerbList:
			return cmd
		case AgentVerbAudit:
			// optional: "agent audit <agent-id>" filters to one ID.
			if len(parts) >= 2 {
				cmd.AgentID = parts[1]
			}
			return cmd
		case AgentVerbShow, AgentVerbLogs, AgentVerbKill:
			if len(parts) < 2 {
				cmd.Text = verb + " requires an agent id"
				return cmd
			}
			cmd.AgentID = parts[1]
			return cmd
		case AgentVerbSpawn:
			if len(parts) < 3 {
				cmd.Text = "spawn requires <project> <cluster> [<task>]"
				return cmd
			}
			cmd.AgentProject = parts[1]
			cmd.AgentClusterName = parts[2]
			if len(parts) > 3 {
				cmd.AgentTask = strings.Join(parts[3:], " ")
			}
			return cmd
		default:
			cmd.Text = "unknown verb: " + verb
			return cmd
		}

	// BL93/BL94 — orphan session reconciler over chat.
	//   session reconcile         (dry-run)
	//   session reconcile apply   (import every orphan)
	//   session import <dir|id>
	case lower == "session" || strings.HasPrefix(lower, "session "):
		rest := strings.TrimSpace(strings.TrimPrefix(text, "session"))
		parts := strings.Fields(rest)
		if len(parts) < 1 {
			return Command{Type: CmdSession, Text: "usage: session reconcile [apply] | session import <dir|id> | session summarize <id> | session self | session orphaned | session restart id=<id>|name=<n> [task=<task>] | session tags"}
		}
		verb := strings.ToLower(parts[0])
		cmd := Command{Type: CmdSession, SessionVerb: verb}
		switch verb {
		case SessionVerbReconcile:
			if len(parts) >= 2 {
				cmd.SessionArg = strings.ToLower(parts[1])
			}
			return cmd
		case SessionVerbImport:
			if len(parts) < 2 {
				cmd.Text = "import requires a session dir or id"
				return cmd
			}
			cmd.SessionArg = parts[1]
			return cmd
		case SessionVerbSummarize:
			if len(parts) < 2 {
				cmd.Text = "summarize requires a session id"
				return cmd
			}
			cmd.SessionArg = parts[1]
			return cmd
		case SessionVerbSelf:
			return cmd // BL349 — no arg needed
		case SessionVerbOrphaned:
			return cmd // BL350 — no arg needed
		case SessionVerbRestart:
			// BL359 — "session restart id=<id>" or "session restart name=<name>"
			// optional "task=<task>" for task override.
			// Also accepts positional: "session restart <id-or-name>"
			params := make(map[string]string)
			for _, p := range parts[1:] {
				if idx := strings.Index(p, "="); idx > 0 {
					params[p[:idx]] = p[idx+1:]
				}
			}
			// Extract task= which may be multi-word — scan original text.
			if idx := strings.Index(rest, "task="); idx >= 0 {
				val := rest[idx+5:]
				for _, key := range []string{" id=", " name=", " session_id=", " session_name="} {
					if ki := strings.Index(val, key); ki >= 0 {
						val = val[:ki]
					}
				}
				params["task"] = strings.TrimSpace(val)
			}
			if id, ok := params["id"]; ok {
				cmd.SessionArg = id
			} else if sn, ok := params["name"]; ok {
				cmd.SessionName = sn
			} else if len(parts) >= 2 {
				// Positional: first token after "restart" that is not a key=value
				for _, p := range parts[1:] {
					if !strings.Contains(p, "=") {
						cmd.SessionArg = p
						break
					}
				}
			}
			cmd.SessionRestartTask = params["task"]
			return cmd
		case SessionVerbTags:
			return cmd // no args: list the tags sessions carry, with counts
		case SessionVerbGuardrailApprove:
			// GH#153 — "session guardrail-approve id=<id> guardrail=<name> [note=<...>]"
			params := make(map[string]string)
			for _, p := range parts[1:] {
				if idx := strings.Index(p, "="); idx > 0 {
					params[p[:idx]] = p[idx+1:]
				}
			}
			// note= may be multi-word — scan original text.
			if idx := strings.Index(rest, "note="); idx >= 0 {
				val := rest[idx+5:]
				for _, key := range []string{" id=", " guardrail="} {
					if ki := strings.Index(val, key); ki >= 0 {
						val = val[:ki]
					}
				}
				params["note"] = strings.TrimSpace(val)
			}
			cmd.SessionArg = params["id"]
			cmd.SessionGuardrailName = params["guardrail"]
			cmd.SessionGuardrailNote = params["note"]
			if cmd.SessionArg == "" || cmd.SessionGuardrailName == "" {
				cmd.Text = "guardrail-approve requires id=<session-id> guardrail=<name>"
			}
			return cmd
		default:
			cmd.Text = "unknown session verb: " + verb
			return cmd
		}

	case lower == "profile" || strings.HasPrefix(lower, "profile "):
		rest := strings.TrimSpace(strings.TrimPrefix(text, "profile"))
		parts := strings.Fields(rest)
		if len(parts) < 1 {
			return Command{Type: CmdProfile} // will render help text
		}
		if len(parts) < 2 {
			// Just "profile project" → remember the kind but no verb
			if k := strings.ToLower(parts[0]); k == ProfileKindProject || k == ProfileKindCluster {
				return Command{Type: CmdProfile, ProfileKind: k}
			}
			return Command{Type: CmdProfile, Text: "invalid kind: " + parts[0]}
		}
		kind := strings.ToLower(parts[0])
		verb := strings.ToLower(parts[1])
		if kind != ProfileKindProject && kind != ProfileKindCluster {
			return Command{Type: CmdProfile, Text: "invalid kind: " + kind}
		}
		cmd := Command{Type: CmdProfile, ProfileKind: kind, ProfileVerb: verb}
		if verb == ProfileVerbShow || verb == ProfileVerbSmoke || verb == ProfileVerbAgentSettings {
			if len(parts) < 3 {
				cmd.Text = verb + " requires a profile name"
				return cmd
			}
			cmd.ProfileName = parts[2]
			// agent-settings: remaining parts are key=value pairs
			if verb == ProfileVerbAgentSettings && len(parts) > 3 {
				cmd.Text = strings.Join(parts[3:], " ")
			}
		}
		return cmd

	case lower == "filter" || strings.HasPrefix(lower, "filter "):
		return parseFilterCommand(text)

	case lower == "schedule-results" || lower == "schedule-results list" || strings.HasPrefix(lower, "schedule-results "):
		return parseScheduleResultsCommand(text)

	case strings.HasPrefix(lower, "schedule "):
		// format: "schedule <id>: <when> <command>"
		// BL353 extended format: "schedule session_name=<n> command=<cmd> [cron=<expr>] [name=<sched-name>] [at=<HH:MM>]"
		// BL353 cancel format: "schedule cancel name=<sched-name>" or "schedule cancel id=<sched-id>"
		// GH#128 spawn format: "schedule spawn task=<t> [dir=<d>] [backend=<b>] [cron=<c>] [name=<n>] [session-name=<n>]"
		rest := text[9:]
		lowerRest := strings.ToLower(strings.TrimSpace(rest))
		// "schedule list": every pending and failed schedule with its next
		// fire, last result and re-arm state.
		if lowerRest == "list" {
			return Command{Type: CmdSchedule, Text: "list"}
		}
		// GH#128: session-independent ephemeral spawn
		if strings.HasPrefix(lowerRest, "spawn") {
			spawnRest := strings.TrimSpace(rest[5:])
			cmd := parseScheduleSpawnParams(spawnRest)
			return cmd
		}
		// BL353: sessionless cancel-by-schedule-name or cancel-by-id
		if strings.HasPrefix(lowerRest, "cancel ") {
			cancelArg := strings.TrimSpace(rest[7:]) // text after "cancel "
			cmd := Command{Type: CmdSchedule}
			for _, part := range strings.Fields(cancelArg) {
				k, v, hasEq := strings.Cut(part, "=")
				if !hasEq {
					// bare value — treat as schedule ID
					cmd.Text = "cancel " + part
					continue
				}
				switch strings.ToLower(k) {
				case "name":
					cmd.ScheduleName = v
				case "id":
					cmd.Text = "cancel " + v
				}
			}
			if cmd.ScheduleName != "" && cmd.Text == "" {
				cmd.Text = "cancel " + cmd.ScheduleName
			}
			if cmd.ScheduleName != "" || cmd.Text != "" {
				return cmd
			}
		}
		// Check for BL353 key=value style (session_name= or cron= present)
		if strings.Contains(rest, "session_name=") || strings.Contains(rest, "cron=") {
			cmd := parseBL353ScheduleParams(rest)
			if cmd.SessionName != "" || cmd.SessionID != "" {
				return cmd
			}
		}
		if idx := strings.Index(rest, ":"); idx >= 0 {
			sessionID := strings.TrimSpace(rest[:idx])
			remainder := strings.TrimSpace(rest[idx+1:])
			// Split remainder into when and command
			parts := strings.SplitN(remainder, " ", 2)
			when := ""
			cmd := ""
			if len(parts) >= 1 {
				when = strings.TrimSpace(parts[0])
			}
			if len(parts) >= 2 {
				cmd = strings.TrimSpace(parts[1])
			}
			return Command{Type: CmdSchedule, SessionID: sessionID, Text: when + " " + cmd}
		}
		return Command{Type: CmdUnknown}

	case lower == "alerts" || strings.HasPrefix(lower, "alerts "):
		n := 5
		sub := ""
		if lower != "alerts" {
			rest := strings.TrimSpace(text[6:])
			if rest == "system" || strings.HasPrefix(rest, "system ") {
				sub = "system"
			} else {
				fmt.Sscanf(rest, "%d", &n) //nolint:errcheck
			}
		}
		return Command{Type: CmdAlerts, TailN: n, Text: sub}

	case lower == "stats":
		return Command{Type: CmdStats}

	case lower == "capacity":
		return Command{Type: CmdCapacity}

	case lower == "progress" || strings.HasPrefix(lower, "progress "):
		return Command{Type: CmdProgress, Text: strings.TrimSpace(text[len("progress"):])}

	case lower == "timeline" || strings.HasPrefix(lower, "timeline "):
		return Command{Type: CmdTimeline, Text: strings.TrimSpace(text[len("timeline"):])}

	case lower == "capacity admission" || strings.HasPrefix(lower, "capacity admission "):
		return Command{Type: CmdCapacityAdmission, Text: strings.TrimSpace(text[len("capacity admission"):])}

	case strings.HasPrefix(lower, "configure ") || strings.HasPrefix(lower, "config ") || strings.HasPrefix(lower, "set "):
		rest := text[strings.Index(lower, " ")+1:]
		return Command{Type: CmdConfigure, Text: strings.TrimSpace(rest)}

	case lower == "copy" || strings.HasPrefix(lower, "copy "):
		id := ""
		if lower != "copy" {
			id = strings.TrimSpace(text[5:])
		}
		return Command{Type: CmdCopy, SessionID: id}

	case lower == "prompt" || strings.HasPrefix(lower, "prompt "):
		id := ""
		if lower != "prompt" {
			id = strings.TrimSpace(text[7:])
		}
		return Command{Type: CmdPrompt, SessionID: id}

	case strings.HasPrefix(lower, "remember:") || strings.HasPrefix(lower, "remember "):
		rest := strings.TrimSpace(text[strings.Index(lower, " ")+1:])
		if strings.HasPrefix(lower, "remember:") {
			rest = strings.TrimSpace(text[9:])
		}
		return Command{Type: CmdRemember, Text: rest}

	case strings.HasPrefix(lower, "recall:") || strings.HasPrefix(lower, "recall "):
		rest := strings.TrimSpace(text[strings.Index(lower, " ")+1:])
		if strings.HasPrefix(lower, "recall:") {
			rest = strings.TrimSpace(text[7:])
		}
		return Command{Type: CmdRecall, Text: rest}

	case lower == "memories reindex":
		return Command{Type: CmdMemReindex}

	case lower == "memories tunnels":
		return Command{Type: CmdMemories, Text: "__tunnels__"}

	case lower == "memories" || strings.HasPrefix(lower, "memories "):
		n := 10
		rest := ""
		if lower != "memories" {
			rest = strings.TrimSpace(text[9:])
		}
		// Subcommands: stats, export, tunnels, reindex, or a number
		if rest == "stats" || rest == "export" || rest == "tunnels" || rest == "reindex" {
			return Command{Type: CmdMemories, Text: rest}
		}
		if rest != "" {
			fmt.Sscanf(rest, "%d", &n) //nolint:errcheck
		}
		return Command{Type: CmdMemories, TailN: n}

	case strings.HasPrefix(lower, "forget "):
		return Command{Type: CmdForget, Text: strings.TrimSpace(text[7:])}

	// v5.27.0 — mempalace alignment chat commands.
	case strings.HasPrefix(lower, "memory pin "):
		return Command{Type: CmdMemPin, Text: strings.TrimSpace(text[len("memory pin "):])}
	case lower == "memory sweep" || strings.HasPrefix(lower, "memory sweep "):
		rest := ""
		if lower != "memory sweep" {
			rest = strings.TrimSpace(text[len("memory sweep "):])
		}
		return Command{Type: CmdMemSweep, Text: rest}
	case strings.HasPrefix(lower, "memory spellcheck "):
		return Command{Type: CmdMemSpell, Text: strings.TrimSpace(text[len("memory spellcheck "):])}
	case strings.HasPrefix(lower, "memory extract "):
		return Command{Type: CmdMemExtract, Text: strings.TrimSpace(text[len("memory extract "):])}
	case lower == "memory schema":
		return Command{Type: CmdMemSchema}

	// v5.27.2 — subsystem reload via chat: `reload` or `reload <subsystem>`.
	case lower == "reload" || strings.HasPrefix(lower, "reload "):
		rest := ""
		if lower != "reload" {
			rest = strings.TrimSpace(text[len("reload "):])
		}
		return Command{Type: CmdReload, Text: rest}

	// Project policy browsing: `project policy <name> [automaton]`.
	case lower == "project" || strings.HasPrefix(lower, "project "):
		rest := ""
		if lower != "project" {
			rest = strings.TrimSpace(text[len("project"):])
		}
		return Command{Type: CmdProject, Text: rest}

	// v5.27.10 (BL216) — channel info via chat: `channel info`.
	case lower == "channel info":
		return Command{Type: CmdChannelInfo}

	// BL362 — channel diagnostics via chat: `channel diagnostics`.
	case lower == "channel diagnostics":
		return Command{Type: CmdChannelDiagnostics}

	case lower == "learnings" || strings.HasPrefix(lower, "learnings "):
		rest := ""
		if lower != "learnings" {
			rest = strings.TrimSpace(text[10:])
		}
		return Command{Type: CmdLearnings, Text: rest}

	case strings.HasPrefix(lower, "kg ") || lower == "kg":
		rest := ""
		if lower != "kg" {
			rest = strings.TrimSpace(text[3:])
		}
		return Command{Type: CmdKG, Text: rest}

	case strings.HasPrefix(lower, "research:") || strings.HasPrefix(lower, "research "):
		rest := strings.TrimSpace(text[9:])
		if strings.HasPrefix(lower, "research ") {
			rest = strings.TrimSpace(text[9:])
		}
		return Command{Type: CmdResearch, Text: rest}

	case strings.HasPrefix(lower, "pipeline:") || strings.HasPrefix(lower, "pipeline "):
		sep := 9
		if strings.HasPrefix(lower, "pipeline ") {
			sep = 9
		}
		return Command{Type: CmdPipeline, Text: strings.TrimSpace(text[sep:])}

	case lower == "help":
		return Command{Type: CmdHelp}

	// Sprint Sx2 — comm-channel parity for v3.5–v3.7 endpoints.
	case lower == "cost report" || strings.HasPrefix(lower, "cost report "):
		// "cost report" → /api/cost/report; "cost report group_by=backend
		// since=2026-01-01 until=2026-01-08" → the same report with those
		// query parameters. Matched before the bare `cost` case below so
		// "report" is never read as a session id.
		return Command{Type: CmdCostReport, Text: strings.TrimSpace(text[len("cost report"):])}

	case lower == "cost charts" || strings.HasPrefix(lower, "cost charts "):
		// "cost charts [group_by=<g>] [window=<d>]" → the combined usage
		// report (cost over time, tool usage, retries and failures).
		return Command{Type: CmdCostCharts, Text: strings.TrimSpace(text[len("cost charts"):])}

	case lower == "trace" || strings.HasPrefix(lower, "trace "):
		// "trace session <id> [k=v ...]", "trace automaton <id> [k=v ...]",
		// "trace rollup [dimension=<d>] [key=<k>]", "trace coverage [backend=<b>]".
		return Command{Type: CmdTrace, Text: strings.TrimSpace(text[len("trace"):])}

	case lower == "cost" || strings.HasPrefix(lower, "cost "):
		// "cost" → /api/cost; "cost <full_id>" → /api/cost?session=<id>
		rest := strings.TrimSpace(text[len("cost"):])
		return Command{Type: CmdCost, Text: rest}

	case lower == "stale" || strings.HasPrefix(lower, "stale "):
		rest := strings.TrimSpace(text[len("stale"):])
		return Command{Type: CmdStale, Text: rest}

	case lower == "audit" || strings.HasPrefix(lower, "audit "):
		rest := strings.TrimSpace(text[len("audit"):])
		return Command{Type: CmdAudit, Text: rest}

	case lower == "dashboard console" || lower == "dashboard-console":
		return Command{Type: CmdDashboardConsole}

	case lower == "dashboard arc" || lower == "dashboard-arc":
		return Command{Type: CmdDashboardArc}
	case isDashboardDataVerb(lower):
		c, _ := parseDashboardData(lower)
		return c
	case lower == "packs" || strings.HasPrefix(lower, "packs "):
		return Command{Type: CmdPacks, Text: strings.TrimSpace(text[len("packs"):])}

	case lower == "peers" || strings.HasPrefix(lower, "peers "):
		// BL172 (S11) — federated observer peers over chat. Forms:
		//   "peers"                       → list
		//   "peers <name>"                → detail
		//   "peers <name> stats"          → last snapshot
		//   "peers register <name> [shape] [version]"
		//   "peers delete <name>"
		rest := strings.TrimSpace(text[len("peers"):])
		return Command{Type: CmdPeers, Text: rest}

	case lower == "question" || strings.HasPrefix(lower, "question "):
		// Operator question channel (decision item 23). The subverb
		// (list / show / answer) and args sit in Text;
		// questions_comm.go parses and performs them.
		rest := strings.TrimSpace(text[len("question"):])
		return Command{Type: CmdQuestion, Text: rest}

	// "standard tasks" lists the standard task templates the decomposer can
	// add to a story. It is the autonomous verb standard-tasks, so it routes
	// through the same handler as "autonomous standard-tasks".
	case lower == "standard tasks" || lower == "standard-tasks":
		return Command{Type: CmdAutonomous, Text: "standard-tasks"}

	// "automaton project <id> <name|clear>" and "automaton project-backfill
	// [apply]" are the project link verbs; they route through the same
	// handler as "autonomous project ..." and "autonomous project-backfill ...".
	case strings.HasPrefix(lower, "automaton project ") || strings.HasPrefix(lower, "automaton project-backfill") ||
		lower == "automaton project":
		return Command{Type: CmdAutonomous, Text: strings.TrimSpace(text[len("automaton"):])}

	case lower == "autonomous" || strings.HasPrefix(lower, "autonomous ") ||
		lower == "prd" || strings.HasPrefix(lower, "prd "):
		// BL197 — autonomous PRD lifecycle over chat. The verb +
		// optional args sit in Text; handleAutonomous parses them.
		// Both `autonomous` and `prd` are accepted (the latter is
		// shorter for chat use).
		var rest string
		switch {
		case strings.HasPrefix(lower, "autonomous "):
			rest = strings.TrimSpace(text[len("autonomous "):])
		case strings.HasPrefix(lower, "prd "):
			rest = strings.TrimSpace(text[len("prd "):])
		default:
			rest = "" // bare "autonomous" or "prd"
		}
		return Command{Type: CmdAutonomous, Text: rest}

	// The supervisor loop verbs also answer without the autonomous prefix:
	// "supervisor jobs", "supervisor runs [job=X] [outcome=Y]" and
	// "supervisor run job=NAME" dispatch to the same handler.
	case strings.HasPrefix(lower, "supervisor ") || strings.HasPrefix(lower, "supervisor-loop ") ||
		strings.HasPrefix(lower, "supervisor_loop "):
		return Command{Type: CmdAutonomous, Text: strings.TrimSpace(text)}

	// Account usage calculator:
	//   usage
	//   usage advice [variant=V] [policy=P] [lanes=N]
	//   usage reading <percent> [lanes=N] [session=N]
	//   usage extra <points>
	//   usage work <points|clear>
	case lower == "usage" || strings.HasPrefix(lower, "usage "):
		return parseUsage(strings.TrimSpace(text[len("usage"):]))

	// Delivery check: "delivery [status]|check|ack|accept|drop|test". Every
	// "delivery …" message is captured, so a mistyped one gets the usage and is
	// never taken for anything else.
	case lower == "delivery" || strings.HasPrefix(lower, "delivery "):
		return parseDelivery(strings.TrimSpace(text[len("delivery"):]))

	// Requests: only "request <known verb> …" (or a bare "request") is a
	// command; any other message that starts with the word is not captured.
	case isRequestCommand(text):
		return parseRequest(text)

	case lower == "pause" || strings.HasPrefix(lower, "pause "):
		return parsePause(strings.TrimSpace(text[len("pause"):]))

	case lower == "resume" || strings.HasPrefix(lower, "resume "):
		return parseResume(strings.TrimSpace(text[len("resume"):]))

	case lower == "usage_backoff" || lower == "usage-backoff" ||
		strings.HasPrefix(lower, "usage_backoff ") || strings.HasPrefix(lower, "usage-backoff "):
		return parseUsageBackoff(strings.TrimSpace(text[len("usage_backoff"):]))

	case lower == "budget" || strings.HasPrefix(lower, "budget "):
		return parseBudget(strings.TrimSpace(text[len("budget"):]))

	case strings.HasPrefix(lower, "cooldown"):
		rest := strings.TrimSpace(text[len("cooldown"):])
		cmd := Command{Type: CmdCooldown, CooldownVerb: "status"}
		if rest == "" || strings.HasPrefix(strings.ToLower(rest), "status") {
			return cmd
		}
		if strings.HasPrefix(strings.ToLower(rest), "clear") {
			cmd.CooldownVerb = "clear"
			return cmd
		}
		// "cooldown set <seconds> [reason words]"
		if strings.HasPrefix(strings.ToLower(rest), "set ") {
			parts := strings.SplitN(strings.TrimSpace(rest[4:]), " ", 2)
			cmd.CooldownVerb = "set"
			if len(parts) > 0 {
				if n, err := strconv.Atoi(parts[0]); err == nil {
					cmd.CooldownSeconds = n
				}
			}
			if len(parts) > 1 {
				cmd.CooldownReason = parts[1]
			}
			return cmd
		}
		return cmd

	case strings.HasPrefix(lower, "rest "):
		// rest <METHOD> <PATH> [JSON body]
		rest := strings.TrimSpace(text[5:])
		parts := strings.SplitN(rest, " ", 3)
		if len(parts) < 2 {
			return Command{Type: CmdUnknown}
		}
		out := Command{
			Type:       CmdRest,
			RestMethod: strings.ToUpper(parts[0]),
			RestPath:   parts[1],
		}
		if len(parts) == 3 {
			out.RestBody = parts[2]
		}
		return out

	// BL220-G4 — orchestrator graph lifecycle.
	case lower == "orchestrator" || strings.HasPrefix(lower, "orchestrator "):
		rest := ""
		if lower != "orchestrator" {
			rest = strings.TrimSpace(text[len("orchestrator "):])
		}
		return Command{Type: CmdOrchestrator, Text: rest}

	// Service-plugin status (singular "plugin" — distinct from the
	// "plugins" management verb).
	case lower == "plugin" || strings.HasPrefix(lower, "plugin "):
		rest := ""
		if lower != "plugin" {
			rest = strings.TrimSpace(text[len("plugin "):])
		}
		return Command{Type: CmdPluginStatus, Text: rest}

	// BL220-G5 — plugin management.
	case lower == "plugins" || strings.HasPrefix(lower, "plugins "):
		rest := ""
		if lower != "plugins" {
			rest = strings.TrimSpace(text[len("plugins "):])
		}
		return Command{Type: CmdPlugins, Text: rest}

	// BL220-G8 — template lifecycle.
	case lower == "templates" || strings.HasPrefix(lower, "templates "):
		rest := ""
		if lower != "templates" {
			rest = strings.TrimSpace(text[len("templates "):])
		}
		return Command{Type: CmdTemplates, Text: rest}

	// BL220-G17 — routing rules.
	case lower == "routing" || strings.HasPrefix(lower, "routing "):
		rest := ""
		if lower != "routing" {
			rest = strings.TrimSpace(text[len("routing "):])
		}
		return Command{Type: CmdRouting, Text: rest}

	// BL331 parity — channel routing config.
	case lower == "channel-routing" || strings.HasPrefix(lower, "channel-routing "):
		rest := ""
		if lower != "channel-routing" {
			rest = strings.TrimSpace(text[len("channel-routing "):])
		}
		return Command{Type: CmdChannelRouting, Text: rest}

	// BL220-G9 — device alias management.
	case lower == "device-alias" || strings.HasPrefix(lower, "device-alias "):
		rest := ""
		if lower != "device-alias" {
			rest = strings.TrimSpace(text[len("device-alias "):])
		}
		return Command{Type: CmdDeviceAlias, Text: rest}

	// BL220-G24 — splash/branding info.
	case lower == "splash":
		return Command{Type: CmdSplash}

	// BL220-G11 — detection diagnostics.
	case lower == "detection" || strings.HasPrefix(lower, "detection "):
		return Command{Type: CmdDetection}

	// BL220-G16 — full observer surface.
	case lower == "observer" || strings.HasPrefix(lower, "observer "):
		rest := ""
		if lower != "observer" {
			rest = strings.TrimSpace(text[len("observer "):])
		}
		return Command{Type: CmdObserver, Text: rest}

	// BL220-G14 — analytics query.
	case lower == "analytics" || strings.HasPrefix(lower, "analytics "):
		rest := ""
		if lower != "analytics" {
			rest = strings.TrimSpace(text[len("analytics "):])
		}
		return Command{Type: CmdAnalytics, Text: rest}

	// BL219 — tooling artifact lifecycle.
	case lower == "tooling" || strings.HasPrefix(lower, "tooling "):
		rest := ""
		if lower != "tooling" {
			rest = strings.TrimSpace(text[len("tooling "):])
		}
		return Command{Type: CmdTooling, Text: rest}

	case lower == "secrets" || strings.HasPrefix(lower, "secrets "):
		rest := ""
		if lower != "secrets" {
			rest = strings.TrimSpace(text[len("secrets "):])
		}
		return Command{Type: CmdSecrets, Text: rest}

	case lower == "docs" || strings.HasPrefix(lower, "docs "):
		rest := ""
		if lower != "docs" {
			rest = strings.TrimSpace(text[len("docs "):])
		}
		return Command{Type: CmdDocs, Text: rest}

	case lower == "tailscale" || strings.HasPrefix(lower, "tailscale "):
		rest := ""
		if lower != "tailscale" {
			rest = strings.TrimSpace(text[len("tailscale "):])
		}
		return Command{Type: CmdTailscale, Text: rest}

	case lower == "skills" || strings.HasPrefix(lower, "skills "):
		rest := ""
		if lower != "skills" {
			rest = strings.TrimSpace(text[len("skills "):])
		}
		return Command{Type: CmdSkills, Text: rest}

	case lower == "identity" || strings.HasPrefix(lower, "identity "):
		rest := ""
		if lower != "identity" {
			rest = strings.TrimSpace(text[len("identity "):])
		}
		return Command{Type: CmdIdentity, Text: rest}

	case lower == "algorithm" || strings.HasPrefix(lower, "algorithm "):
		rest := ""
		if lower != "algorithm" {
			rest = strings.TrimSpace(text[len("algorithm "):])
		}
		return Command{Type: CmdAlgorithm, Text: rest}

	case lower == "evals" || strings.HasPrefix(lower, "evals "):
		rest := ""
		if lower != "evals" {
			rest = strings.TrimSpace(text[len("evals "):])
		}
		return Command{Type: CmdEvals, Text: rest}

	case lower == "council" || strings.HasPrefix(lower, "council "):
		rest := ""
		if lower != "council" {
			rest = strings.TrimSpace(text[len("council "):])
		}
		return Command{Type: CmdCouncil, Text: rest}

	case lower == "acme" || strings.HasPrefix(lower, "acme "): // BL397
		rest := ""
		if lower != "acme" {
			rest = strings.TrimSpace(text[len("acme "):])
		}
		return Command{Type: CmdAcme, Text: rest}

	case lower == "compute" || strings.HasPrefix(lower, "compute "):
		rest := ""
		if lower != "compute" {
			rest = strings.TrimSpace(text[len("compute "):])
		}
		return Command{Type: CmdCompute, Text: rest}

	case lower == "llm" || strings.HasPrefix(lower, "llm "):
		rest := ""
		if lower != "llm" {
			rest = strings.TrimSpace(text[len("llm "):])
		}
		return Command{Type: CmdLLM, Text: rest}

	case lower == "memory" || strings.HasPrefix(lower, "memory "):
		rest := ""
		if lower != "memory" {
			rest = strings.TrimSpace(text[len("memory "):])
		}
		return Command{Type: CmdMemory, Text: rest}

	case lower == "websearch" || strings.HasPrefix(lower, "websearch "):
		rest := ""
		if lower != "websearch" {
			rest = strings.TrimSpace(text[len("websearch "):])
		}
		return Command{Type: CmdWebSearch, Text: rest}

	case lower == "server" || strings.HasPrefix(lower, "server "):
		rest := ""
		if lower != "server" {
			rest = strings.TrimSpace(text[len("server "):])
		}
		return Command{Type: CmdServer, Text: rest}

	case lower == "federation" || strings.HasPrefix(lower, "federation "):
		rest := ""
		if lower != "federation" {
			rest = strings.TrimSpace(text[len("federation "):])
		}
		return Command{Type: CmdFederation, Text: rest}

	case lower == "exit_hook" || lower == "exit_hook list" || strings.HasPrefix(lower, "exit_hook "):
		return parseExitHookCommand(text)

	case lower == "queue" || lower == "queue list" || strings.HasPrefix(lower, "queue "):
		return parseQueueCommand(text)

	case lower == "discussion_sub" || lower == "discussion_sub list" || strings.HasPrefix(lower, "discussion_sub "):
		return parseDiscussionSubCommand(text)

	case lower == "result" || lower == "result list" || strings.HasPrefix(lower, "result "):
		return parseResultStoreCommand(text)

	default:
		return Command{Type: CmdUnknown}
	}
}

// parseExitHookCommand parses an exit_hook command.
// Formats:
//
//	exit_hook list
//	exit_hook add name=<n> action=restart [cooldown=<sec>]
//	exit_hook add name=<n> action=notify notify_session=<s> [message=<m>]
//	exit_hook delete id=<id>
//	exit_hook enable id=<id>
//	exit_hook disable id=<id>
func parseExitHookCommand(text string) Command {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return Command{Type: CmdExitHook, ExitHookVerb: "list"}
	}
	verb := strings.ToLower(parts[1])
	cmd := Command{Type: CmdExitHook, ExitHookVerb: verb}

	// Parse key=value pairs from remaining args
	params := make(map[string]string)
	for _, p := range parts[2:] {
		if idx := strings.Index(p, "="); idx > 0 {
			params[p[:idx]] = p[idx+1:]
		}
	}
	// For "message=" which may be multi-word, scan the original text
	if idx := strings.Index(text, "message="); idx >= 0 {
		val := text[idx+8:]
		for _, key := range []string{" name=", " action=", " notify_session=", " cooldown=", " id="} {
			if ki := strings.Index(val, key); ki >= 0 {
				val = val[:ki]
			}
		}
		params["message"] = strings.TrimSpace(val)
	}

	cmd.ExitHookID = params["id"]
	cmd.ExitHookName = params["name"]
	cmd.ExitHookAction = params["action"]
	cmd.ExitHookNotifySession = params["notify_session"]
	cmd.ExitHookMessage = params["message"]
	if cs, ok := params["cooldown"]; ok {
		n, _ := strconv.Atoi(cs)
		cmd.ExitHookCooldown = n
	}
	return cmd
}

// parseQueueCommand parses a queue command (BL357).
// Formats:
//
//	queue push role=<r> [payload=<json>]
//	queue claim role=<r> [claimed_by=<s>] [lease=<sec>]
//	queue complete id=<id> [result=<json>]
//	queue fail id=<id> error=<msg>
//	queue list [role=<r>] [state=<s>]
func parseQueueCommand(text string) Command {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return Command{Type: CmdQueue, QueueVerb: "list"}
	}
	verb := strings.ToLower(parts[1])
	cmd := Command{Type: CmdQueue, QueueVerb: verb}

	// Parse key=value pairs from remaining args.
	// Multi-word values (payload/result/error) are collected by scanning
	// for the key= prefix in the original text.
	params := make(map[string]string)
	for _, p := range parts[2:] {
		if idx := strings.Index(p, "="); idx > 0 {
			params[p[:idx]] = p[idx+1:]
		}
	}
	// Multi-word extraction for "error=", "payload=", "result=".
	for _, key := range []string{"payload", "result", "error"} {
		marker := " " + key + "="
		if idx := strings.Index(text, marker); idx >= 0 {
			val := text[idx+len(marker):]
			// Trim at the next key= boundary.
			for _, other := range []string{" role=", " claimed_by=", " lease=", " id=", " state=", " payload=", " result=", " error="} {
				if ki := strings.Index(val, other); ki >= 0 {
					val = val[:ki]
				}
			}
			params[key] = strings.TrimSpace(val)
		}
	}

	cmd.QueueRole = params["role"]
	cmd.QueueID = params["id"]
	cmd.QueuePayload = params["payload"]
	cmd.QueueClaimedBy = params["claimed_by"]
	cmd.QueueResult = params["result"]
	cmd.QueueError = params["error"]
	cmd.QueueState = params["state"]
	if ls, ok := params["lease"]; ok {
		n, _ := strconv.Atoi(ls)
		cmd.QueueLeaseSeconds = n
	}
	return cmd
}

// parseDiscussionSubCommand parses a discussion_sub command (BL358).
// Formats:
//
//	discussion_sub subscribe discussion_id=<id> session_name=<name>
//	discussion_sub unsubscribe discussion_id=<id> session_name=<name>
//	discussion_sub list
func parseDiscussionSubCommand(text string) Command {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return Command{Type: CmdDiscussionSub, DiscussionSubVerb: "list"}
	}
	verb := strings.ToLower(parts[1])
	cmd := Command{Type: CmdDiscussionSub, DiscussionSubVerb: verb}

	// Parse key=value pairs.
	params := make(map[string]string)
	for _, p := range parts[2:] {
		if idx := strings.Index(p, "="); idx > 0 {
			params[p[:idx]] = p[idx+1:]
		}
	}
	cmd.DiscussionSubDiscussionID = params["discussion_id"]
	cmd.DiscussionSubSessionName = params["session_name"]
	return cmd
}

// parseResultStoreCommand parses a result command (BL360).
// Formats:
//
//	result put name=<n> payload=<json> [ttl=<sec>]
//	result get name=<n>
//	result list [prefix=<p>]
//	result delete name=<n>
func parseResultStoreCommand(text string) Command {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return Command{Type: CmdResultStore, ResultVerb: "list"}
	}
	verb := strings.ToLower(parts[1])
	cmd := Command{Type: CmdResultStore, ResultVerb: verb}

	// Parse key=value pairs from remaining args.
	params := make(map[string]string)
	for _, p := range parts[2:] {
		if idx := strings.Index(p, "="); idx > 0 {
			params[p[:idx]] = p[idx+1:]
		}
	}
	// Multi-word extraction for "payload=".
	marker := " payload="
	if idx := strings.Index(text, marker); idx >= 0 {
		val := text[idx+len(marker):]
		for _, other := range []string{" name=", " ttl=", " prefix="} {
			if ki := strings.Index(val, other); ki >= 0 {
				val = val[:ki]
			}
		}
		params["payload"] = strings.TrimSpace(val)
	}

	cmd.ResultName = params["name"]
	cmd.ResultPayload = params["payload"]
	cmd.ResultPrefix = params["prefix"]
	if ttl, ok := params["ttl"]; ok {
		n, _ := strconv.Atoi(ttl)
		cmd.ResultTTL = n
	}
	return cmd
}

// parseScheduleResultsCommand parses a schedule-results command (read-only
// list + per-schedule history of scheduled jobs' structured results).
// Formats:
//
//	schedule-results
//	schedule-results list
//	schedule-results <name>
//	schedule-results history <name>
func parseScheduleResultsCommand(text string) Command {
	parts := strings.Fields(text)
	if len(parts) < 2 {
		return Command{Type: CmdScheduleResults, ScheduleResultsVerb: "list"}
	}
	verb := strings.ToLower(parts[1])
	if verb == "list" {
		return Command{Type: CmdScheduleResults, ScheduleResultsVerb: "list"}
	}
	// Any other first token starts the schedule name. "history" is accepted
	// as an alias so it reads naturally next to the CLI
	// `datawatch schedule-results history <name>`.
	if verb == "history" && len(parts) > 2 {
		return Command{Type: CmdScheduleResults, ScheduleResultsVerb: "history", ScheduleResultsName: strings.Join(parts[2:], " ")}
	}
	return Command{Type: CmdScheduleResults, ScheduleResultsVerb: "history", ScheduleResultsName: strings.TrimSpace(text[len("schedule-results"):])}
}

// HelpText returns the help message sent back to the messaging backend.
func HelpText(hostname string) string {
	return fmt.Sprintf(`[%s] datawatch commands:
new: <task>                     start session in default project dir
new: /path/to/project: <task>   start session in specific directory
list [--active|--inactive|--all] [tag=<axis:value>] [tag_match=any|all] list sessions (default: all)
sessions groups [axis] [tag-prefix]  per-group count summary (axis: tag, state, node, project, automaton; prefix narrows the tag axis)
status <id>                     recent output from session
send <id>: <msg>                send input to waiting session
kill <id>                       terminate session
priority <id> <n>               set a session's capacity-queue priority (integer, default 0)
tail <id> [n]                   last N lines of output (default 20)
attach <id>                     get tmux attach command
history <id>                    git log of session tracking folder
schedule <id>: <when> <cmd>     schedule a command (when: now, HH:MM, or cancel <schedID>)
schedule session_name=<n> command=<cmd> [cron=<expr>] [name=<sched-name>] [at=<HH:MM>]
schedule spawn task=<t> [dir=<d>] [backend=<b>] [cron=<c>] [name=<n>]
schedule list                   every pending and failed schedule with next fire, last result and re-arm state
schedule cancel id=<id>|name=<sched-name>
schedule-results               last status + summary per scheduled job
filter list | filter disable <id>  output filters; marks the ones that type into sessions
schedule-results list           same as above
schedule-results <name>         recent results history for one schedule
alerts [n|system]               show last N alerts or system-only alerts
stats                           show system statistics (CPU, memory, disk, sessions)
capacity                        show Automata capacity pools, holders and wait queue
capacity admission <backend> [node] [model]  would a start be admitted now, queued or moved elsewhere (changes nothing)
progress [automation=<id>] [project=<id>] [automaton=<id>] [group=<project|automation|automaton>] [tag=<id>] [since=<date>] [until=<date>]  Automata progress: counts, rates, work left, completion range, totals by group
progress trend [days]           how the completion range moved over the saved daily snapshots
timeline [project=<dir>] [automaton=<id>] [stage=<id>] [kind=<kind>] [tag=<id>]  the Automata timeline: counts, blocked, projected finish
configure <key>=<value>         set a config value (e.g. session.console_cols=120)
configure list                  show common configurable settings
configure platform_context enabled on|off   turn the platform context on or off
configure platform_context note <text>      set the platform context note
setup <service>                 configure a backend (telegram/discord/.../llm/session/mcp)
version / about                 show datawatch version and info
restart [force]                 restart the datawatch daemon; refused with the Automata interruption report while work runs unless force is given (docs/howto/restart-with-work-running.md)
update check                    check for available updates
copy [id]                       get last LLM response (default: most recent session)
prompt [id]                     get last user prompt sent to a session
remember: <text>                save a memory for the current project
recall: <query>                 semantic search across memories
memory pin <id> [on|off]        pin/unpin a memory in L1 wake-up bundle
memory sweep [apply [days]]     similarity-stale eviction (dry-run by default)
memory spellcheck <text>        Levenshtein-based spelling suggestions
memory extract <text>           heuristic SVO triple extraction
memory schema                   show schema_version applied to the store
reload [subsystem]              hot-reload config or a specific subsystem (config|filters|memory)
memories [n]                    list recent memories (default 10)
forget <id>                     delete a memory by ID
learnings [search: <query>]     list or search task learnings
memories reindex                re-embed all memories after model change
memories tunnels                show cross-project room connections
kg query <entity>               knowledge graph — query entity relationships
kg add <subj> <pred> <obj>      add a relationship triple
kg timeline <entity>            chronological entity history
kg stats                        knowledge graph statistics
research: <query>               deep search across all sessions, memories, and KG
pipeline: t1 -> t2 -> t3        chain tasks in a pipeline
pipeline status [id]             show pipeline status
pipeline cancel <id>             cancel a pipeline
profile project list            list project profiles
profile cluster list            list cluster profiles
profile <kind> show <name>      show a profile (kind: project|cluster)
profile <kind> smoke <name>     run profile validation smoke test
project policy <name> [automaton]  effective project policy with per-setting sources
automaton project <id> <name|clear>  link an Automaton to a configured project (clear removes the link)
automaton project-backfill [apply]  report which unlinked Automata belong to the datawatch project; apply writes the links
project show <name>             project record (dir, owner, repository, branch, ...)
project plans <name>            ordered plan list of the project (arcs is the deprecated old name)
project set <name> <field> <value>  set one record field (owner, repository, default_branch, description, default_backend, major_trigger, weekly_share, branch_retention_days)
project progress <name>         roll-up: tasks, points and throughput, total and per plan
project timeline <name> [focus=<automation>] [level=...]  start, end and status of each plan, Automaton and task, with dependencies and Automaton chain edges
agent list                      list active agent workers
agent spawn <proj> <cluster> [task]   spawn a new agent
agent show <id>                 show agent detail
agent logs <id>                 tail agent container logs
agent kill <id>                 terminate an agent
bind <session-id> <agent-id>    bind a session to a worker agent (use - to unbind)
question list                   open operator questions
question show <id>              a question, its options with trade-offs, and its answer
%s
question quality                effective question quality policy
help                            show this help

— v3.7.x parity (Sx2) —
cost [<full_id>]                 token+USD rollup (or per-session)
cost report [group_by=<g>] [since=<t>] [until=<t>]   grouped cost report (report engine: group_by automaton|automation|backend|release|week; bundled-plan rows show the API-equivalent estimate, usage points and share of the monthly price)
cost charts [group_by=<g>] [window=<d>]   combined usage report: cost over time, tool usage, retries and failures (group_by automaton|project|model|automation; window 36h, 7d, 2w)
trace session <id> | trace automaton <id> [tool=<t>] [backend=<b>] [kind=<k>] [errors=true] [limit=<n>]   trace events and roll-up of a session or an Automaton
trace rollup [dimension=<d>] [key=<k>] | trace coverage [backend=<b>]   trace roll-ups and how much of each backend the trace covers
cooldown                         show global rate-limit cooldown
cooldown set <seconds> [reason]  pause new sessions for N seconds
cooldown clear                   clear active cooldown
pause <reason…> [project=<p>] [peers=all|a,b]  pause new work (all, or one project); running tasks finish
pause status [peers]             show the pause state (global and per project), and each peer's own with peers
resume [all] [project=<p>] [peers=all|a,b]  resume the global pause, one project, or every pause; only the operator can resume
delivery                         show the delivery check's report: unfinished and undelivered work (report only, blocks nothing)
delivery check                   run the delivery check now and show the report
delivery ack <key…>|backlog      mark listed entries as seen; they stay listed
delivery accept <key…>|backlog|kind=<k> reason=<code> until=<date>  let entries wait until a review date at most 30 days ahead (a plain date means the end of that day, UTC: at most 29 days after today)
delivery drop <key…>|backlog reason=<code>  close failed or backlog entries
delivery test                    send a test message on every message channel
request [list] [state=<s>] [kind=<k>] [role=<r>] [scope=<id>] [holder=<s>]  list requests (no content; only a proven one reads done)
request show <id> | request mine | request roles   one request, a session's own (a session only), or who holds which role
request create scope=<project> [kind=ask] [role=supervisor] [scope_kind=project] [key=<k>] [take_by=30m] [due=24h] ask=<words to the end>
request role give session=<id> scope=<id> [force=true reason=<code>] | request role release scope=<id>
request take|accept|report|decline <id>   the holder's calls: chat uses the daemon token, so these are refused
request reissue|drop <id> reason=<code> [repeat_ok=true] [words=<words to the end>]
request force <id> reason=<code> [to=<session>]   move a request off its holder; it may run twice
request accept-unproven <id> reason=<code> words=<words to the end>
request from-backlog <entry key> scope=<project> [ask=<words to the end>]
usage_backoff                    show per-backend usage back-off flags, the effective config (incl. the backoff_reserve_for_review and backoff_reserve_tokens_per_hour reserve settings) and the live reserve usage (reserve array), plus the patterns_version/patterns_stale/claude_cli_version drift guard
usage_backoff set <backend> <minutes> [reason …] [models=a,b]  hold autonomous dispatch to a backend (or only the named models of it)
usage_backoff clear [backend|all] [models=a,b]  clear one back-off, or all (default); models=a,b narrows the clear to those models of the named backend
usage_backoff recheck            record the rate-limit patterns and the claude tool version as rechecked
budget [status] [<llm>]          per-LLM dollar spend, ceiling, window end and rollover
usage                            account usage calculator: verdict, lanes, advice
usage advice [variant=V] [...]   advice with a per-call variant / policy override and a what-if lanes=N
usage reading <pct> [..]         store a typed weekly percent (optionally with a session percent; lanes=N is ignored)
usage extra <points>             set the bought extra credit
usage work <points|clear>        set or clear the typed remaining work
stale [<seconds>]                list stale running sessions
audit [actor=x action=y limit=N] query operator audit log
audit self-config [limit=N]      query self-config audit log: allowed + denied config-write attempts
dashboard console                operator console one-glance — questions, held/blocked, lanes, usage, CI/release
dashboard arc                    plan summary — stages, lanes, plan usage in points and tokens
dashboard work-map               work map of projects, Automata, tasks and sessions
dashboard lane-pulse [window]    lane busy/waiting/idle traces and burn panel (window like 6h)
dashboard series <name> [value]  lane-utilization, throughput-forecast, verifier-health, release-train, review-backlog, defects-per-day
autonomous archived-unmerged [carry-forward <id> [force]]   archived Automata whose branch still holds unmerged commits; carry-forward starts a new draft on the branch
autonomous event-log [kind=<k>] [project=<p>] [q=<text>] [limit=<1..10>] [before=<cursor>]   recent Automata events, newest first (time, kind, summary, next action)
autonomous event-kinds [group=<g>]   every event kind a subscription can match, by group (* wakes the supervisor by default)
autonomous hold <id> <reason words> [until=<value>] [condition=<words>]   put an Automaton on hold; until is a time, a date or a duration like 72h; quote a multi-word value
autonomous release-hold <id> [note]   release a hold; the Automaton returns to the status it had
autonomous held   the Held group: Automata on hold, with reason, condition and look-again line
autonomous held-migrate [dry_run=true] [id=<id>]... [reason=<words>]   list blocked or failed look-alikes, or hold the chosen ids (a real run needs id= and reason=)
packs [setting|install|accept|remove|inputs]  task and Automaton template packs; "packs" lists them
rest <METHOD> <PATH> [json]      raw REST passthrough (e.g. rest GET /api/templates)

— BL220 surface parity —
orchestrator [config|verdicts|get <id>|create <title> <proj>|plan <id>|run <id>|delete <id>]
plugins [get <name>|enable <name>|disable <name>|reload|test <name> <hook> [payload]]
plugin status <name>             one service plugin's state, mode, address, version, uptime, last check and open event
templates [get <name>|delete <name>]
routing [test <task>]            list routing rules or test backend selection
channel-routing [add <pattern> <peer>|delete <n>|clear]  channel→peer routing
device-alias [add <alias> <server>|delete <alias>]
observer [stats|config|envelopes [all-peers]|envelope <id>]
detection                        eBPF / system health snapshot
analytics [<range>]              session analytics (range: 7d|14d|30d|90d)
splash                           branding info (tagline, version, logo)
secrets [list|get <name>|set <name> <value>|delete <name>]
tailscale [status|nodes]         Tailscale k8s sidecar mesh status

— BL356 exit hooks —
exit_hook list                   list all crash/exit hooks
exit_hook add name=<n> action=restart [cooldown=<sec>]
exit_hook add name=<n> action=notify notify_session=<s> [message=<m>]
exit_hook delete id=<id>         delete a hook
exit_hook enable id=<id>         enable a hook
exit_hook disable id=<id>        disable a hook`, hostname, questionAnswerHelp)
}

// parseBudget parses the tail of "budget …": "status" (optional) followed by
// an optional LLM name. A bare name is accepted so "budget claude" works. An
// unrecognized verb keeps the verb "invalid" so the handler can answer with
// usage instead of guessing.
func parseBudget(rest string) Command {
	cmd := Command{Type: CmdBudget}
	fields := strings.Fields(rest)
	if len(fields) > 0 && strings.EqualFold(fields[0], "status") {
		fields = fields[1:]
	}
	if len(fields) > 1 {
		cmd.BudgetVerb = "invalid"
		return cmd
	}
	if len(fields) == 1 {
		cmd.BudgetLLM = fields[0]
	}
	return cmd
}

// usageKV parses the "key=value" tail tokens shared by the usage calculator's
// verbs. Recognized keys (case-insensitive, like the verbs): variant, policy,
// lanes, session, llm (a reading's paid LLM entry). A duplicate or unknown key, or an empty value, makes the
// form invalid; the result is nil so the caller can reject the form. Values
// pass through verbatim: lanes is validated only by the advice, because a
// reading ignores it.
func usageKV(tokens []string) (out map[string]string, ok bool) {
	out = make(map[string]string, len(tokens))
	for _, tok := range tokens {
		key, val, found := strings.Cut(tok, "=")
		if !found || val == "" {
			return nil, false
		}
		key = strings.ToLower(key)
		if _, dup := out[key]; dup {
			return nil, false
		}
		switch key {
		case "variant", "policy", "session", "lanes", "llm":
			out[key] = val
		default:
			return nil, false
		}
	}
	return out, true
}

func usageNumber(tok string) (float64, bool) {
	n, err := strconv.ParseFloat(tok, 64)
	return n, err == nil && n >= 0
}

// parseUsage parses the tail of "usage …" (the comm-channel section of the
// usage calculator design):
//
//	usage
//	usage advice [variant=V] [policy=P] [lanes=N]
//	usage reading <percent> [lanes=N] [session=N]
//	usage extra <points>
//	usage work <points|clear>
//	usage burn-guard
//
// An unrecognized verb or a malformed figure keeps the verb "invalid" so the
// handler can answer with the usage lines instead of guessing.
func parseUsage(rest string) Command {
	cmd := Command{Type: CmdUsage}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return cmd
	}
	switch strings.ToLower(fields[0]) {
	case "advice":
		cmd.UsageVerb = "advice"
		kv, ok := usageKV(fields[1:])
		if !ok {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		if _, present := kv["session"]; present {
			// session= belongs to the reading verb, not the advice.
			cmd.UsageVerb = "invalid"
			return cmd
		}
		cmd.UsageVariant = kv["variant"]
		cmd.UsagePolicy = kv["policy"]
		if v, present := kv["lanes"]; present {
			// The what-if lane count: zero is a valid what-if.
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				cmd.UsageVerb = "invalid"
				return cmd
			}
			cmd.UsageLanes = n
			cmd.UsageLanesSet = true
		}
		return cmd
	case "reading":
		if len(fields) < 2 {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		pct, ok := usageNumber(fields[1])
		if !ok {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		cmd.UsagePercent = pct
		// A lanes value on a reading is ignored, so it is never validated.
		kv, ok := usageKV(fields[2:])
		if !ok {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		sess, present := kv["session"]
		if present {
			s, ok := usageNumber(sess)
			if !ok {
				cmd.UsageVerb = "invalid"
				return cmd
			}
			cmd.UsageSession = &s
		}
		if llm, ok := kv["llm"]; ok {
			cmd.UsageLLM = strings.TrimSpace(llm)
			if cmd.UsageLLM == "" {
				cmd.UsageVerb = "invalid"
				return cmd
			}
		}
		cmd.UsageVerb = "reading"
		return cmd
	case "burn-guard", "burnguard":
		// Mirrors the guard's status; takes no arguments.
		cmd.UsageVerb = "burn-guard"
		if len(fields) > 1 {
			cmd.UsageVerb = "invalid"
		}
		return cmd
	case "extra", "work":
		cmd.UsageVerb = strings.ToLower(fields[0])
		if len(fields) < 2 {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		if len(fields) > 2 {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		if strings.EqualFold(fields[1], "clear") {
			if cmd.UsageVerb != "work" {
				cmd.UsageVerb = "invalid"
			}
			cmd.UsageClear = true
			return cmd
		}
		points, ok := usageNumber(fields[1])
		if !ok {
			cmd.UsageVerb = "invalid"
			return cmd
		}
		cmd.UsagePoints = points
		return cmd
	default:
		cmd.UsageVerb = "invalid"
		return cmd
	}
}

// parseUsageBackoff parses the tail of "usage_backoff …":
//
//	status
//	set <backend> <minutes|RFC3339-until> [reason words…]
//	clear [backend|all]
//	recheck
//
// An unrecognized verb or a set without a usable deadline keeps the verb and
// leaves the deadline fields zero, so the handler can answer with usage
// instead of guessing.
// pauseOption reads one project= or peers= word; ok is false for any other
// word. peers=all sets allPeers, peers=a,b lists names.
func pauseOption(c *Command, field string) bool {
	lower := strings.ToLower(field)
	switch {
	case strings.HasPrefix(lower, "project="):
		c.PauseProject = strings.TrimSpace(field[len("project="):])
		return true
	case strings.HasPrefix(lower, "peers="):
		v := strings.TrimSpace(field[len("peers="):])
		if strings.EqualFold(v, "all") {
			c.PauseAllPeers = true
			return true
		}
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				c.PausePeers = append(c.PausePeers, p)
			}
		}
		return true
	}
	return false
}

// parsePause reads "pause [project=<p>] [peers=all|a,b] <reason…>" and
// "pause status". A bare "pause" or "pause peers" shows the state.
func parsePause(rest string) Command {
	cmd := Command{Type: CmdPause, PauseVerb: "set"}
	fields := strings.Fields(rest)
	if len(fields) == 0 || (len(fields) == 1 && (strings.EqualFold(fields[0], "status") || strings.EqualFold(fields[0], "peers"))) {
		cmd.PauseVerb = "status"
		cmd.PauseAllPeers = len(fields) == 1 && strings.EqualFold(fields[0], "peers")
		return cmd
	}
	var reason []string
	for _, f := range fields {
		if !pauseOption(&cmd, f) {
			reason = append(reason, f)
		}
	}
	cmd.PauseReason = strings.Join(reason, " ")
	return cmd
}

// parseResume reads "resume [all] [project=<p>] [peers=all|a,b]".
func parseResume(rest string) Command {
	cmd := Command{Type: CmdResume}
	for _, f := range strings.Fields(rest) {
		if strings.EqualFold(f, "all") {
			cmd.PauseAll = true
			continue
		}
		pauseOption(&cmd, f)
	}
	return cmd
}

func parseUsageBackoff(rest string) Command {
	cmd := Command{Type: CmdUsageBackoff, UsageBackoffVerb: "status"}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return cmd
	}
	switch strings.ToLower(fields[0]) {
	case "status":
		return cmd
	case "recheck":
		cmd.UsageBackoffVerb = "recheck"
		return cmd
	case "clear":
		cmd.UsageBackoffVerb = "clear"
		if len(fields) > 1 && !strings.EqualFold(fields[1], "all") {
			cmd.UsageBackoffBackend = fields[1]
		}
		if len(fields) > 2 {
			for _, f := range fields[2:] {
				if m, ok := parseUsageBackoffModels(f); ok {
					if m == nil {
						cmd.UsageBackoffVerb = "invalid"
						return cmd
					}
					cmd.UsageBackoffModels = m
				}
			}
		}
		return cmd
	case "set":
		cmd.UsageBackoffVerb = "set"
		if len(fields) > 1 {
			cmd.UsageBackoffBackend = fields[1]
		}
		if len(fields) > 2 {
			if n, err := strconv.Atoi(fields[2]); err == nil {
				cmd.UsageBackoffMinutes = n
			} else if _, perr := time.Parse(time.RFC3339, fields[2]); perr == nil {
				cmd.UsageBackoffUntil = fields[2]
			}
		}
		if len(fields) > 3 {
			var reasonWords []string
			for _, f := range fields[3:] {
				if m, ok := parseUsageBackoffModels(f); ok {
					if m == nil {
						cmd.UsageBackoffVerb = "invalid"
						return cmd
					}
					cmd.UsageBackoffModels = m
					continue
				}
				reasonWords = append(reasonWords, f)
			}
			cmd.UsageBackoffReason = strings.Join(reasonWords, " ")
		}
		return cmd
	}
	cmd.UsageBackoffVerb = "invalid"
	return cmd
}

// parseUsageBackoffModels recognizes a "models=a,b" tail token. ok is false
// for a plain word; ok is true and models nil when the parameter was given
// with no usable names (an operator error the handler turns into usage);
// otherwise models is the trimmed, non-empty name list.
func parseUsageBackoffModels(field string) (models []string, ok bool) {
	if !strings.HasPrefix(field, "models=") {
		return nil, false
	}
	for _, p := range strings.Split(strings.TrimPrefix(field, "models="), ",") {
		if p = strings.TrimSpace(p); p != "" {
			models = append(models, p)
		}
	}
	return models, true
}

// handleDashboardConsole is the operator console one-glance over chat: the
// same five sections and the identical data as GET /api/dashboard/console
// (open questions, held/blocked sessions, lanes, usage, CI/release), sent
// back as one summary line. Sections the operator switched off in
// dashboard.console.* show as off with the endpoint's reason.
func (r *Router) handleDashboardConsole() {
	body, err := r.commGet("/api/dashboard/console", nil)
	if err != nil {
		// 503 when dashboard.console.enabled=false — the daemon's body says
		// exactly which key to flip.
		r.reply("dashboard console failed", err.Error())
		return
	}
	line, err := dashboardConsoleOneLiner(body)
	if err != nil {
		r.reply("dashboard console failed", err.Error())
		return
	}
	r.reply("dashboard console:", line)
}

// handleDashboardArc is the arc summary over chat: the same data as
// GET /api/dashboard/arc (stages, blocked stage, lanes, plan usage in
// points and tokens), sent back as one summary line. No dollars.
func (r *Router) handleDashboardArc() {
	body, err := r.commGet("/api/dashboard/arc", nil)
	if err != nil {
		r.reply("dashboard arc failed", err.Error())
		return
	}
	line, err := dashboardArcOneLiner(body)
	if err != nil {
		r.reply("dashboard arc failed", err.Error())
		return
	}
	r.reply("dashboard arc:", line)
}

func dashboardArcOneLiner(body string) (string, error) {
	var a struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
		Arc       struct {
			Name   string `json:"name"`
			Stages []struct {
				Stage   string  `json:"stage"`
				Total   int     `json:"total"`
				Done    int     `json:"done"`
				Running int     `json:"running"`
				Blocked int     `json:"blocked"`
				Percent float64 `json:"percent"`
			} `json:"stages"`
			BlockedStage *struct {
				Stage  string `json:"stage"`
				Reason string `json:"reason"`
			} `json:"blocked_stage"`
		} `json:"arc"`
		Lanes struct {
			Available bool `json:"available"`
			Lanes     []struct {
				Kind     string `json:"kind"`
				InFlight int    `json:"in_flight"`
				Cap      int    `json:"cap"`
			} `json:"lanes"`
		} `json:"lanes"`
		Usage struct {
			Available bool `json:"available"`
			Points    *struct {
				Used      float64 `json:"used"`
				Allowance float64 `json:"allowance"`
				Percent   float64 `json:"percent"`
			} `json:"points"`
			Tokens *struct {
				Total int64 `json:"total"`
			} `json:"tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		return "", err
	}
	if !a.Available {
		return "plan off (" + a.Reason + ")", nil
	}
	parts := []string{}
	if a.Arc.Name != "" {
		parts = append(parts, "plan "+a.Arc.Name)
	}
	for _, s := range a.Arc.Stages {
		parts = append(parts, fmt.Sprintf("%s %d/%d done (%.1f%%), %d running, %d blocked", s.Stage, s.Done, s.Total, s.Percent, s.Running, s.Blocked))
	}
	if a.Arc.BlockedStage != nil {
		parts = append(parts, "blocked: "+a.Arc.BlockedStage.Reason)
	}
	for _, l := range a.Lanes.Lanes {
		parts = append(parts, fmt.Sprintf("%s lane %d/%d", l.Kind, l.InFlight, l.Cap))
	}
	if a.Usage.Points != nil {
		parts = append(parts, fmt.Sprintf("%.1f of %.1f points (%.1f%%)", a.Usage.Points.Used, a.Usage.Points.Allowance, a.Usage.Points.Percent))
	}
	if a.Usage.Tokens != nil {
		parts = append(parts, fmt.Sprintf("%d tokens", a.Usage.Tokens.Total))
	}
	return strings.Join(parts, " | "), nil
}

// dashboardConsoleSectionIDs is the endpoint's canonical section order.
var dashboardConsoleSectionIDs = []string{"questions_waiting", "held_blocked", "lanes", "usage", "ci_release"}

func dashboardConsoleOneLiner(body string) (string, error) {
	var c struct {
		Sections map[string]struct {
			Available bool   `json:"available"`
			Count     int    `json:"count"`
			Summary   string `json:"summary"`
		} `json:"sections"`
	}
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		return "", err
	}
	parts := make([]string, 0, len(dashboardConsoleSectionIDs))
	for _, id := range dashboardConsoleSectionIDs {
		s := c.Sections[id]
		if !s.Available {
			parts = append(parts, id+" off ("+s.Summary+")")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %d — %s", id, s.Count, s.Summary))
	}
	return strings.Join(parts, " | "), nil
}

// platformContextConfigure is a parsed "platform_context ..." configure verb.
type platformContextConfigure struct {
	Key   string // config key: platform_context.enabled or platform_context.note
	Value string // value handed to the config set path
	Err   string // usage message when the verb is malformed
}

const platformContextUsage = "Usage: configure platform_context enabled on|off, or configure platform_context note <text>"

// parsePlatformContextConfigure parses the configure text "platform_context
// enabled on|off" and "platform_context note <text>". ok is false when the text
// is not a platform_context verb at all (so key=value forms fall through);
// a malformed verb returns ok true with Err set.
func parsePlatformContextConfigure(text string) (platformContextConfigure, bool) {
	f := strings.Fields(text)
	if len(f) == 0 || !strings.EqualFold(f[0], "platform_context") {
		return platformContextConfigure{}, false
	}
	if len(f) < 2 {
		return platformContextConfigure{Err: platformContextUsage}, true
	}
	switch strings.ToLower(f[1]) {
	case "enabled":
		if len(f) != 3 {
			return platformContextConfigure{Err: platformContextUsage}, true
		}
		switch strings.ToLower(f[2]) {
		case "on":
			return platformContextConfigure{Key: "platform_context.enabled", Value: "true"}, true
		case "off":
			return platformContextConfigure{Key: "platform_context.enabled", Value: "false"}, true
		}
		return platformContextConfigure{Err: platformContextUsage}, true
	case "note":
		note := strings.TrimSpace(text[strings.Index(strings.ToLower(text), "note")+len("note"):])
		if len(note) > config.PlatformContextNoteMaxLen {
			return platformContextConfigure{Err: fmt.Sprintf("platform_context note is too long (%d bytes, max %d).", len(note), config.PlatformContextNoteMaxLen)}, true
		}
		return platformContextConfigure{Key: "platform_context.note", Value: note}, true
	}
	return platformContextConfigure{Err: platformContextUsage}, true
}
