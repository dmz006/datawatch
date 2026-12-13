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

type OpsChatEmbedded struct{}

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
			Skipped string   `json:"-"`
			hidden  string
			OpsChatEmbedded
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
		"pause reason=urgent": {Type: CmdOperation, Text: "pause", RestMethod: "POST", RestPath: "/api/pause", RestBody: `{"reason":"reason=urgent"}`},
		"pause -=1 hidden=2 opschatembedded=3": {Type: CmdOperation, Text: "pause", RestMethod: "POST", RestPath: "/api/pause",
			RestBody: `{"reason":"-=1 hidden=2 opschatembedded=3"}`},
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

// Source: design of the operation definition (piece 58), chat commands: a failed route answers "<title> failed" with the error.
func TestOperationAnswersFailedWhenTheWebAPIRefuses(t *testing.T) {
	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	chatOps = opsRegistry(chatDefinition("pause.set", "pause", "reason", http.MethodPost, struct {
		Reason string `json:"reason"`
	}{}))
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "reason is required", http.StatusBadRequest)
	}))
	defer web.Close()
	reply := strings.Join(loopbackRouter(t, web).HandleTestMessage("pause now"), "\n")
	if !strings.Contains(reply, "pause failed") || !strings.Contains(reply, "reason is required") {
		t.Errorf("reply = %q, want %q with the error", reply, "pause failed")
	}
}

// Source: design of the operation definition (piece 58), chat commands: a definition not offered on chat has no verb.
func TestOperationNotOfferedOnChatIsNotParsed(t *testing.T) {
	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	def := chatDefinition("pause.set", "pause", "reason", http.MethodPost, struct {
		Reason string `json:"reason"`
	}{})
	def.Surfaces.Chat = ops.Offer{Reason: "not part of this test"}
	def.Names.Chat = ops.ChatName{}
	chatOps = opsRegistry(def)
	for _, text := range []string{"pause now", ""} {
		if got := Parse(text); got.Type == CmdOperation {
			t.Errorf("Parse(%q) = %+v, want no produced command", text, got)
		}
	}
}

// Source: design of the operation definition (piece 58), chat commands: input fields reach the body as the type the field has.
func TestOperationInputsKeepTheirTypes(t *testing.T) {
	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	chatOps = opsRegistry(chatDefinition("pause.set", "pause", "", http.MethodPost, struct {
		Hours    float64 `json:"hours,omitempty"`
		Strict   bool    `json:"strict,omitempty"`
		Limit    *int    `json:"limit,omitempty"`
		MaxHours float64 `json:"maxHours,omitempty"`
	}{}))
	for text, want := range map[string]string{
		"pause hours=1.5 strict=true limit=3": `{"hours":1.5,"limit":3,"strict":true}`,
		"pause hours=soon strict=maybe":       `{"hours":"soon","strict":"maybe"}`,
		"pause maxhours=2":                    `{"maxHours":2}`,
	} {
		if got := Parse(text); got.RestBody != want {
			t.Errorf("Parse(%q).RestBody = %s, want %s", text, got.RestBody, want)
		}
	}
}

// Source: design of the operation definition (piece 58), chat commands: a definition with no web route answers the failure reply.
func TestOperationWithNoWebRouteAnswersFailed(t *testing.T) {
	saved := chatOps
	t.Cleanup(func() { chatOps = saved })
	def := chatDefinition("pause.set", "pause", "reason", http.MethodPost, struct {
		Reason string `json:"reason"`
	}{})
	def.Names.REST = ops.RESTName{}
	def.Surfaces.REST = ops.Offer{Reason: "not part of this test"}
	chatOps = opsRegistry(def)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer web.Close()
	reply := strings.Join(loopbackRouter(t, web).HandleTestMessage("pause now"), "\n")
	if !strings.Contains(reply, "pause failed") || !strings.Contains(reply, "no web API route") {
		t.Errorf("reply = %q, want the no-route failure", reply)
	}
}

// Source: design of the operation definition (piece 58): a bad definition in the source stops the start.
func TestOpsRegistryPanicsOnABadDefinition(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("opsRegistry accepted a definition with no ID")
		}
	}()
	opsRegistry(ops.Definition{})
}
