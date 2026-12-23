package server

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Source: AGENT.md:272 (each surface documents its functions in its own reference, REST in docs/api and the openapi files); the served copy is what the daemon serves.
func TestOpenAPIBothCopiesDocumentAutonomousRetryAndFirstAttemptKeys(t *testing.T) {
	keys := []string{
		"`autonomous.infra_retry.enabled`",
		"`autonomous.attempt_cap.enabled`",
		"`autonomous.first_attempt`",
		"`autonomous.first_attempt_escalate_after_failures`",
		"`autonomous.retry_resume_max_context_tokens`",
	}
	sentences := []string{
		"GET returns the three under `autonomous`",
		"a task kind outside implementation/docs/note/final_gate, or a backend that needs a model (pi, pi-prompt or ollama) whose entry names no model rejects the whole PUT with 400",
	}
	for _, rel := range []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"} {
		body := flatten(readRepoFile(t, rel))
		for _, k := range keys {
			if !strings.Contains(body, k) {
				t.Errorf("%s does not document config key %s", rel, k)
			}
		}
		for _, s := range sentences {
			if !strings.Contains(body, s) {
				t.Errorf("%s does not state the first_attempt rule %q", rel, s)
			}
		}
	}
}

// Source: docs/datawatch-definitions.md:3172 (infra retry back-off) and :3223-3239 (attempt cap); each documented bound must match what the daemon accepts, in both copies.
func TestOpenAPIRetryAndAttemptCapDocumentServerLimits(t *testing.T) {
	limits := []struct {
		key, phrase string
	}{
		{"`autonomous.infra_retry.max_tries`", fmt.Sprintf("whole number from 1 to %d,", infraRetryMaxTriesLimit)},
		{"`autonomous.infra_retry.backoff_seconds`", fmt.Sprintf("each 0 to %d;", infraRetryMaxDelaySecs)},
		{"`autonomous.attempt_cap.max_total`", fmt.Sprintf("whole number from 1 to %d,", attemptCapMaxTotalLimit)},
		{"`autonomous.attempt_cap.free_attempts`", fmt.Sprintf("whole number from 1 to %d,", attemptCapFreeAttemptLimit)},
		{"`autonomous.attempt_cap.backoff_minutes`", fmt.Sprintf("each 0 to %d;", attemptCapMaxDelayMinutes)},
	}
	for _, rel := range []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"} {
		body := flatten(readRepoFile(t, rel))
		for _, l := range limits {
			section := documentedSection(body, l.key)
			if !strings.Contains(section, l.phrase) {
				t.Errorf("%s: %s does not state the server limit %q", rel, l.key, l.phrase)
			}
		}
	}
}

func flatten(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func documentedSection(body, key string) string {
	start := strings.Index(body, key)
	if start < 0 {
		return ""
	}
	rest := body[start+len(key):]
	if end := strings.Index(rest, "`autonomous."); end >= 0 {
		return rest[:end]
	}
	return rest
}

// Source: internal/server/questions.go handleQuestionRaise (201 wrapper with warnings, 422 refuse mode) and handleQuestionGet (403, context_ref), per review-openapi-queue-step-report.md.
func TestOpenAPIQuestionsDocumentHandlerResponses(t *testing.T) {
	served := loadSpec(t, "internal/server/web/openapi.yaml")
	post := specOperation(t, served, "/api/questions", "post")
	if !hasKey(post, "warnings") || !hasKey(post, "422") {
		t.Fatalf("served POST /api/questions must document the 201 warnings and the 422 refuse-mode response")
	}
	if !hasKey(specOperation(t, served, "/api/questions/{id}", "get"), "403") {
		t.Fatalf("served GET /api/questions/{id} must document the 403 for a peer without the read capability")
	}
	if !hasKey(specOperation(t, served, "/api/questions", "get"), "context_ref") || !hasKey(specOperation(t, served, "/api/questions/{id}", "get"), "context_ref") {
		t.Fatalf("served GET /api/questions and /api/questions/{id} must document the computed context_ref")
	}

	docs := loadSpec(t, "docs/api/openapi.yaml")
	created := specOperation(t, docs, "/api/questions", "post")
	if !hasKey(created, "question") || !hasKey(created, "warnings") || !hasKey(created, "422") {
		t.Fatalf("docs POST /api/questions must wrap the 201 record under \"question\", document its warnings, and the 422 refuse-mode response")
	}
	if !hasKey(specOperation(t, docs, "/api/questions/{id}", "get"), "403") {
		t.Fatalf("docs GET /api/questions/{id} must document the 403 for a peer without the read capability")
	}
	if !hasKey(specOperation(t, docs, "/api/questions", "get"), "context_ref") || !hasKey(specOperation(t, docs, "/api/questions/{id}", "get"), "context_ref") {
		t.Fatalf("docs GET /api/questions and /api/questions/{id} must document the computed context_ref")
	}
	components, _ := docs["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	if _, ok := schemas["QuestionContextRef"]; !ok {
		t.Fatalf("docs spec must define the QuestionContextRef component that context_ref refers to")
	}
}

func loadSpec(t *testing.T, rel string) map[string]any {
	t.Helper()
	var spec map[string]any
	if err := yaml.Unmarshal([]byte(readRepoFile(t, rel)), &spec); err != nil {
		t.Fatalf("%s does not parse as YAML: %v", rel, err)
	}
	return spec
}

func specOperation(t *testing.T, spec map[string]any, path, method string) map[string]any {
	t.Helper()
	paths, _ := spec["paths"].(map[string]any)
	item, _ := paths[path].(map[string]any)
	op, _ := item[method].(map[string]any)
	if op == nil {
		t.Fatalf("spec has no %s %s", method, path)
	}
	return op
}

func hasKey(v any, key string) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if k == key || hasKey(child, key) {
				return true
			}
		}
	case []any:
		for _, child := range x {
			if hasKey(child, key) {
				return true
			}
		}
	}
	return false
}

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

// Source: AGENT.md, "Definitions follow the app; each surface has its own reference; workflows get how-tos": REST routes are documented in docs/api/ and the openapi files
func TestOpenAPIWebCopyHasThePackRoutes(t *testing.T) {
	served := loadSpec(t, "internal/server/web/openapi.yaml")
	for _, method := range []string{"get", "put"} {
		specOperation(t, served, "/api/packs/config", method)
		specOperation(t, served, "/api/packs/inputs", method)
	}
}
