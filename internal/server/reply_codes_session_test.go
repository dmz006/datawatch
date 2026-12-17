package server

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/router"
	"github.com/gorilla/websocket"
)

type sessionReplyCase struct {
	code    *replyCode
	args    []string
	literal string
}

func sessionReplyCases() []sessionReplyCase {
	return []sessionReplyCase{
		{replyNewUsage, nil, "Usage: new: <task>"},
		{replySessionStarted, []string{"host1", "ab12", "fix the build", "cs-host1-ab12"}, "[host1][ab12] Started: fix the build\nTmux: cs-host1-ab12"},
		{replyNoActiveSessions, nil, "No active sessions."},
		{replyInputSent, []string{"ab12"}, "[ab12] Input sent."},
		{replySessionKilled, []string{"ab12"}, "[ab12] Killed."},
		{replySessionNotFoundShort, nil, "Session not found."},
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyCodesRenderTheOldSentenceAndMatchTheEnglishBundle(t *testing.T) {
	for _, c := range sessionReplyCases() {
		r := c.code.reply(c.args...)
		if got := renderedReply(t, r); got != c.literal {
			t.Errorf("%s renders %q, want the old sentence %q", c.code.name, got, c.literal)
		}
		if got := replyEnglish(t, c.code, c.args...); got != c.literal {
			t.Errorf("%s: en.json gives %q, want %q", c.code.name, got, c.literal)
		}
		if r.Failed {
			t.Errorf("%s is a refusal code; it must not be", c.code.name)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyStartedReplyHoldsHostIdTaskTmuxInThatOrder(t *testing.T) {
	got := startedReply("host1", "ab12", "fix the build", "cs-host1-ab12")
	if got.Code != "session_started" || !reflect.DeepEqual(got.Args, []string{"host1", "ab12", "fix the build", "cs-host1-ab12"}) || got.Failed {
		t.Errorf("startedReply = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyExecuteCommandAnswersEachSessionCommandWithItsCode(t *testing.T) {
	s := newTestServer(t, nil, nil)

	if got := s.executeCommand(router.Command{Type: router.CmdNew}, "", "test"); got.Code != "new_usage" || len(got.Args) != 0 || got.Failed {
		t.Errorf("new with no task = %+v", got)
	}
	if got := replyOf(s, "list"); got.Code != "no_active_sessions" || len(got.Args) != 0 || got.Failed {
		t.Errorf("list with no sessions = %+v", got)
	}
	if got := replyOf(s, "attach nosuch"); got.Code != "session_not_found_short" || len(got.Args) != 0 || got.Failed {
		t.Errorf("attach nosuch = %+v", got)
	}
	refused := s.executeCommand(router.Command{Type: router.CmdNew, Text: "x", ProjectDir: "/no-such-root-for-reply-test/x"}, "", "test")
	if refused.Code != "command_error" || !refused.Failed {
		t.Errorf("a new that cannot start = %+v, want the shared command_error", refused)
	}

	started := s.executeCommand(router.Command{Type: router.CmdNew, Text: "probe task", ProjectDir: t.TempDir()}, "", "test")
	sessions := s.manager.ListSessions()
	if len(sessions) != 1 {
		t.Fatalf("%d sessions after new, want 1", len(sessions))
	}
	id, tmux := sessions[0].ID, sessions[0].TmuxSession
	if want := (commandReply{Code: "session_started", Args: []string{s.hostname, id, "probe task", tmux}}); !reflect.DeepEqual(started, want) {
		t.Errorf("new = %+v, want %+v", started, want)
	}
	if got := replyOf(s, "send "+id+": hello"); got.Code != "input_sent" || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
		t.Errorf("send = %+v", got)
	}
	if got := replyOf(s, "kill "+id); got.Code != "session_killed" || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
		t.Errorf("kill = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyDataRepliesStayCommandOutput(t *testing.T) {
	s, id, _ := signalledServer(t)
	for _, raw := range []string{"list", "status ab12", "tail ab12", "attach ab12", "help"} {
		got := replyOf(s, raw)
		if got.Code != "command_output" || len(got.Args) != 1 || got.Args[0] == "" || got.Failed {
			t.Errorf("%s = %+v, want command_output with the data as the one arg", raw, got)
		}
		body := postCommand(t, s, raw)
		if body["code"] != "command_output" || body["failed"] != false {
			t.Errorf("POST /api/command %s = %v", raw, body)
		}
		if _, ok := body["result"]; ok {
			t.Errorf("POST /api/command %s still carries result: %v", raw, body)
		}
	}
	if got := replyOf(s, "list"); !strings.Contains(got.Args[0], "[ab12]") {
		t.Errorf("list data %q does not name the session %s", got.Args[0], id)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyCommandRouteAnswersTheCodeAndArgsOnly(t *testing.T) {
	s := newTestServer(t, nil, nil)
	body := postCommand(t, s, "new:")
	if !reflect.DeepEqual(sortedKeys(body), []string{"args", "code", "failed"}) || body["code"] != "new_usage" || body["failed"] != false {
		t.Errorf("new: body = %v", body)
	}
	if list, ok := body["args"].([]any); !ok || len(list) != 0 {
		t.Errorf("new: args = %#v, want an empty list", body["args"])
	}
	body = postCommand(t, s, "list")
	if body["code"] != "no_active_sessions" || body["failed"] != false {
		t.Errorf("list body = %v", body)
	}

	body = postCommand(t, s, "new: probe task")
	sessions := s.manager.ListSessions()
	if len(sessions) != 1 {
		t.Fatalf("%d sessions after new, want 1", len(sessions))
	}
	args, _ := body["args"].([]any)
	if body["code"] != "session_started" || body["failed"] != false || len(args) != 4 || args[1] != sessions[0].ID || args[2] != "probe task" {
		t.Errorf("new body = %v", body)
	}
	body = postCommand(t, s, "kill "+sessions[0].ID)
	args, _ = body["args"].([]any)
	if body["code"] != "session_killed" || body["failed"] != false || len(args) != 1 || args[0] != sessions[0].ID {
		t.Errorf("kill body = %v", body)
	}
	if _, ok := body["result"]; ok {
		t.Errorf("kill body still carries result: %v", body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestSessionReplyWebSocketNewSessionAndKillFramesCarryCodeAndArgsOnly(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)

	frame, _ := json.Marshal(map[string]any{"type": "new_session", "data": map[string]any{"task": "probe task", "project_dir": t.TempDir()}})
	if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
		t.Fatal(err)
	}
	d := wsNotification(t, conn)
	args, _ := d["args"].([]any)
	if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) || d["code"] != "session_started" || len(args) != 4 {
		t.Fatalf("new_session notice = %v", d)
	}
	sessions := s.manager.ListSessions()
	if len(sessions) != 1 {
		t.Fatalf("%d sessions after new_session, want 1", len(sessions))
	}
	if args[0] != s.hostname || args[1] != sessions[0].ID || args[2] != "probe task" || args[3] != sessions[0].TmuxSession {
		t.Errorf("new_session args = %v, want host, id, task, tmux", args)
	}
	got, ok := renderReply("session_started", []string{args[0].(string), args[1].(string), args[2].(string), args[3].(string)})
	if want := "[" + s.hostname + "][" + sessions[0].ID + "] Started: probe task\nTmux: " + sessions[0].TmuxSession; !ok || got != want {
		t.Errorf("rendered = %q, want the old sentence %q", got, want)
	}

	kill, _ := json.Marshal(map[string]any{"type": "command", "data": map[string]string{"text": "kill " + sessions[0].ID}})
	if err := conn.WriteMessage(websocket.TextMessage, kill); err != nil {
		t.Fatal(err)
	}
	d = wsNotification(t, conn)
	args, _ = d["args"].([]any)
	if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) || d["code"] != "session_killed" || len(args) != 1 || args[0] != sessions[0].ID {
		t.Errorf("kill frame data = %v", d)
	}
}
