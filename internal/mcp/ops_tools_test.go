package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

type producedInput struct {
	Scope    string   `json:"scope" required:"true" desc:"global or project"`
	AllPeers bool     `json:"all_peers,omitempty"`
	Peers    []string `json:"peers,omitempty"`
}

func producedPauseSet() ops.Definition {
	return ops.Definition{
		ID:          "pause.set",
		Description: "Pause new work.",
		Input:       reflect.TypeOf(producedInput{}),
		Names:       ops.Names{REST: ops.RESTName{Method: http.MethodPost, Path: "/api/pause"}, MCP: "pause_set"},
		Permission:  federation.CapPauseWrite,
		Surfaces:    ops.Surfaces{REST: ops.Offer{Offered: true}, MCP: ops.Offer{Offered: true}},
	}
}

func producedServer(t *testing.T, defs ...ops.Definition) (*Server, *[]string) {
	t.Helper()
	return producedServerAnswering(t, http.StatusOK, defs...)
}

func producedServerAnswering(t *testing.T, status int, defs ...ops.Definition) (*Server, *[]string) {
	t.Helper()
	calls := &[]string{}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*calls = append(*calls, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(web.Close)
	s := &Server{webPort: web.Listener.Addr().(*net.TCPAddr).Port, srv: server.NewMCPServer("test", "1")}
	s.addOpsTools(s.srv, func(h func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return h
	}, defs...)
	return s, calls
}

func peerContext(capability string) context.Context {
	return context.WithValue(context.Background(), mcpFedPeerKey,
		&multiserver.Entry{Name: "peer", Federated: true, Capabilities: []string{capability}})
}

func callProduced(t *testing.T, s *Server, ctx context.Context, name string, args map[string]any) (bool, string) {
	t.Helper()
	res, err := s.CallTool(ctx, name, args)
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	var text string
	for _, c := range res.Content {
		part, _ := c["text"].(string)
		text += part
	}
	return res.IsError, text
}

// Source: docs/howto/pause-new-work.md, "A federation peer needs `pause:write`".
func TestProducedToolRefusesAPeerWithoutTheCapability(t *testing.T) {
	s, calls := producedServer(t, producedPauseSet())
	args := map[string]any{"scope": "global", "peers": []any{"b"}, "undeclared": "x"}

	failed, text := callProduced(t, s, peerContext(federation.CapPauseRead), "pause_set", args)
	if !failed || !strings.Contains(text, "lacks capability: "+federation.CapPauseWrite) {
		t.Fatalf("peer without the capability: failed=%v text=%q", failed, text)
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused call reached the web API: %v", *calls)
	}

	failed, text = callProduced(t, s, peerContext(federation.CapPauseWrite), "pause_set", args)
	if failed || text != `{"ok":true}` {
		t.Fatalf("peer with the capability: failed=%v text=%q", failed, text)
	}
	want := []string{`POST /api/pause {"peers":["b"],"scope":"global"}`}
	if !slices.Equal(*calls, want) {
		t.Fatalf("loopback calls = %v, want %v", *calls, want)
	}
}

// Source: docs/howto/pause-new-work.md, "pausing or clearing needs `pause:write`".
func TestProducedToolPermissionMatchesTheToolTable(t *testing.T) {
	for _, def := range append(slices.Clone(producedOperations), producedPauseSet()) {
		if !def.Surfaces.MCP.Offered {
			continue
		}
		table := federation.MCPToolCap[def.Names.MCP]
		if def.Permission != table {
			t.Errorf("%s: definition says %q, the tool table says %q", def.Names.MCP, def.Permission, table)
		}
		s, _ := producedServer(t, def)
		if failed, text := callProduced(t, s, peerContext(table), def.Names.MCP, nil); failed {
			t.Errorf("%s refused a peer holding the table's capability: %s", def.Names.MCP, text)
		}
	}
}

// Source: design of the operation definition (piece 58): the input type is the one source of the tool parameters.
func TestProducedToolTakesItsParametersFromTheInput(t *testing.T) {
	read := producedPauseSet()
	read.Names = ops.Names{REST: ops.RESTName{Method: http.MethodGet, Path: "/api/pause"}, MCP: "pause_status"}
	hidden := producedPauseSet()
	hidden.Names, hidden.Surfaces.MCP = ops.Names{}, ops.Offer{Reason: "not for agents"}
	s, calls := producedServer(t, read, hidden)

	tools, err := s.ListTools()
	if err != nil || len(tools) != 1 || tools[0].Name != "pause_status" {
		t.Fatalf("tools = %+v, err %v, want only pause_status", tools, err)
	}
	for _, part := range []string{`"scope":{"description":"global or project","type":"string"}`, `"all_peers":{"type":"boolean"}`, `"peers":{"items":{"type":"string"},"type":"array"}`, `"required":["scope"]`} {
		if !strings.Contains(string(tools[0].InputSchema), part) {
			t.Errorf("schema lacks %s: %s", part, tools[0].InputSchema)
		}
	}

	callProduced(t, s, context.Background(), "pause_status", map[string]any{"all_peers": true, "peers": []any{"a", "b"}})
	want := []string{"GET /api/pause?all_peers=true&peers=a&peers=b"}
	if !slices.Equal(*calls, want) {
		t.Fatalf("loopback calls = %v, want %v", *calls, want)
	}
}

// Source: design of the operation definition (piece 58): the web API route is the one place the call is judged.
func TestProducedToolAnswersAnErrorWhenTheWebAPIRefuses(t *testing.T) {
	s, calls := producedServerAnswering(t, http.StatusBadRequest, producedPauseSet())
	failed, text := callProduced(t, s, context.Background(), "pause_set", map[string]any{"scope": ""})
	if !failed || !strings.Contains(text, "HTTP 400") {
		t.Fatalf("a refused web call: failed=%v text=%q", failed, text)
	}
	if len(*calls) != 1 {
		t.Fatalf("loopback calls = %v, want one", *calls)
	}
}

// Source: design of the operation definition (piece 58): the description is the description plus the examples.
func TestProducedToolDescriptionHasTheExamples(t *testing.T) {
	def := producedPauseSet()
	def.Examples = []ops.Example{{Name: "global", Input: json.RawMessage(`{"scope":"global"}`)}}
	tool := opsTool(def)
	want := "Pause new work.\nExample, global: {\"scope\":\"global\"}"
	if tool.Description != want {
		t.Fatalf("description = %q, want %q", tool.Description, want)
	}
}

type producedTypesInput struct {
	Count  int     `json:"count"`
	Ratio  float64 `json:"ratio"`
	Limit  *int    `json:"limit,omitempty"`
	NoTag  string
	Hidden string   `json:"-"`
	Tags   []string `json:"tags"`
}

// Source: design of the operation definition (piece 58): the input type is the one source of the tool parameters.
func TestProducedToolSchemaHasTheTypesAndNamesOfTheInput(t *testing.T) {
	def := producedPauseSet()
	def.Input = reflect.TypeOf(producedTypesInput{})
	raw, err := json.Marshal(opsTool(def).InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	schema := string(raw)
	for _, part := range []string{`"count":{"type":"integer"}`, `"ratio":{"type":"number"}`, `"limit":{"type":"integer"}`, `"NoTag":{"type":"string"}`} {
		if !strings.Contains(schema, part) {
			t.Errorf("schema lacks %s: %s", part, schema)
		}
	}
	if strings.Contains(schema, `"-":`) || strings.Contains(schema, "Hidden") {
		t.Errorf("a field tagged json:\"-\" is in the schema: %s", schema)
	}
}

// Source: design of the operation definition (piece 58): a definition with no web route cannot be called.
func TestProducedToolWithoutAWebRouteAnswersAnError(t *testing.T) {
	def := producedPauseSet()
	def.Names.REST = ops.RESTName{}
	def.Surfaces.REST = ops.Offer{}
	s, calls := producedServer(t, def)
	failed, text := callProduced(t, s, context.Background(), "pause_set", nil)
	if !failed || !strings.Contains(text, "no web API route") {
		t.Fatalf("no route: failed=%v text=%q", failed, text)
	}
	if len(*calls) != 0 {
		t.Fatalf("loopback calls = %v, want none", *calls)
	}
}
