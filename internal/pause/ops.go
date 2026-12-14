package pause

import (
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/dmz006/datawatch/internal/ops"
)

// a body may carry an actor label too; it is read but not offered as an input
type SetInput struct {
	Scope    string   `json:"scope" required:"true" desc:"global or project"`
	Reason   string   `json:"reason" required:"true" desc:"Why work is paused (recorded in the audit log)"`
	Project  string   `json:"project,omitempty" desc:"Project name or directory (required for scope project)"`
	AllPeers bool     `json:"all_peers,omitempty" desc:"Also send the pause to every federation peer"`
	Peers    []string `json:"peers,omitempty" desc:"Also send the pause to these federation peers"`

	claimedActor string
}

// ClaimedActor is the surface label the body gave, which only the operator's own credential may use.
func (in SetInput) ClaimedActor() string { return in.claimedActor }

func (in *SetInput) UnmarshalJSON(body []byte) error {
	type fields SetInput
	wire := struct {
		fields
		Actor string `json:"actor"`
	}{}
	if err := json.Unmarshal(body, &wire); err != nil {
		return err
	}
	*in = SetInput(wire.fields)
	in.claimedActor = wire.Actor
	return nil
}

// StatusInput is what pause.status takes.
type StatusInput struct {
	Peers bool `json:"peers,omitempty" desc:"Also read every federation peer's own pause state"`
}

// ResumeInput is what pause.resume takes. A body may carry an actor label too; it is read but not offered as an input.
type ResumeInput struct {
	Scope    string   `json:"scope,omitempty" desc:"global or project (omit with all=true)"`
	Project  string   `json:"project,omitempty" desc:"Project name or directory (for scope project)"`
	All      bool     `json:"all,omitempty" desc:"Clear every pause, global and per project"`
	Note     string   `json:"note,omitempty" desc:"Optional note recorded in the audit log"`
	AllPeers bool     `json:"all_peers,omitempty" desc:"Also resume every federation peer"`
	Peers    []string `json:"peers,omitempty" desc:"Also resume these federation peers"`

	claimedActor string
}

// ClaimedActor is the surface label the body gave, which only the operator's own credential may use.
func (in ResumeInput) ClaimedActor() string { return in.claimedActor }

func (in *ResumeInput) UnmarshalJSON(body []byte) error {
	type fields ResumeInput
	wire := struct {
		fields
		Actor string `json:"actor"`
	}{}
	if err := json.Unmarshal(body, &wire); err != nil {
		return err
	}
	*in = ResumeInput(wire.fields)
	in.claimedActor = wire.Actor
	return nil
}

// a peer reports this same state back
type SetOutput struct {
	Paused   bool                  `json:"paused"`
	Global   *Entry                `json:"global,omitempty"`
	Projects []Entry               `json:"projects,omitempty"`
	Cleared  int                   `json:"cleared,omitempty"`
	Peers    map[string]PeerResult `json:"peers,omitempty"`
}

type PeerResult struct {
	OK    bool       `json:"ok"`
	Error string     `json:"error,omitempty"`
	State *SetOutput `json:"state,omitempty"`
}

const notProduced = "today's scope, actor and chat reading rules are not yet carried by the produced adapters"

func SetDefinition() ops.Definition {
	offered := ops.Offer{Offered: true}
	return ops.Definition{
		ID:          "pause.set",
		Summary:     "Pause new work",
		Description: "Pause new work (operator action). Scope global pauses everything; scope project pauses one project (a registered project name or a directory). Running tasks finish; nothing new is admitted or restarted until the operator resumes. A reason is required. Needs the pause:write capability, which is not in a session's default grant.",
		Examples:    []ops.Example{{Name: "freeze", Input: json.RawMessage(`{"scope":"global","reason":"release freeze"}`)}},
		Tags:        ops.Tags{Area: "pause", Role: "operator"},
		HowTo:       "docs/howto/pause-new-work.md",
		Input:       reflect.TypeOf(SetInput{}),
		Output:      reflect.TypeOf(SetOutput{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/pause"},
			MCP:  "pause_set",
		},
		Permission: "pause:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST:    offered,
			MCP:     offered,
			CLI:     ops.Offer{Reason: notProduced},
			Chat:    ops.Offer{Reason: notProduced},
			OpenAPI: ops.Offer{Reason: "the API description is still written by hand in two files"},
			WebApp:  ops.WebApp{Screen: "Header pause button, Pause"},
		},
	}
}

// StatusDefinition is the pause-status operation. Its handler is bound by the daemon, which owns the store.
func StatusDefinition() ops.Definition {
	offered := ops.Offer{Offered: true}
	return ops.Definition{
		ID:          "pause.status",
		Summary:     "Show whether new work is paused",
		Description: "Show whether new work is paused by the operator: the global pause (scope, reason, who, when) and every per-project pause. A pause stops new Automaton starts, restarts, new worker admissions and lane fill; work already running finishes, and schedules, tabs, history and reports stay up. With peers set, also lists each federation peer's own pause state.",
		Examples:    []ops.Example{{Name: "with peers", Input: json.RawMessage(`{"peers":true}`)}},
		Tags:        ops.Tags{Area: "pause", Role: "operator"},
		HowTo:       "docs/howto/pause-new-work.md",
		Input:       reflect.TypeOf(StatusInput{}),
		Output:      reflect.TypeOf(SetOutput{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodGet, Path: "/api/pause"},
			MCP:  "pause_status",
		},
		Permission: "pause:read",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST:    offered,
			MCP:     offered,
			CLI:     ops.Offer{Reason: notProduced},
			Chat:    ops.Offer{Reason: notProduced},
			OpenAPI: ops.Offer{Reason: "the API description is still written by hand in two files"},
			WebApp:  ops.WebApp{Screen: "Header pause button, Pause state"},
		},
	}
}

// ResumeDefinition is the pause-resume operation. Its handler is bound by the daemon, which owns the store.
func ResumeDefinition() ops.Definition {
	offered := ops.Offer{Offered: true}
	return ops.Definition{
		ID:          "pause.resume",
		Summary:     "Resume paused work",
		Description: "Resume paused work (operator action). Give scope (and project for a project pause), or all=true to clear the global pause and every project pause in one action. The daemon refuses this from a session-scoped credential or any actor that names a worker, watcher, supervisor or model: only the operator can resume.",
		Examples:    []ops.Example{{Name: "clear everything", Input: json.RawMessage(`{"all":true,"note":"freeze over"}`)}},
		Tags:        ops.Tags{Area: "pause", Role: "operator"},
		HowTo:       "docs/howto/pause-new-work.md",
		Input:       reflect.TypeOf(ResumeInput{}),
		Output:      reflect.TypeOf(SetOutput{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/pause/resume"},
			MCP:  "pause_resume",
		},
		Permission: "pause:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST:    offered,
			MCP:     offered,
			CLI:     ops.Offer{Reason: notProduced},
			Chat:    ops.Offer{Reason: notProduced},
			OpenAPI: ops.Offer{Reason: "the API description is still written by hand in two files"},
			WebApp:  ops.WebApp{Screen: "Header pause button, Resume"},
		},
	}
}

func Operations() []ops.Definition {
	return []ops.Definition{SetDefinition(), StatusDefinition(), ResumeDefinition()}
}
