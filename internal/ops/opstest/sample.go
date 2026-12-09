// Package opstest holds one sample operation so that each surface's test can prove it is produced from the same definition.
package opstest

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/dmz006/datawatch/internal/ops"
)

type Input struct {
	Text string   `json:"text" required:"true" desc:"Words to repeat"`
	Loud bool     `json:"loud,omitempty" desc:"Repeat in capitals"`
	Tags []string `json:"tags,omitempty" cli:"tag" desc:"Label to add to the reply"`
}

type Output struct {
	Echo string   `json:"echo"`
	Tags []string `json:"tags,omitempty"`
}

// Definition is written out in full, as a real operation would be; it is offered on all four surfaces.
func Definition() ops.Definition {
	offered := ops.Offer{Offered: true}
	return ops.Definition{
		ID:          "sample.echo",
		Summary:     "Repeat some words",
		Description: "Repeats the words it is given, for tests only.",
		Examples:    []ops.Example{{Name: "shout", Input: []byte(`{"text":"hello","loud":true}`)}},
		Input:       reflect.TypeOf(Input{}),
		Output:      reflect.TypeOf(Output{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/sample/echo"},
			MCP:  "sample_echo",
			CLI:  ops.CLIName{Words: []string{"sample", "echo"}, Reply: ops.Reply{Form: ops.ReplyJSON}},
			Chat: ops.ChatName{Verb: "sample echo", RestField: "text", Reply: ops.Reply{Form: ops.ReplyTitleBody, Title: "sample echo"}},
		},
		Permission: "sample:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: offered, MCP: offered, CLI: offered, Chat: offered,
			OpenAPI: ops.Offer{Reason: "test only"},
			WebApp:  ops.WebApp{Reason: "test only"},
		},
	}
}

func Handle(_ context.Context, _ ops.Call, in any) (any, error) {
	given := in.(Input)
	echo := given.Text
	if given.Loud {
		echo = strings.ToUpper(echo)
	}
	return Output{Echo: echo, Tags: given.Tags}, nil
}

// Registry holds the sample with its handler and a gate that lets every caller through.
func Registry() (*ops.Registry, error) {
	reg := &ops.Registry{Gate: func(context.Context, ops.Call, ops.Definition) error { return nil }}
	if err := reg.Register(Definition()); err != nil {
		return nil, err
	}
	return reg, reg.Bind(Definition().ID, Handle)
}

// Route serves the sample's web API route from a registry, so that a surface test can send its call all the way to the handler.
func Route(reg *ops.Registry) http.Handler {
	def := Definition()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != def.Names.REST.Method || r.URL.Path != def.Names.REST.Path {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		out, err := reg.Call(r.Context(), def.ID, ops.Call{}, body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	})
}
