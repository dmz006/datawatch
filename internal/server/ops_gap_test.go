package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var apiDescriptions = []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"}

// operationNodes reads one API description file as path, then lowercase method, then the operation as text.
func operationNodes(t *testing.T, rel string) map[string]map[string]string {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal([]byte(readRepoFile(t, rel)), &doc); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	out := map[string]map[string]string{}
	for path, methods := range doc.Paths {
		out[path] = map[string]string{}
		for method, node := range methods {
			text, err := yaml.Marshal(&node)
			if err != nil {
				t.Fatalf("%s %s %s: %v", rel, method, path, err)
			}
			out[path][method] = string(text)
		}
	}
	return out
}

// Source: operation definition design (piece 58), "a computed gap list": the two hand-written API description files stay, and this lists where a definition is missing from either or differs between them.
func TestSurfaceGapList(t *testing.T) {
	h, _ := startedPauseServer(t)
	files := map[string]map[string]map[string]string{}
	for _, rel := range apiDescriptions {
		files[rel] = operationNodes(t, rel)
	}
	var gaps, noScreen []string
	for _, p := range h.operations.OpenAPI() {
		method := strings.ToLower(p.Method)
		texts := map[string]string{}
		for _, rel := range apiDescriptions {
			text, ok := files[rel][p.Path][method]
			if !ok {
				gaps = append(gaps, fmt.Sprintf("%s: %s %s is missing from %s", p.Operation, p.Method, p.Path, rel))
			}
			texts[rel] = text
		}
		if a, b := texts[apiDescriptions[0]], texts[apiDescriptions[1]]; a != "" && b != "" && a != b {
			gaps = append(gaps, fmt.Sprintf("%s: %s %s differs between %s", p.Operation, p.Method, p.Path, strings.Join(apiDescriptions, " and ")))
		}
	}
	for _, def := range h.operations.All() {
		if def.Surfaces.WebApp.Screen == "" {
			noScreen = append(noScreen, fmt.Sprintf("%s has no screen: %s", def.ID, def.Surfaces.WebApp.Reason))
		}
	}
	slices.Sort(gaps)
	t.Logf("operations %d, API description gaps %d, with no screen %d", len(h.operations.All()), len(gaps), len(noScreen))
	for _, line := range append(slices.Clone(gaps), noScreen...) {
		t.Log(line)
	}
	if len(gaps) > 0 {
		t.Errorf("a definition is missing from an API description file or differs between them:\n%s", strings.Join(gaps, "\n"))
	}
}
