package server

import (
	"strings"
	"testing"
)

// Source: pi-trace-openapi-compare-report.md — the served and documented OpenAPI copies must both carry these autonomous keys (config fields in internal/config/config.go AutonomousConfig).
func TestOpenAPIBothCopiesDocumentAutonomousRetryAndFirstAttemptKeys(t *testing.T) {
	keys := []string{
		"`autonomous.infra_retry.enabled`",
		"`autonomous.attempt_cap.enabled`",
		"`autonomous.first_attempt`",
		"`autonomous.first_attempt_escalate_after_failures`",
		"`autonomous.retry_resume_max_context_tokens`",
	}
	for _, rel := range []string{"docs/api/openapi.yaml", "internal/server/web/openapi.yaml"} {
		body := readRepoFile(t, rel)
		for _, k := range keys {
			if !strings.Contains(body, k) {
				t.Errorf("%s does not document config key %s", rel, k)
			}
		}
	}
}
