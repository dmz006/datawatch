//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type startupAlert struct {
	Level  string   `json:"level"`
	Code   string   `json:"code"`
	Args   []string `json:"args"`
	Source string   `json:"source"`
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
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil
	}
	for i := range body.Alerts {
		if a := body.Alerts[i]; a.Code == code {
			return &a
		}
	}
	return nil
}

func (d *startupDaemon) waitForAlert(code string) startupAlert {
	d.t.Helper()
	var found *startupAlert
	d.waitFor("the alert "+code, func() bool {
		found = d.alertWithCode(code)
		return found != nil
	})
	return *found
}

func wantStartupAlert(t *testing.T, a startupAlert, source string, argIndex int, argPart string) {
	t.Helper()
	if a.Level != "warn" || a.Source != source || len(a.Args) <= argIndex || !strings.Contains(a.Args[argIndex], argPart) {
		t.Fatalf("alert = code %q level %q source %q args %q, want warn source %q with %q in value %d", a.Code, a.Level, a.Source, a.Args, source, argPart, argIndex)
	}
}

func writeStartupFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Source: operator decision 2026-12-16 q-18f1d907fc124bc28106: alert sinks take a notice; the evals start-up call at main.go (go evalsRunner.ResumeInterrupted) must store the alert as a system warning.
func TestAlertNoticeStartupInterruptedEvalsRunAlertsAsSystemWarning(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{seed: func(data string) {
		writeStartupFile(t, filepath.Join(data, "evals", "runs", "cut-off.json"),
			`{"id":"cut-off","suite":"gone","status":"running","started_at":"2026-01-01T00:00:00Z"}`)
	}}, "")
	a := d.waitForAlert("evaluation_run_closed")
	wantStartupAlert(t, a, "system", 1, "gone")
	if a.Args[0] != "cut-off" {
		t.Fatalf("args = %q, want the run cut-off first", a.Args)
	}
}

// Source: operator decision 2026-12-16 q-18f1d907fc124bc28106: the github inbox queue alerts through the queue sink (a warning with no source), set at main.go where the webhook is built.
func TestAlertNoticeStartupUnreadableGithubInboxAlertsAsQueueWarning(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	d := startStartupDaemonAs(t, startupVariant{
		extraYAML: fmt.Sprintf("github_webhook:\n  enabled: true\n  addr: %s\n", addr),
		seed: func(data string) {
			writeStartupFile(t, filepath.Join(data, "github_inbox.json"), "not json")
		},
	}, "")
	a := d.waitForAlert("inbound_queue_unreadable")
	wantStartupAlert(t, a, "", 0, "github_inbox.json")
}

// Source: operator decision 2026-12-16 q-18f1d907fc124bc28106: the forwarded events inbox alerts through the queue sink (a warning with no source), set at main.go beside the forward receive settings.
func TestAlertNoticeStartupUnreadableForwardInboxAlertsAsQueueWarning(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon")
	}
	d := startStartupDaemonAs(t, startupVariant{seed: func(data string) {
		writeStartupFile(t, filepath.Join(data, "forward_inbox.json"), "not json")
	}}, "")
	a := d.waitForAlert("inbound_queue_unreadable")
	wantStartupAlert(t, a, "", 0, "forward_inbox.json")
}
