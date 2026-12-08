package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/ops"
)

func chatDefinition(id, verb, restField, method string, input any) ops.Definition {
	offered, elsewhere := ops.Offer{Offered: true}, ops.Offer{Reason: "not part of this test"}
	return ops.Definition{
		ID:     id,
		Input:  reflect.TypeOf(input),
		Output: reflect.TypeOf(map[string]any{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: method, Path: "/api/pause"},
			Chat: ops.ChatName{Verb: verb, RestField: restField, Reply: ops.Reply{Form: ops.ReplyTitleBody, Title: verb}},
		},
		Permission: "pause:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{REST: offered, Chat: offered, MCP: elsewhere, CLI: elsewhere, OpenAPI: elsewhere,
			WebApp: ops.WebApp{Reason: "not part of this test"}},
	}
}

// Source: design of the operation definition (piece 58), chat commands: the rest of the line fills one field, key=value the others.
func TestRegistryVerbIsParsedBeforeTheSwitch(t *testing.T) {
	others := []string{"resume all", "paused", "list", "status abc1", "new: pause the build"}
	var before []Command
	for _, text := range others {
		before = append(before, Parse(text))
	}

	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	chatOps = opsRegistry(
		chatDefinition("pause.set", "pause", "reason", http.MethodPost, struct {
			Reason  string   `json:"reason"`
			Project string   `json:"project,omitempty"`
			Peers   []string `json:"peers,omitempty"`
		}{}),
		chatDefinition("pause.status", "pause status", "", http.MethodGet, struct {
			Peers bool `json:"peers,omitempty"`
		}{}),
	)

	for text, want := range map[string]Command{
		"PAUSE project=web peers=a,b reviewing  the plan": {Type: CmdOperation, Text: "pause", RestMethod: "POST", RestPath: "/api/pause",
			RestBody: `{"peers":["a","b"],"project":"web","reason":"reviewing the plan"}`},
		"pause  status":           {Type: CmdOperation, Text: "pause status", RestMethod: "GET", RestPath: "/api/pause"},
		"pause status peers=true": {Type: CmdOperation, Text: "pause status", RestMethod: "GET", RestPath: "/api/pause?peers=true"},
		"pause status of the release": {Type: CmdOperation, Text: "pause", RestMethod: "POST", RestPath: "/api/pause",
			RestBody: `{"reason":"status of the release"}`},
	} {
		if got := Parse(text); !reflect.DeepEqual(got, want) {
			t.Errorf("Parse(%q) = %+v, want %+v", text, got, want)
		}
	}
	for i, text := range others {
		if got := Parse(text); !reflect.DeepEqual(got, before[i]) {
			t.Errorf("Parse(%q) changed to %+v, was %+v", text, got, before[i])
		}
	}

	var sent []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		_, _ = w.Write([]byte(`{"paused":true}`))
	}))
	defer web.Close()
	reply := strings.Join(loopbackRouter(t, web).HandleTestMessage("pause freeze"), "\n")
	if !strings.HasSuffix(reply, "] pause\n{\"paused\":true}") {
		t.Errorf("reply = %q, want the title and the body", reply)
	}
	if want := []string{`POST /api/pause {"reason":"freeze"}`}; !slices.Equal(sent, want) {
		t.Errorf("sent = %v, want %v", sent, want)
	}
}
