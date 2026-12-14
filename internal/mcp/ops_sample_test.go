// Source: the operation definition design (piece 58) and its done check: one definition appears as an agent tool.
// Stand-ins: opstest.Registry and opstest.Route, not the daemon's wiring; B3-45's pause_test.go runs pause_set on New().

package mcp

import (
	"context"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/dmz006/datawatch/internal/ops/opstest"
)

func TestSampleOperationOnAgentTools(t *testing.T) {
	reg, err := opstest.Registry()
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(opstest.Route(reg))
	defer web.Close()
	def := opstest.Definition()
	s := &Server{webPort: web.Listener.Addr().(*net.TCPAddr).Port, srv: server.NewMCPServer("test", "1")}
	s.addOpsTools(s.srv, func(h func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error)) func(context.Context, mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return h
	}, def)

	tools, err := s.ListTools()
	if err != nil || len(tools) != 1 || tools[0].Name != def.Names.MCP {
		t.Fatalf("tools = %+v, err %v, want only %s", tools, err, def.Names.MCP)
	}
	for _, part := range []string{`"text":{"description":"Words to repeat","type":"string"}`, `"loud":{"description":"Repeat in capitals","type":"boolean"}`, `"tags":{"description":"Label to add to the reply","items":{"type":"string"},"type":"array"}`, `"required":["text"]`} {
		if !strings.Contains(string(tools[0].InputSchema), part) {
			t.Errorf("schema lacks %s: %s", part, tools[0].InputSchema)
		}
	}

	failed, text := callProduced(t, s, context.Background(), def.Names.MCP, map[string]any{"text": "hello", "loud": true, "tags": []any{"a", "b"}})
	if want := `{"echo":"HELLO","tags":["a","b"]}`; failed || text != want {
		t.Fatalf("call: failed=%v text=%q, want %s", failed, text, want)
	}
	if failed, text := callProduced(t, s, context.Background(), def.Names.MCP, map[string]any{"loud": true}); !failed || !strings.Contains(text, `"text" is required`) {
		t.Fatalf("missing required input: failed=%v text=%q", failed, text)
	}
	failed, text = callProduced(t, s, peerContext("pause:read"), def.Names.MCP, map[string]any{"text": "hello"})
	if !failed || !strings.Contains(text, "lacks capability: "+def.Permission) {
		t.Fatalf("peer without %s: failed=%v text=%q", def.Permission, failed, text)
	}
	if failed, text = callProduced(t, s, peerContext(def.Permission), def.Names.MCP, map[string]any{"text": "hello"}); failed {
		t.Fatalf("peer with %s: %s", def.Permission, text)
	}
}
