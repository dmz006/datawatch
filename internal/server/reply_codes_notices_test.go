package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/server/multiserver"
)

func noticeCodeArgs(t *testing.T, conn *websocket.Conn) (string, []string) {
	t.Helper()
	d := wsNotification(t, conn)
	if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) {
		t.Fatalf("notice keys = %v, want exactly args and code", sortedKeys(d))
	}
	list, ok := d["args"].([]any)
	if !ok {
		t.Fatalf("notice args = %v, want a list", d["args"])
	}
	args := []string{}
	for _, a := range list {
		args = append(args, a.(string))
	}
	return d["code"].(string), args
}

func noticeRendered(t *testing.T, conn *websocket.Conn, wantCode string) string {
	t.Helper()
	code, args := noticeCodeArgs(t, conn)
	if code != wantCode {
		t.Errorf("notice code = %q, want %q", code, wantCode)
	}
	s, ok := renderReply(code, args)
	if !ok {
		t.Fatalf("notice %s %v does not render", code, args)
	}
	return s
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeFunctionsAreCodedAndRenderTheOldSentence(t *testing.T) {
	cases := []struct {
		name string
		got  NotificationData
		code string
		args []string
		want string
	}{
		{"ebpf", ebpfNotice("/x/datawatch"), "ebpf_cap_missing", []string{"/x/datawatch"},
			"Warning: eBPF enabled but CAP_BPF missing (a release replaces the binary file and removes its capabilities). Restart will start without eBPF. Run: datawatch setup ebpf — then restart again. /x/datawatch"},
		{"restarting", restartingNotice(), "daemon_restarting", []string{}, "Daemon restarting…"},
		{"downloading", updateDownloadingNotice("1.2.3"), "update_downloading", []string{"1.2.3"}, "[update] Downloading v1.2.3…"},
		{"failed", updateFailedNotice("boom"), "update_failed", []string{"boom"}, "[update] Install failed: boom"},
		{"installed", updateInstalledNotice("1.2.3"), "update_installed_restarting", []string{"1.2.3"}, "[update] Installed v1.2.3. Daemon restarting…"},
		{"deferred", updateDeferredNotice("1.2.3"), "update_restart_deferred", []string{"1.2.3"},
			"[update] Installed v1.2.3. Restart deferred: running work would be interrupted. Restart with force to apply."},
	}
	for _, c := range cases {
		if c.got.Code != c.code || !reflect.DeepEqual(c.got.Args, c.args) {
			t.Errorf("%s = %+v, want code %s args %v", c.name, c.got, c.code, c.args)
		}
		if got, ok := renderReply(c.got.Code, c.got.Args); !ok || got != c.want {
			t.Errorf("%s renders %q, want %q", c.name, got, c.want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeCodesEnglishBundleEqualsTheOldSentence(t *testing.T) {
	cases := []struct {
		code *replyCode
		args []string
		want string
	}{
		{replyPeerLacksCapability, []string{"sessions:input"}, "federation peer lacks capability: sessions:input"},
		{replyEbpfCapMissing, []string{"/x/datawatch"}, "Warning: eBPF enabled but CAP_BPF missing (a release replaces the binary file and removes its capabilities). Restart will start without eBPF. Run: datawatch setup ebpf — then restart again. /x/datawatch"},
		{replyDaemonRestarting, nil, "Daemon restarting…"},
		{replyUpdateDownloading, []string{"1.2.3"}, "[update] Downloading v1.2.3…"},
		{replyUpdateFailed, []string{"boom"}, "[update] Install failed: boom"},
		{replyUpdateInstalledRestarting, []string{"1.2.3"}, "[update] Installed v1.2.3. Daemon restarting…"},
		{replyUpdateRestartDeferred, []string{"1.2.3"}, "[update] Installed v1.2.3. Restart deferred: running work would be interrupted. Restart with force to apply."},
	}
	for _, c := range cases {
		if got := replyEnglish(t, c.code, c.args...); got != c.want {
			t.Errorf("%s en.json gives %q, want %q", c.code.name, got, c.want)
		}
		if got, ok := renderReply(c.code.name, append([]string{}, c.args...)); !ok || got != c.want {
			t.Errorf("%s renders %q, want %q", c.code.name, got, c.want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticePeerWithoutCapabilityGetsOnlyCodeAndArgs(t *testing.T) {
	s, _ := newWSTestServer(t)
	peer := &multiserver.Entry{Name: "peer", Capabilities: []string{federation.CapSessionsRead}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handleWS(w, r.WithContext(context.WithValue(r.Context(), fedPeerKey, peer)))
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+mustHost(t, srv.URL)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() }) //nolint:errcheck

	for frame, wantArg := range map[string]string{
		`{"type":"command","data":{"text":"help"}}`:  federation.CapSessionsInput,
		`{"type":"new_session","data":{"task":"x"}}`: federation.CapSessionsWrite,
	} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
			t.Fatal(err)
		}
		code, args := noticeCodeArgs(t, conn)
		if code != "peer_lacks_capability" || !reflect.DeepEqual(args, []string{wantArg}) {
			t.Errorf("%s: notice = %s %v, want peer_lacks_capability [%s]", frame, code, args, wantArg)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeBroadcastRestartingReachesARealClientAsCodeAndArgs(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	settleWS(t, conn)
	s.hub.Broadcast(MsgNotification, restartingNotice())
	code, args := noticeCodeArgs(t, conn)
	if code != "daemon_restarting" || !reflect.DeepEqual(args, []string{}) {
		t.Errorf("notice = %s %v, want daemon_restarting []", code, args)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestNoticeFinishingRawSendRefusalIsTheSharedFailedCommandError(t *testing.T) {
	fs, id, _ := signalledServer(t)
	fs.token = "admin-token"
	go fs.hub.Run()
	fsrv := httptest.NewServer(fs.fedAuthMiddleware(http.HandlerFunc(fs.handleWS)))
	t.Cleanup(fsrv.Close)
	fconn := dialReplyWS(t, fs, fsrv.URL)
	raw, _ := json.Marshal(map[string]any{"type": "send_input", "data": map[string]any{"session_id": id, "text": "x", "raw": true}})
	if err := fconn.WriteMessage(websocket.TextMessage, raw); err != nil {
		t.Fatal(err)
	}
	code, args := noticeCodeArgs(t, fconn)
	if code != "command_error" || len(args) != 1 || !strings.HasPrefix(args[0], "not delivered") {
		t.Errorf("notice = %s %v, want command_error carrying the refusal", code, args)
	}
}
