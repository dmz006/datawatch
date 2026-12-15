package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/ops/opstest"
)

var apiDescriptions = []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"}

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

func apiGaps(paths []ops.APIPath, files map[string]map[string]map[string]string) []string {
	var gaps []string
	for _, p := range paths {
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
	return gaps
}

// Source: operation definition design (piece 58), "a computed gap list": the two hand-written API description files stay, and this lists where a definition is missing from either or differs between them.
func TestSurfaceGapList(t *testing.T) {
	h, _ := startedPauseServer(t)
	files := map[string]map[string]map[string]string{}
	for _, rel := range apiDescriptions {
		files[rel] = operationNodes(t, rel)
	}
	paths := h.operations.OpenAPI()
	var got []string
	for _, p := range paths {
		got = append(got, p.Method+" "+p.Path)
	}
	slices.Sort(got)
	if want := []string{"GET /api/pause", "POST /api/pause", "POST /api/pause/resume"}; !slices.Equal(got, want) {
		t.Fatalf("OpenAPI() paths = %v, want %v", got, want)
	}
	gaps := apiGaps(paths, files)
	var noScreen []string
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

// Source: operation definition design (piece 58), "a computed gap list".
func TestAPIGapsReportsMissingAndDifferingOperations(t *testing.T) {
	paths := []ops.APIPath{
		{Operation: "pause.status", Method: "GET", Path: "/api/pause"},
		{Operation: "pause.set", Method: "POST", Path: "/api/pause"},
		{Operation: "pause.resume", Method: "POST", Path: "/api/pause/resume"},
	}
	files := map[string]map[string]map[string]string{
		apiDescriptions[0]: {"/api/pause": {"get": "summary: a\n", "post": "summary: x\n"}},
		apiDescriptions[1]: {"/api/pause": {"get": "summary: b\n"}},
	}
	want := []string{
		"pause.status: GET /api/pause differs between docs/api/openapi.yaml and internal/server/web/openapi.yaml",
		"pause.set: POST /api/pause is missing from internal/server/web/openapi.yaml",
		"pause.resume: POST /api/pause/resume is missing from docs/api/openapi.yaml",
		"pause.resume: POST /api/pause/resume is missing from internal/server/web/openapi.yaml",
	}
	if got := apiGaps(paths, files); !slices.Equal(got, want) {
		t.Fatalf("apiGaps() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Source: operation definition design (piece 58), "ops.OpenAPI() returns the paths of the definitions": a definition without a REST name is left out of the list.
func TestOpenAPILeavesOutDefinitionsWithoutAName(t *testing.T) {
	reg := &ops.Registry{}
	def := opstest.Definition()
	def.Names.REST = ops.RESTName{}
	def.Surfaces.REST = ops.Offer{Reason: "no route"}
	if err := reg.Register(def); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := reg.OpenAPI(); len(got) != 0 {
		t.Fatalf("OpenAPI() = %v, want none", got)
	}
}
