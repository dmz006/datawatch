package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/dmz006/datawatch/internal/session"
)

func scrollReply(t *testing.T, st session.FakeScreenState, cmd string) (commandReply, *session.FakeTmux, string) {
	t.Helper()
	s, fake, id := scrollAltFixture(t, st)
	return replyOf(s, cmd+" "+id), fake, id
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesFullScreenCopyModeIsCodedAndEntersNothing(t *testing.T) {
	got, fake, id := scrollReply(t, session.FakeScreenState{AlternateOn: true}, "tmux-copy-mode")
	if got.Code != "copy_mode_full_screen" || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
		t.Errorf("reply = %+v, want code copy_mode_full_screen args [%s] not failed", got, id)
	}
	if fake.Count("copy-mode") != 0 {
		t.Errorf("copy-mode was entered on a full-screen program")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesExitOutsideCopyModeIsCodedAndSendsNoKeys(t *testing.T) {
	got, fake, id := scrollReply(t, session.FakeScreenState{AlternateOn: true}, "tmux-scroll-exit")
	if got.Code != "scroll_not_active" || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
		t.Errorf("reply = %+v, want code scroll_not_active args [%s] not failed", got, id)
	}
	if keys := scrollAltKeys(fake); len(keys) != 0 {
		t.Errorf("keys sent outside copy mode: %v", keys)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesExitInCopyModeIsCodedAndCancelsOnce(t *testing.T) {
	got, fake, id := scrollReply(t, session.FakeScreenState{InMode: true}, "tmux-scroll-exit")
	if got.Code != "scroll_mode_left" || !reflect.DeepEqual(got.Args, []string{id}) || got.Failed {
		t.Errorf("reply = %+v, want code scroll_mode_left args [%s] not failed", got, id)
	}
	if keys := scrollAltKeys(fake); len(keys) != 1 {
		t.Errorf("cancel keys = %v, want one send", keys)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesExitOnAnUnknownSessionIsTheSharedNotFound(t *testing.T) {
	s, _, _ := scrollAltFixture(t, session.FakeScreenState{})
	got := replyOf(s, "tmux-scroll-exit nosuch")
	if got.Code != "session_not_found" || !reflect.DeepEqual(got.Args, []string{"nosuch"}) {
		t.Errorf("reply = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesExitKeyFailureIsTheSharedFailedError(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{InMode: true})
	fake.FailNextOp = map[string]int{"pane-keys": 1}
	got := replyOf(s, "tmux-scroll-exit "+id)
	if got.Code != "command_error" || !got.Failed || !reflect.DeepEqual(got.Args, []string{session.ErrInjected.Error()}) {
		t.Errorf("reply = %+v, want failed command_error carrying the error", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesCopyModeKeyFailureIsTheSharedFailedError(t *testing.T) {
	s, fake, id := scrollAltFixture(t, session.FakeScreenState{})
	fake.FailNextOp = map[string]int{"copy-mode": 1}
	got := replyOf(s, "tmux-copy-mode "+id)
	if got.Code != "command_error" || !got.Failed || !reflect.DeepEqual(got.Args, []string{session.ErrInjected.Error()}) {
		t.Errorf("reply = %+v, want failed command_error carrying the error", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesPageKeyFailureIsTheSharedFailedError(t *testing.T) {
	for _, cmd := range []string{"tmux-page-up", "tmux-page-down"} {
		s, fake, id := scrollAltFixture(t, session.FakeScreenState{})
		fake.FailNextOp = map[string]int{"pane-keys": 1}
		got := replyOf(s, cmd+" "+id)
		if got.Code != "command_error" || !got.Failed || !reflect.DeepEqual(got.Args, []string{session.ErrInjected.Error()}) {
			t.Errorf("%s reply = %+v, want failed command_error carrying the error", cmd, got)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesCatalogTextIsTheOldSentenceAndTheEnglishBundle(t *testing.T) {
	cases := []struct {
		code *replyCode
		want string
	}{
		{replyCopyModeFullScreen, "[ab12] Full-screen app: Page Up / Page Down go to the app"},
		{replyScrollNotActive, "[ab12] not in scroll mode"},
		{replyScrollModeLeft, "[ab12] scroll mode left"},
	}
	for _, c := range cases {
		if got := renderedReply(t, c.code.reply("ab12")); got != c.want {
			t.Errorf("%s renders %q, want %q", c.code.name, got, c.want)
		}
		if got := replyEnglish(t, c.code, "ab12"); got != c.want {
			t.Errorf("%s en.json gives %q, want %q", c.code.name, got, c.want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesCopyModeAcknowledgementStaysCommandOutput(t *testing.T) {
	got, _, id := scrollReply(t, session.FakeScreenState{}, "tmux-copy-mode")
	if got.Code != "command_output" || !reflect.DeepEqual(got.Args, []string{"[" + id + "] Copy mode entered"}) {
		t.Errorf("reply = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesOverAWebSocketCarryCodeAndArgsOnly(t *testing.T) {
	s, _, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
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
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no notification frame: %v", err)
		}
		var msg WSMessage
		if json.Unmarshal(raw, &msg) != nil || msg.Type != MsgNotification {
			continue
		}
		var got map[string]any
		if err := json.Unmarshal(msg.Data, &got); err != nil {
			t.Fatal(err)
		}
		keys := make([]string, 0, len(got))
		for k := range got {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if !reflect.DeepEqual(keys, []string{"args", "code"}) || got["code"] != "copy_mode_full_screen" || !reflect.DeepEqual(got["args"], []any{id}) {
			t.Errorf("frame data = %v, want exactly code copy_mode_full_screen and args [%s]", got, id)
		}
		return
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestScrollRepliesOverTheCommandRouteAnswerCodeArgsAndFailed(t *testing.T) {
	s, _, id := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
	got := postCommand(t, s, "tmux-copy-mode "+id)
	keys := sortedKeys(got)
	if !reflect.DeepEqual(keys, []string{"args", "code", "failed"}) {
		t.Fatalf("keys = %v, want args code failed", keys)
	}
	if got["code"] != "copy_mode_full_screen" || got["failed"] != false || !reflect.DeepEqual(got["args"], []any{id}) {
		t.Errorf("answer = %v", got)
	}
}
