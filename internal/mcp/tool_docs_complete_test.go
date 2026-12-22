package mcp

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: docs/howto/mcp-tools.md, the live tool catalogue at /api/mcp/docs.
func TestToolDocsListEveryRegisteredTool(t *testing.T) {
	dir := t.TempDir()
	mgr, err := session.NewManager("testhost", dir, "/bin/echo", 0)
	if err != nil {
		t.Fatal(err)
	}
	allowTestTemp(mgr)
	trackSessionManager(t, mgr)
	mgr.WithFakeTmux()
	s := New("testhost", mgr, &config.MCPConfig{Enabled: true}, dir, Options{Version: "test"})

	docs := map[string]ToolDoc{}
	var order []string
	for _, d := range s.ToolDocs() {
		order = append(order, d.Name)
		if d.Name == "" {
			t.Errorf("an entry has no name: %q", d.Description)
		}
		if _, ok := docs[d.Name]; ok {
			t.Errorf("%s is listed twice", d.Name)
		}
		docs[d.Name] = d
	}
	if !sort.StringsAreSorted(order) {
		t.Error("the entries are not in name order")
	}
	for _, name := range readNameLines(t, registeredToolNamesGolden) {
		if _, ok := docs[name]; !ok {
			t.Errorf("%s is registered but not listed", name)
		}
	}

	tools, err := s.ListTools()
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != len(tools) {
		t.Errorf("listed %d tools, %d are registered", len(docs), len(tools))
	}
	for _, tool := range tools {
		d, ok := docs[tool.Name]
		if !ok {
			continue
		}
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		var want, got []string
		for p := range schema.Properties {
			want = append(want, p)
		}
		for _, p := range d.Parameters {
			got = append(got, p.Name)
		}
		sort.Strings(want)
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s lists parameters %v, registered %v", tool.Name, got, want)
		}
		if d.Description != tool.Description {
			t.Errorf("%s: description differs from the registration", tool.Name)
		}
		a := s.srv.GetTool(tool.Name).Tool.Annotations
		if !reflect.DeepEqual(d.Annotations, ToolDocAnnotations{ReadOnlyHint: a.ReadOnlyHint, DestructiveHint: a.DestructiveHint}) {
			t.Errorf("%s: annotations differ from the registration", tool.Name)
		}
	}
}
