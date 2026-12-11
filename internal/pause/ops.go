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

// a peer reports this same state back
type SetOutput struct {
	Paused   bool                  `json:"paused"`
	Global   *Entry                `json:"global,omitempty"`
	Projects []Entry               `json:"projects,omitempty"`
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

func Operations() []ops.Definition { return []ops.Definition{SetDefinition()} }
