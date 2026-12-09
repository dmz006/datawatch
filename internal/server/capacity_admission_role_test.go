package server

import (
	"testing"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/session"
)

// Decision 2026-12-03: a role added by the operator behaves like its base role.
func TestCustomRoleBasedOnVerifierIsAdmittedAsAVerifier(t *testing.T) {
	session.SetRoleBaseResolver(func(name string) string {
		if name == "reviewer" {
			return "verifier"
		}
		return name
	})
	t.Cleanup(func() { session.SetRoleBaseResolver(nil) })
	s, _ := admissionFixture(t)
	req, msg := s.admissionRequest(map[string][]string{"backend": {"claude-code"}, "role": {"reviewer"}})
	if msg != "" {
		t.Fatalf("a verifier-based role was refused: %s", msg)
	}
	if req.Role != capacity.RoleVerifier {
		t.Errorf("role = %q, want verifier", req.Role)
	}
	if _, msg := s.admissionRequest(map[string][]string{"backend": {"claude-code"}, "role": {"bogus"}}); msg == "" {
		t.Error("a name outside the list must still be refused")
	}
}
