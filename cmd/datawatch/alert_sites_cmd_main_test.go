//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	agentspkg "github.com/dmz006/datawatch/internal/agents"
	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
)

func wantNotice(t *testing.T, n alertspkg.Notice, code string, level alertspkg.Level, title, body string) {
	t.Helper()
	gotTitle, gotBody := n.Text()
	if n.Code() != code || n.Level() != level || gotTitle != title || gotBody != body {
		t.Fatalf("notice = %s %s %q / %q, want %s %s %q / %q", n.Code(), n.Level(), gotTitle, gotBody, code, level, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesTeardownPushFailureKeepsItsSentenceAndFallsBackToAnUnknownReason(t *testing.T) {
	a := &agentspkg.Agent{ID: "agt-1", ProjectProfile: "web"}
	rep := agentspkg.TeardownPushReport{Attempted: true, Branch: "feat/x", Count: 3, Reason: "push rejected"}
	wantNotice(t, teardownPushFailedNotice(a, rep), "agent_teardown_push_failed", alertspkg.LevelWarn, "Agent teardown push failed",
		`agent agt-1 (project web): teardown push did not land (attempted=true, branch="feat/x", unpushed=3) — push rejected`)
	rep.Reason = ""
	_, body := teardownPushFailedNotice(a, rep).Text()
	if !strings.HasSuffix(body, "— unknown reason") {
		t.Fatalf("body = %q, want the unknown reason", body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesSessionStartedCutsTheTaskAtOneHundredRunes(t *testing.T) {
	sess := &session.Session{ID: "ab12", Hostname: "host", BackendFamily: "claude-code", Task: strings.Repeat("é", 120)}
	wantNotice(t, sessionStartedNotice(sess), "session_started", alertspkg.LevelInfo, "host: ab12: started (claude-code)", strings.Repeat("é", 100)+"...")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesUIPromptEscalationFailureNamesTheSessionAndThePanic(t *testing.T) {
	n := uiPromptEscalationFailedNotice("host-ab12", errors.New("boom"))
	wantNotice(t, n, "session_ui_prompt_escalation_failed", alertspkg.LevelError, "ui prompt escalation for host-ab12 failed", "the escalation handler panicked: boom")
	_, body := uiPromptEscalationFailedNotice("host-ab12", "plain text").Text()
	if body != "the escalation handler panicked: plain text" {
		t.Fatalf("body = %q", body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesStateChangeIsAWarningOnlyForAKilledOrFailedSession(t *testing.T) {
	for _, tc := range []struct {
		state session.State
		level alertspkg.Level
	}{
		{session.StateKilled, alertspkg.LevelWarn},
		{session.StateFailed, alertspkg.LevelWarn},
		{session.StateRunning, alertspkg.LevelInfo},
		{session.StateComplete, alertspkg.LevelInfo},
	} {
		sess := &session.Session{ID: "ab12", Hostname: "host", State: tc.state}
		wantNotice(t, sessionStateChangedNotice(sess, session.StateRunning, "the task"), "session_state_changed", tc.level,
			"host: ab12: running → "+string(tc.state), "the task")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesStartedDaemonWarnsOncePerUnverifiedPeerWithItsCode(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{extraYAML: "servers:\n  - name: peer-b\n    url: https://127.0.0.1:1\n    enabled: true\n    tls_skip_verify: true\n"}, "")
	defer d.stop()
	var found *startupAlert
	d.waitFor("the peer certificate alert", func() bool {
		found = d.alertWithCode("peer_certificate_not_verified")
		return found != nil
	})
	if found.Level != "warn" || found.Source != "system" || len(found.Args) != 1 || found.Args[0] != "peer-b" {
		t.Fatalf("alert = %+v, want a system warning with the peer name as its only value", *found)
	}
	title, body, ok := alertspkg.Render(found.Code, found.Args)
	if !ok || title != "Peer certificate not verified" ||
		body != "peer-b: this peer's certificate is not verified (tls_skip_verify is set); set tls_cert_fingerprint to pin its leaf certificate instead" {
		t.Fatalf("rendered %q / %q", title, body)
	}
}

func (d *startupDaemon) alertWithCode(code string) *startupAlert {
	resp, err := d.client().Get(d.baseURL + "/api/alerts")
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Alerts []startupAlert `json:"alerts"`
	}
	if json.NewDecoder(io.Reader(resp.Body)).Decode(&body) != nil {
		return nil
	}
	for i := range body.Alerts {
		if body.Alerts[i].Code == code {
			return &body.Alerts[i]
		}
	}
	return nil
}
