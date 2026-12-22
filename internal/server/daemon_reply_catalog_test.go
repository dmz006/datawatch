package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/router"
	"github.com/dmz006/datawatch/internal/server/multiserver"
	"github.com/dmz006/datawatch/internal/session"
)

type replyMatrixCase struct {
	name string
	cmd  router.Command
	raw  string
	code string
}

func replyText(raw, code string) replyMatrixCase {
	return replyMatrixCase{name: raw, cmd: router.Parse(raw), raw: raw, code: code}
}

func checkReplyMatrix(t *testing.T, s *Server, cases ...replyMatrixCase) {
	t.Helper()
	for _, c := range cases {
		got := s.executeCommand(c.cmd, c.raw, "test")
		if got.Code != c.code {
			t.Errorf("%s: code = %q %v, want %q", c.name, got.Code, got.Args, c.code)
		}
		if _, ok := renderReply(got.Code, got.Args); !ok {
			t.Errorf("%s: %q with %d args is not a registered reply", c.name, got.Code, len(got.Args))
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyOnlyDataRepliesUseCommandOutput(t *testing.T) {
	empty := newTestServer(t, nil, nil)
	checkReplyMatrix(t, empty,
		replyMatrixCase{name: "new without a task", cmd: router.Command{Type: router.CmdNew}, code: "new_usage"},
		replyMatrixCase{name: "new in a refused folder", cmd: router.Command{Type: router.CmdNew, Text: "x", ProjectDir: "/no-such-root-for-reply-test/x"}, code: "command_error"},
		replyText("list", "no_active_sessions"),
		replyText("help", "command_output"),
		replyText("xyzzy", "unknown_command"),
		replyText("sendkey nocolon", "unknown_command"),
	)
	checkReplyMatrix(t, empty,
		replyMatrixCase{name: "new", cmd: router.Command{Type: router.CmdNew, Text: "probe task", ProjectDir: t.TempDir()}, code: "session_started"},
	)
	started := empty.manager.ListSessions()
	if len(started) != 1 {
		t.Fatalf("%d sessions after new, want 1", len(started))
	}
	id := started[0].ID
	checkReplyMatrix(t, empty,
		replyText("send "+id+": hello", "input_sent"),
		replyText("kill "+id, "session_killed"),
	)

	data, _, _ := signalledServer(t)
	checkReplyMatrix(t, data,
		replyText("list", "command_output"),
		replyText("status ab12", "command_output"),
		replyText("tail ab12", "command_output"),
		replyText("attach ab12", "command_output"),
		replyText("status nosuch", "command_error"),
		replyText("tail nosuch", "command_error"),
		replyText("attach nosuch", "session_not_found_short"),
		replyText("send nosuch: hi", "command_error"),
		replyText("kill nosuch", "command_error"),
		replyText("sendkey nosuch: Up", "session_not_found"),
		replyText("tmux-copy-mode nosuch", "session_not_found"),
		replyText("tmux-page-up nosuch", "session_not_found"),
		replyText("tmux-page-down nosuch", "session_not_found"),
		replyText("tmux-scroll-exit nosuch", "session_not_found"),
		replyText("sendkey ab12: Up", "command_error"),
	)

	full, _, fid := scrollAltFixture(t, session.FakeScreenState{AlternateOn: true})
	checkReplyMatrix(t, full,
		replyText("tmux-copy-mode "+fid, "copy_mode_full_screen"),
		replyText("tmux-page-up "+fid, "page_up_sent"),
		replyText("tmux-page-down "+fid, "page_down_sent"),
		replyText("tmux-scroll-exit "+fid, "scroll_not_active"),
	)
	scrolling, _, sid := scrollAltFixture(t, session.FakeScreenState{InMode: true})
	checkReplyMatrix(t, scrolling,
		replyText("tmux-copy-mode "+sid, "copy_mode_entered"),
		replyText("tmux-scroll-exit "+sid, "scroll_mode_left"),
	)

	dir := privateTmux(t)
	keys, _, kid := scrollAltFixture(t, session.FakeScreenState{})
	checkReplyMatrix(t, keys, replyText("sendkey "+kid+": Up", "key_send_failed"))
	sess, ok := keys.manager.GetSession(kid)
	if !ok {
		t.Fatal("fixture session missing")
	}
	start := exec.Command("tmux", "new-session", "-d", "-s", sess.TmuxSession, "cat")
	start.Env = append(os.Environ(), "TMUX_TMPDIR="+dir)
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("private tmux: %v %s", err, out)
	}
	checkReplyMatrix(t, keys, replyText("sendkey "+kid+": Up", "key_sent"))
}

func checkNoticeCode(t *testing.T, what, code string, args []string, want string) {
	t.Helper()
	if code != want {
		t.Errorf("%s: code = %q %v, want %q", what, code, args, want)
	}
	if code == replyCommandOutput.name {
		t.Errorf("%s: a notification carries the data code", what)
	}
	if _, ok := renderReply(code, args); !ok {
		t.Errorf("%s: %q with %d args is not a registered reply", what, code, len(args))
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyNoNotificationCarriesCommandOutput(t *testing.T) {
	for _, c := range []struct {
		name string
		got  NotificationData
		want string
	}{
		{"ebpf", ebpfNotice("/x/datawatch"), "ebpf_cap_missing"},
		{"restarting", restartingNotice(), "daemon_restarting"},
		{"downloading", updateDownloadingNotice("1.2.3"), "update_downloading"},
		{"failed", updateFailedNotice("boom"), "update_failed"},
		{"installed", updateInstalledNotice("1.2.3"), "update_installed_restarting"},
		{"deferred", updateDeferredNotice("1.2.3"), "update_restart_deferred"},
	} {
		checkNoticeCode(t, c.name, c.got.Code, c.got.Args, c.want)
	}
	for name, c := range map[string]struct {
		body map[string]any
		want string
	}{
		"update installing answer": {updateInstallingBody("1.2.3"), "update_installing"},
		"update failed frame":      {updateFailedFrame("1.2.3", "boom"), "update_failed"},
	} {
		code, _ := c.body["code"].(string)
		args, _ := c.body["args"].([]string)
		checkNoticeCode(t, name, code, args, c.want)
	}

	frame := func(conn *websocket.Conn, what, msg, want string) {
		t.Helper()
		if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
			t.Fatal(err)
		}
		d := wsNotification(t, conn)
		code, _ := d["code"].(string)
		var args []string
		list, _ := d["args"].([]any)
		for _, a := range list {
			s, _ := a.(string)
			args = append(args, s)
		}
		checkNoticeCode(t, what, code, args, want)
	}

	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	task, err := json.Marshal(map[string]any{"type": "new_session", "data": map[string]any{"task": "probe", "project_dir": t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	frame(conn, "new_session", string(task), "session_started")
	frame(conn, "new_session refused", `{"type":"new_session","data":{"task":"x","project_dir":"/no-such-root-for-reply-test/x"}}`, "command_error")
	frame(conn, "command relay", `{"type":"command","data":{"text":"send nosuch: hi"}}`, "command_error")
	frame(conn, "command relay with an image", `{"type":"command","data":{"text":"send nosuch: look [image:x]"}}`, "command_error")
	frame(conn, "send_input relay", `{"type":"send_input","data":{"session_id":"nosuch","text":"hi"}}`, "command_error")
	frame(conn, "send_input relay with an image", `{"type":"send_input","data":{"session_id":"nosuch","text":"look [image:x]"}}`, "command_error")

	peer := &multiserver.Entry{Name: "peer", Capabilities: []string{federation.CapSessionsRead}}
	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handleWS(w, r.WithContext(context.WithValue(r.Context(), fedPeerKey, peer)))
	}))
	t.Cleanup(peerSrv.Close)
	pconn, _, err := websocket.DefaultDialer.Dial("ws://"+mustHost(t, peerSrv.URL)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pconn.Close() }) //nolint:errcheck
	frame(pconn, "command capability refusal", `{"type":"command","data":{"text":"help"}}`, "peer_lacks_capability")
	frame(pconn, "new_session capability refusal", `{"type":"new_session","data":{"task":"x"}}`, "peer_lacks_capability")

	fs, id, _ := signalledServer(t)
	fs.token = "admin-token"
	go fs.hub.Run()
	fsrv := httptest.NewServer(fs.fedAuthMiddleware(http.HandlerFunc(fs.handleWS)))
	t.Cleanup(fsrv.Close)
	raw, err := json.Marshal(map[string]any{"type": "send_input", "data": map[string]any{"session_id": id, "text": "x", "raw": true}})
	if err != nil {
		t.Fatal(err)
	}
	frame(dialReplyWS(t, fs, fsrv.URL), "finishing refusal", string(raw), "command_error")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyCatalogSentencesAreComplete(t *testing.T) {
	for _, c := range registeredReplyCodes() {
		var args, pairs []string
		for i := range c.argNames {
			placeholder := "%" + strconv.Itoa(i+1) + "$s"
			value := "<a" + strconv.Itoa(i+1) + ">"
			args = append(args, value)
			pairs = append(pairs, placeholder, value)
			if n := strings.Count(c.english, placeholder); n != 1 {
				t.Errorf("%s: %q holds %s %d times, want once", c.name, c.english, placeholder, n)
			}
		}
		got, ok := renderReply(c.name, args)
		if want := strings.NewReplacer(pairs...).Replace(c.english); !ok || got != want {
			t.Errorf("%s renders %q, want %q", c.name, got, want)
		}
		if c != replyCommandOutput && strings.TrimSpace(replyPlaceholderRe.ReplaceAllString(c.english, "")) == "" {
			t.Errorf("%s: %q has no word of its own", c.name, c.english)
		}
	}
}
