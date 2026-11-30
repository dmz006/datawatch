// The rate-limit fallback holds an automated session, whatever its role, to the
// allowed uses of the backend it would be moved to. An operator's own session
// is not limited.

package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/inference"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/dmz006/datawatch/internal/spendledger"
)

type fallbackRun struct {
	started []*session.Session
	alerts  []string
}

// runFallback fires the fallback for sess with a one-profile chain.
func runFallback(t *testing.T, profileBackend, defaultBackend string, entries []inference.LLM, sess session.Session) fallbackRun {
	t.Helper()
	mgr, err := session.NewManager("h", t.TempDir(), "claude-code", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	mgr.WithFakeTmux()
	mgr.AllowProjectRoot(os.TempDir())
	t.Cleanup(mgr.WaitBackground)
	reg := inference.NewRegistry()
	for i := range entries {
		if err := reg.Add(&entries[i]); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Profiles: map[string]config.ProfileConfig{"next": {Backend: profileBackend}}}
	cfg.Session.LLMBackend = defaultBackend
	var got fallbackRun
	sess.ID, sess.FullID, sess.Task, sess.ProjectDir = "ab12", "h-ab12", "do the work", t.TempDir()
	rateLimitFallback(mgr, cfg, []string{"next"}, func() *inference.Registry { return reg },
		func(id, title, body string) { got.alerts = append(got.alerts, id+" | "+title+" | "+body) })(&sess)
	got.started = mgr.ListSessions()
	for _, s := range got.started {
		if err := mgr.Kill(s.FullID); err != nil {
			t.Logf("kill %s: %v", s.ID, err)
		}
	}
	return got
}

// Every automated role that can reach the rate-limit detector.
var fallbackRoles = map[string]session.Session{
	"worker":              {SpendRole: spendledger.RoleWorker, ModelUse: "task"},
	"planner":             {SpendRole: spendledger.RoleDecompose, ModelUse: "plan", OneShot: true},
	"verifier":            {SpendRole: spendledger.RoleVerification, ModelUse: "check", OneShot: true},
	"guardrail judge":     {SpendRole: spendledger.RoleGuardrail, ModelUse: "check", OneShot: true},
	"rules review":        {SpendRole: spendledger.RoleRulesReview, ModelUse: "check", OneShot: true},
	"supervisor loop job": {ModelUse: "check", OneShot: true},
	// Records written before the use was stored: the role says which it was.
	"worker, older record":       {SpendRole: spendledger.RoleWorker},
	"planner, older record":      {SpendRole: spendledger.RoleDecompose},
	"verifier, older record":     {SpendRole: spendledger.RoleVerification},
	"judge, older record":        {SpendRole: spendledger.RoleGuardrail},
	"rules review, older record": {SpendRole: spendledger.RoleRulesReview},
}

func TestRateLimitFallback_RefusesABlockedBackend(t *testing.T) {
	for name, sess := range fallbackRoles {
		for hop, profile := range map[string]string{"first move": "", "second move": "earlier"} {
			t.Run(name+", "+hop, func(t *testing.T) {
				s := sess
				if profile != "" {
					// Already moved once: the next step is checked too.
					s.Profile = "not-in-the-chain"
				}
				got := runFallback(t, "opencode", "claude-code", nil, s)
				if len(got.started) != 0 {
					t.Fatalf("started %d session(s) on a backend that does not allow the use", len(got.started))
				}
				if len(got.alerts) != 1 {
					t.Fatalf("alerts = %q, want one", got.alerts)
				}
				for _, want := range []string{"h-ab12 | ", `"next"`, "model use refused: ", `"opencode"`} {
					if !strings.Contains(got.alerts[0], want) {
						t.Errorf("alert %q does not say %s", got.alerts[0], want)
					}
				}
			})
		}
	}
}

// The use is the session's own: an entry that allows another use is still
// refused, and a profile that names no backend is checked as the default one.
func TestRateLimitFallback_ChecksTheSessionsUseOnTheBackendThatWouldRun(t *testing.T) {
	planOnly := []inference.LLM{
		{Name: "pi-prompt", Kind: inference.KindPiPrompt, Uses: []string{"plan"}},
		{Name: "claude-code", Kind: inference.KindClaudeCode, Uses: []string{"plan"}},
	}
	for name, c := range map[string]struct{ profileBackend, def string }{
		"named backend":                        {"pi-prompt", "claude-code"},
		"no backend, configured default":       {"", "pi-prompt"},
		"no backend and no configured default": {"", ""},
	} {
		got := runFallback(t, c.profileBackend, c.def, planOnly, fallbackRoles["worker"])
		if len(got.started) != 0 || len(got.alerts) != 1 {
			t.Errorf("%s: started=%d alerts=%q, want refused", name, len(got.started), got.alerts)
		}
	}
}

// An allowed move happens as before, and the new session keeps the use, so its
// own rate limit is checked too.
func TestRateLimitFallback_AllowedMoveKeepsTheUse(t *testing.T) {
	for name, profileBackend := range map[string]string{
		"allowed backend": "pi-prompt",
		// A profile that only changes the environment.
		"no backend in the profile": "",
	} {
		for role, want := range map[string]string{"worker": "task", "verifier, older record": "check"} {
			got := runFallback(t, profileBackend, "pi-prompt", nil, fallbackRoles[role])
			if len(got.started) != 1 || len(got.alerts) != 0 {
				t.Errorf("%s, %s: started=%d alerts=%q, want one session", name, role, len(got.started), got.alerts)
				continue
			}
			if got.started[0].ModelUse != want {
				t.Errorf("%s, %s: new session's use = %q, want %q", name, role, got.started[0].ModelUse, want)
			}
		}
	}
}

// An operator's own session is not limited.
func TestRateLimitFallback_OperatorSessionIsNotLimited(t *testing.T) {
	for name, role := range map[string]string{"no role": "", "supervisor": spendledger.RoleSupervisor, "other": spendledger.RoleOther} {
		got := runFallback(t, "opencode", "claude-code", nil, session.Session{SpendRole: role})
		if len(got.started) != 1 || len(got.alerts) != 0 {
			t.Errorf("%s: started=%d alerts=%q, want the session moved", name, len(got.started), got.alerts)
		}
	}
}
