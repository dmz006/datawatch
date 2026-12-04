package server

import (
	"testing"

	"gopkg.in/yaml.v3"
)

// AGENT.md "Documentation Rules": REST routes live in docs/api/ and the openapi files.
// Decoding into a map rejects duplicate keys, which PyYAML accepts silently.
func TestOpenAPISpecParsesAsOneDocument(t *testing.T) {
	var spec map[string]any
	if err := yaml.Unmarshal([]byte(readRepoFile(t, "docs/api/openapi.yaml")), &spec); err != nil {
		t.Fatalf("docs/api/openapi.yaml does not parse as one document: %v", err)
	}
	if _, ok := spec["paths"]; !ok {
		t.Fatal("docs/api/openapi.yaml has no paths")
	}
}
