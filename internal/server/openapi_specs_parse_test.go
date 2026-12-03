package server

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// The daemon serves internal/server/web/openapi.yaml at /api/openapi.yaml (server.go:232) and docs/api/openapi.yaml is the source; yaml.v3 rejects duplicate keys that PyYAML accepts silently.
func TestOpenAPISpecsParseAsYAML(t *testing.T) {
	for _, rel := range []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"} {
		t.Run(rel, func(t *testing.T) {
			var spec map[string]any
			if err := yaml.Unmarshal([]byte(readRepoFile(t, rel)), &spec); err != nil {
				t.Fatalf("%s does not parse as YAML: %v", rel, err)
			}
			if _, ok := spec["paths"]; !ok {
				t.Fatalf("%s has no paths", rel)
			}
		})
	}
}
