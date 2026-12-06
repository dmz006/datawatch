package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/roles"
)

func newLaunchRoleList(t *testing.T) *roles.List {
	t.Helper()
	l, err := roles.New(filepath.Join(t.TempDir(), "roles.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// Decision 2026-12-03 (one role list in core): a start accepts a role the operator added to the list.
func TestStartAcceptsAnOperatorRoleOfTheList(t *testing.T) {
	s, _, _ := fedCapFixture(t)
	l := newLaunchRoleList(t)
	if _, err := l.Add("reviewer", "reads diffs", "verifier"); err != nil {
		t.Fatal(err)
	}
	s.SetRoleList(l)
	for _, role := range []string{"reviewer", "doer"} {
		body := `{"task":"plain","project_dir":"` + t.TempDir() + `","launch_role":"` + role + `"}`
		fullID := startTagsSession(t, s, body)
		sess, ok := s.manager.GetSession(fullID)
		if !ok {
			t.Fatalf("session %s not found for role %s", fullID, role)
		}
		if !launchTagPresent(sess.SystemTags, "role:"+role) {
			t.Errorf("system tags %v missing role:%s", sess.SystemTags, role)
		}
	}
}

// Decision 2026-12-03 (one role list in core): an unknown role is refused with 400 and the refusal names the list.
func TestStartRefusesAnUnknownRoleAndNamesTheList(t *testing.T) {
	s, _, _ := fedCapFixture(t)
	l := newLaunchRoleList(t)
	if _, err := l.Add("reviewer", "", "verifier"); err != nil {
		t.Fatal(err)
	}
	s.SetRoleList(l)
	before := len(s.manager.ListSessions())
	body := `{"task":"plain","project_dir":"` + t.TempDir() + `","launch_role":"root"}`
	w := startTagsSessionRaw(t, s, body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	for _, want := range []string{"not in the role list", "reviewer", "worker", "supervisor"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("refusal %q does not name %q", w.Body.String(), want)
		}
	}
	if after := len(s.manager.ListSessions()); after != before {
		t.Errorf("sessions = %d after a refused start, want %d", after, before)
	}
}

// Decision 2026-12-03 (one role list in core): a Server with no list keeps the five-word check.
func TestStartWithoutAListKeepsTheFiveWords(t *testing.T) {
	s, _, _ := fedCapFixture(t)
	if s.roleList != nil {
		t.Fatal("fixture Server has a role list")
	}
	body := `{"task":"plain","project_dir":"` + t.TempDir() + `","launch_role":"planner"}`
	startTagsSession(t, s, body)
	for _, role := range []string{"doer", "reviewer"} {
		w := startTagsSessionRaw(t, s, `{"task":"plain","project_dir":"`+t.TempDir()+`","launch_role":"`+role+`"}`)
		if w.Code != http.StatusBadRequest {
			t.Errorf("role %s: status = %d, want 400", role, w.Code)
		}
	}
}
