package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/dmz006/datawatch/internal/session"
)

func privateTmux(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tk")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "")
	os.Unsetenv("TMUX") //nolint:errcheck
	t.Setenv("TMUX_TMPDIR", dir)
	t.Cleanup(func() {
		if dir != "" && os.Getenv("TMUX") == "" && os.Getenv("TMUX_TMPDIR") == dir {
			_ = exec.Command("tmux", "kill-server").Run()
		}
		_ = os.RemoveAll(dir)
	})
	return dir
}

func tmuxKeysReply(t *testing.T, st session.FakeScreenState, cmd string) (commandReply, string) {
	t.Helper()
	s, _, id := scrollAltFixture(t, st)
	return replyOf(s, cmd+" "+id), id
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesAcknowledgementsAreCodedWithTheId(t *testing.T) {
	for _, c := range []struct {
		cmd, code, text string
		st              session.FakeScreenState
	}{
		{"tmux-copy-mode", "copy_mode_entered", "Copy mode entered", session.FakeScreenState{}},
		{"tmux-copy-mode", "copy_mode_entered", "Copy mode entered", session.FakeScreenState{AlternateOn: true, InMode: true}},
		{"tmux-page-up", "page_up_sent", "page-up", session.FakeScreenState{}},
		{"tmux-page-up", "page_up_sent", "page-up", session.FakeScreenState{InMode: true}},
		{"tmux-page-down", "page_down_sent", "page-down", session.FakeScreenState{}},
		{"tmux-page-down", "page_down_sent", "page-down", session.FakeScreenState{InMode: true}},
	} {
		got, id := tmuxKeysReply(t, c.st, c.cmd)
		if got.Code != c.code || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
			t.Errorf("%s %+v = %+v, want code %s args [%s] not failed", c.cmd, c.st, got, c.code, id)
		}
		if want := "[" + id + "] " + c.text; renderedReply(t, got) != want {
			t.Errorf("%s renders %q, want %q", c.cmd, renderedReply(t, got), want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesUnknownSessionStaysTheSharedNotFound(t *testing.T) {
	s, _, _ := scrollAltFixture(t, session.FakeScreenState{})
	got := replyOf(s, "tmux-copy-mode nosuch")
	if got.Code != "session_not_found" || !reflect.DeepEqual(got.Args, []string{"nosuch"}) {
		t.Errorf("reply = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesSendkeyFailureIsCodedWithKeyAndDetail(t *testing.T) {
	privateTmux(t)
	s, _, id := scrollAltFixture(t, session.FakeScreenState{})
	got := replyOf(s, "sendkey "+id+": Up")
	if got.Code != "key_send_failed" || got.Failed || len(got.Args) != 2 || got.Args[0] != "Up" || got.Args[1] != "exit status 1" {
		t.Fatalf("reply = %+v, want key_send_failed [Up, exit status 1] not failed", got)
	}
	if want := `Error sending key "Up": exit status 1`; renderedReply(t, got) != want {
		t.Errorf("renders %q, want %q", renderedReply(t, got), want)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesSendkeySuccessIsCodedWithIdAndKeys(t *testing.T) {
	dir := privateTmux(t)
	s, _, id := scrollAltFixture(t, session.FakeScreenState{})
	sess, ok := s.manager.GetSession(id)
	if !ok {
		t.Fatal("fixture session missing")
	}
	start := exec.Command("tmux", "new-session", "-d", "-s", sess.TmuxSession, "cat")
	start.Env = append(os.Environ(), "TMUX_TMPDIR="+dir)
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("private tmux: %v %s", err, out)
	}
	got := replyOf(s, "sendkey "+id+": C-b [")
	if got.Code != "key_sent" || got.Failed || !reflect.DeepEqual(got.Args, []string{id, "C-b ["}) {
		t.Fatalf("reply = %+v, want key_sent [%s, C-b []", got, id)
	}
	if want := "[" + id + "] Key sent: C-b ["; renderedReply(t, got) != want {
		t.Errorf("renders %q, want %q", renderedReply(t, got), want)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesCatalogTextIsTheOldSentenceAndTheEnglishBundle(t *testing.T) {
	cases := []struct {
		code *replyCode
		args []string
		want string
	}{
		{replyCopyModeEntered, []string{"ab12"}, "[ab12] Copy mode entered"},
		{replyPageUpSent, []string{"ab12"}, "[ab12] page-up"},
		{replyPageDownSent, []string{"ab12"}, "[ab12] page-down"},
		{replyKeySent, []string{"ab12", "C-b ["}, "[ab12] Key sent: C-b ["},
		{replyKeySendFailed, []string{"Up", "exit status 1"}, `Error sending key "Up": exit status 1`},
	}
	for _, c := range cases {
		if got := renderedReply(t, c.code.reply(c.args...)); got != c.want {
			t.Errorf("%s renders %q, want %q", c.code.name, got, c.want)
		}
		if got := replyEnglish(t, c.code, c.args...); got != c.want {
			t.Errorf("%s en.json gives %q, want %q", c.code.name, got, c.want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesOverAWebSocketCarryCodeAndArgsOnly(t *testing.T) {
	s, _, id := scrollAltFixture(t, session.FakeScreenState{})
	s.hub = NewHub()
	go s.hub.Run()
	srv := httptest.NewServer(http.HandlerFunc(s.handleWS))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+mustHost(t, srv.URL)+"/ws", nil)
	if err != nil {
		t.Fatalf("dial /ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	data, _ := json.Marshal(map[string]string{"text": "tmux-copy-mode " + id})
	frame, _ := json.Marshal(WSMessage{Type: MsgCommand, Data: data, Timestamp: time.Now()})
	if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
		t.Fatal(err)
	}
	got := wsNotification(t, conn)
	if !reflect.DeepEqual(sortedKeys(got), []string{"args", "code"}) || got["code"] != "copy_mode_entered" || !reflect.DeepEqual(got["args"], []any{id}) {
		t.Errorf("frame data = %v, want exactly code copy_mode_entered and args [%s]", got, id)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestTmuxKeyRepliesOverTheCommandRouteAnswerCodeArgsAndFailed(t *testing.T) {
	s, _, id := scrollAltFixture(t, session.FakeScreenState{})
	got := postCommand(t, s, "tmux-page-up "+id)
	if !reflect.DeepEqual(sortedKeys(got), []string{"args", "code", "failed"}) {
		t.Fatalf("keys = %v, want args code failed", sortedKeys(got))
	}
	if got["code"] != "page_up_sent" || got["failed"] != false || !reflect.DeepEqual(got["args"], []any{id}) || strings.Contains(strings.Join(sortedKeys(got), ","), "result") {
		t.Errorf("answer = %v", got)
	}
}
