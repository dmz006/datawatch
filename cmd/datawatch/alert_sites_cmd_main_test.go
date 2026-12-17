//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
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

type sessionAlertWire struct {
	Level     string   `json:"level"`
	Code      string   `json:"code"`
	Args      []string `json:"args"`
	SessionID string   `json:"session_id"`
	Prompt    bool     `json:"prompt"`
}

func (d *startupDaemon) alertWire(code string) *sessionAlertWire {
	resp, err := d.client().Get(d.baseURL + "/api/alerts")
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Alerts []sessionAlertWire `json:"alerts"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil
	}
	for i := range body.Alerts {
		if body.Alerts[i].Code == code {
			return &body.Alerts[i]
		}
	}
	return nil
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence; review RV-TR-ALERT-SITES-CMD-MAIN-again: the daemon start-up session alert sites (main.go AddOnSessionStart, the state-change sink and NeedsInputFire) are reachable from a seeded daemon start and must carry their code, level, args and session id.
func TestSeededSessionAlerts(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{extraYAML: "detection:\n  alert_settle: 5\n"}, "")
	defer d.stop()
	name := "fx-probe"
	pd := filepath.Join(d.data, "prd-worktrees", name)
	if err := os.MkdirAll(pd, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"task":"echo probe-ok","backend":"shell","project_dir":"` + pd + `","name":"` + name + `"}`
	if resp, err := d.client().Post(d.baseURL+"/api/sessions/start", "application/json", bytes.NewReader([]byte(body))); err != nil {
		t.Fatal(err)
	} else {
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			t.Fatalf("start: %d %s", resp.StatusCode, raw)
		}
	}
	var sess struct {
		ID       string `json:"id"`
		FullID   string `json:"full_id"`
		Hostname string `json:"hostname"`
	}
	d.waitFor("the started session", func() bool {
		resp, err := d.client().Get(d.baseURL + "/api/sessions")
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		var list []struct {
			ID       string `json:"id"`
			FullID   string `json:"full_id"`
			Hostname string `json:"hostname"`
			Name     string `json:"name"`
		}
		if json.NewDecoder(resp.Body).Decode(&list) != nil {
			return false
		}
		for _, s := range list {
			if s.Name == name && s.ID != "" {
				sess.ID, sess.FullID, sess.Hostname = s.ID, s.FullID, s.Hostname
				return true
			}
		}
		return false
	})
	label := sess.Hostname + ": " + name + " [" + sess.ID + "]"
	var started *sessionAlertWire
	d.waitFor("the session_started alert", func() bool {
		started = d.alertWire("session_started")
		return started != nil
	})
	if started.Level != "info" || len(started.Args) != 3 || started.Args[0] != label ||
		started.Args[1] != "shell" || started.Args[2] != "echo probe-ok" ||
		started.SessionID != sess.FullID || started.Prompt {
		t.Fatalf("session_started = %+v, want info [\"%s\" shell echo probe-ok] session %s and no prompt", *started, label, sess.FullID)
	}
	var waiting *sessionAlertWire
	d.waitFor("the session_waiting_for_input alert", func() bool {
		waiting = d.alertWire("session_waiting_for_input")
		return waiting != nil
	})
	if waiting.Level != "info" || len(waiting.Args) != 2 || waiting.Args[0] != label ||
		waiting.Args[1] == "" || waiting.SessionID != sess.FullID || !waiting.Prompt {
		t.Fatalf("session_waiting_for_input = %+v, want info [\"%s\" <prompt>] session %s and prompt", *waiting, label, sess.FullID)
	}
	if resp, err := d.client().Post(d.baseURL+"/api/sessions/kill", "application/json", bytes.NewReader([]byte(`{"session_name":"`+name+`"}`))); err != nil {
		t.Fatal(err)
	} else {
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			t.Fatalf("kill: %d %s", resp.StatusCode, raw)
		}
	}
	var changed *sessionAlertWire
	d.waitFor("the killed session_state_changed alert", func() bool {
		changed = d.alertWire("session_state_changed")
		return changed != nil && changed.Level == "warn"
	})
	if len(changed.Args) != 4 || changed.Args[0] != label ||
		changed.Args[1] != "waiting_input" || changed.Args[2] != "killed" || changed.Args[3] != "echo probe-ok" ||
		changed.SessionID != sess.FullID || changed.Prompt {
		t.Fatalf("session_state_changed = %+v, want warn [\"%s\" waiting_input killed echo probe-ok] session %s", *changed, label, sess.FullID)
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
