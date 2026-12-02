package server

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// Source: internal/server/defect_queue.go handleDefectIntake (POST only, body, refusals)
// and docs/mcp.md autonomous_defect_intake (the priority rule).
func TestOpenAPIDefectIntakePathMatchesHandler(t *testing.T) {
	var spec map[string]any
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "docs/api/openapi.yaml")), &spec); err != nil {
		t.Fatalf("docs/api/openapi.yaml does not parse: %v", err)
	}
	paths, _ := spec["paths"].(map[string]any)
	op, ok := paths["/api/autonomous/defects/intake"].(map[string]any)
	if !ok {
		t.Fatal("no path /api/autonomous/defects/intake")
	}
	if len(op) != 1 || op["post"] == nil {
		t.Fatalf("path methods = %v, want only post", methodNames(op))
	}
	post := op["post"].(map[string]any)

	body := post["requestBody"].(map[string]any)
	content := body["content"].(map[string]any)
	schema := content["application/json"].(map[string]any)["schema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	for _, f := range []string{"id", "title", "description", "files", "kind", "area", "priority", "project"} {
		if _, ok := props[f]; !ok {
			t.Errorf("request property %q missing", f)
		}
	}
	if got := toStrings(schema["required"]); !sameSet(got, []string{"id", "title", "project"}) {
		t.Errorf("required = %v, want id, title, project", got)
	}
	if props["priority"].(map[string]any)["type"] != "integer" {
		t.Error("priority is not an integer")
	}

	responses := post["responses"].(map[string]any)
	for _, code := range []string{"200", "400", "403", "405", "409", "500", "503"} {
		if _, ok := responses[code]; !ok {
			t.Errorf("response %s missing", code)
		}
	}
}

func methodNames(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func toStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, s := range list {
		out = append(out, s.(string))
	}
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, s := range a {
		seen[s] = true
	}
	for _, s := range b {
		if !seen[s] {
			return false
		}
	}
	return true
}
