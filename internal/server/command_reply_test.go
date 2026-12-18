package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/federation"
	"github.com/dmz006/datawatch/internal/router"
	"github.com/dmz006/datawatch/internal/server/multiserver"
	"github.com/dmz006/datawatch/internal/session"
	"github.com/gorilla/websocket"
)

func mustPanic(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: want a panic", what)
		}
	}()
	f()
}

func replyOf(s *Server, text string) commandReply {
	return s.executeCommand(router.Parse(text), text, "test")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRegistrationRefusesDuplicateAndBadNames(t *testing.T) {
	mustPanic(t, "duplicate name", func() { newReplyCode("unknown_command", "x") })
	mustPanic(t, "duplicate failed name", func() { newFailedReplyCode("command_error", "Error: %1$s", "detail") })
	mustPanic(t, "upper case", func() { newReplyCode("Bad_Name", "x") })
	mustPanic(t, "dash", func() { newReplyCode("bad-name", "x") })
	mustPanic(t, "leading digit", func() { newReplyCode("1bad", "x") })
	mustPanic(t, "empty", func() { newReplyCode("", "x") })
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRegistrationRefusesPlaceholdersThatDoNotMatchTheArgs(t *testing.T) {
	mustPanic(t, "placeholder without an arg", func() { newReplyCode("probe_one", "Hello %1$s") })
	mustPanic(t, "arg without a placeholder", func() { newReplyCode("probe_two", "Hello", "name") })
	mustPanic(t, "placeholder beyond the args", func() { newReplyCode("probe_three", "Hello %1$s %2$s", "name") })
	mustPanic(t, "a gap in the numbers", func() { newReplyCode("probe_four", "Hello %1$s %3$s", "a", "b", "c") })
	mustPanic(t, "a plain verb", func() { newReplyCode("probe_five", "Hello %s", "name") })
	mustPanic(t, "a plain verb beside a numbered one", func() { newReplyCode("probe_seven", "Hello %1$s and %s", "name") })
	mustPanic(t, "numbers that start at two", func() { newReplyCode("probe_six", "Hello %2$s %3$s", "a", "b") })
	for _, c := range registeredReplyCodes() {
		if strings.HasPrefix(c.name, "probe_") {
			t.Errorf("a refused registration left %s in the registry", c.name)
		}
	}
	if err := validateReplyCode("ok_probe", "%2$s then %1$s then %1$s", []string{"a", "b"}); err != nil {
		t.Errorf("a repeated placeholder with every number present is valid, got %v", err)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRegisteredCodesAreSortedAndHoldTheSharedCodes(t *testing.T) {
	codes := registeredReplyCodes()
	names := make([]string, len(codes))
	failed := []string{}
	for i, c := range codes {
		names[i] = c.name
		if c.failed {
			failed = append(failed, c.name)
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("registeredReplyCodes not sorted: %v", names)
	}
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	for _, want := range []string{"command_error", "command_output", "session_not_found", "unknown_command"} {
		if !have[want] {
			t.Errorf("code %s is not registered: %v", want, names)
		}
	}
	if k := replySessionNotFound.key(); k != "daemon_reply_session_not_found" {
		t.Errorf("key = %q", k)
	}
	if !reflect.DeepEqual(failed, []string{"command_error"}) {
		t.Errorf("failed codes = %v, want only command_error", failed)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyBuildsAReplyWithTheCodeAndCopiedArgs(t *testing.T) {
	in := []string{"ab12"}
	r := replySessionNotFound.reply(in...)
	in[0] = "changed"
	if r.Code != "session_not_found" || len(r.Args) != 1 || r.Args[0] != "ab12" || r.Failed {
		t.Fatalf("reply = %+v, want session_not_found [ab12] not failed", r)
	}
	none := replyUnknownCommand.reply()
	if none.Args == nil {
		t.Fatal("a reply with no args has a nil Args, which marshals as null")
	}
	raw, _ := json.Marshal(none)
	if string(raw) != `{"code":"unknown_command","args":[],"failed":false}` {
		t.Fatalf("wire body = %s", raw)
	}
	if !replyCommandError.reply("boom").Failed {
		t.Error("command_error reply is not marked failed")
	}
	mustPanic(t, "too few args", func() { replySessionNotFound.reply() })
	mustPanic(t, "too many args", func() { replyUnknownCommand.reply("extra") })
	mustPanic(t, "notice with too many args", func() { replyUnknownCommand.notice("extra") })
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyNoticeCarriesOnlyTheCodeAndArgs(t *testing.T) {
	raw, _ := json.Marshal(replySessionNotFound.notice("ab12"))
	if string(raw) != `{"code":"session_not_found","args":["ab12"]}` {
		t.Fatalf("notice = %s", raw)
	}
	raw, _ = json.Marshal(replyUnknownCommand.notice())
	if string(raw) != `{"code":"unknown_command","args":[]}` {
		t.Fatalf("notice with no args = %s", raw)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRenderFillsTheCatalogSentence(t *testing.T) {
	got, ok := renderReply("session_not_found", []string{"ab12"})
	if !ok || got != "Session ab12 not found" {
		t.Errorf("render = %q %v", got, ok)
	}
	if _, ok := renderReply("no_such_code", nil); ok {
		t.Error("an unknown code rendered")
	}
	if _, ok := renderReply("session_not_found", nil); ok {
		t.Error("a missing arg rendered")
	}
	if _, ok := renderReply("session_not_found", []string{"a", "b"}); ok {
		t.Error("an extra arg rendered")
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRenderPutsEachArgWhereItsNumberSays(t *testing.T) {
	two := &replyCode{name: "probe", english: "%2$s after %1$s and %1$s again", argNames: []string{"a", "b"}}
	if got := two.render([]string{"x", "y"}); got != "y after x and x again" {
		t.Errorf("render = %q", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyWireTypesHaveNoTextField(t *testing.T) {
	fields := func(v any) []string {
		rt := reflect.TypeOf(v)
		out := make([]string, 0, rt.NumField())
		for i := 0; i < rt.NumField(); i++ {
			out = append(out, rt.Field(i).Name)
		}
		return out
	}
	if got := fields(commandReply{}); !reflect.DeepEqual(got, []string{"Code", "Args", "Failed"}) {
		t.Errorf("commandReply fields = %v, want Code Args Failed", got)
	}
	if got := fields(NotificationData{}); !reflect.DeepEqual(got, []string{"Code", "Args"}) {
		t.Errorf("NotificationData fields = %v, want Code Args", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyExecuteCommandSharedCodes(t *testing.T) {
	s := newTestServer(t, nil, nil)

	got := replyOf(s, "xyzzy")
	if got.Code != "unknown_command" || len(got.Args) != 0 || got.Args == nil || got.Failed {
		t.Errorf("xyzzy = %+v", got)
	}
	if want := "Unknown command. Send 'help' for available commands."; renderedReply(t, got) != want {
		t.Errorf("xyzzy renders %q, want %q", renderedReply(t, got), want)
	}

	got = replyOf(s, "sendkey nosuch: Up")
	if got.Code != "session_not_found" || !reflect.DeepEqual(got.Args, []string{"nosuch"}) || got.Failed {
		t.Errorf("sendkey = %+v", got)
	}
	if want := "Session nosuch not found"; renderedReply(t, got) != want {
		t.Errorf("sendkey renders %q, want %q", renderedReply(t, got), want)
	}

	_, tailErr := s.manager.TailOutput("nosuch", 20)
	if tailErr == nil {
		t.Fatal("TailOutput of a missing session must fail for this test to mean anything")
	}
	got = replyOf(s, "status nosuch")
	if got.Code != "command_error" || !reflect.DeepEqual(got.Args, []string{tailErr.Error()}) || !got.Failed {
		t.Errorf("status = %+v, want command_error [%s] failed", got, tailErr)
	}
	if want := "Error: " + tailErr.Error(); renderedReply(t, got) != want {
		t.Errorf("status renders %q, want %q", renderedReply(t, got), want)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyDataRepliesUseTheCommandOutputCode(t *testing.T) {
	s, id, _ := signalledServer(t)

	help := replyOf(s, "help")
	if help.Code != "command_output" || len(help.Args) != 1 || help.Args[0] != router.HelpText(s.hostname) || help.Failed {
		t.Errorf("help = %+v", help)
	}
	for _, raw := range []string{"list", "status ab12", "tail ab12"} {
		got := replyOf(s, raw)
		if got.Code != "command_output" || len(got.Args) != 1 || got.Args[0] == "" || got.Failed {
			t.Errorf("%s = %+v, want command_output with the data as the one arg", raw, got)
		}
	}
	if got := replyOf(s, "list"); !strings.Contains(got.Args[0], "["+"ab12"+"]") {
		t.Errorf("list data %q does not name the session %s", got.Args[0], id)
	}
	if got := replyOf(s, "status ab12"); got.Args[0] != "(no output yet)" {
		t.Errorf("status data = %q", got.Args[0])
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyOtherSessionNotFoundPathsAreCoded(t *testing.T) {
	s := newTestServer(t, nil, nil)
	for _, raw := range []string{"tmux-copy-mode nosuch", "tmux-page-up nosuch", "tmux-page-down nosuch"} {
		got := replyOf(s, raw)
		if got.Code != "session_not_found" || !reflect.DeepEqual(got.Args, []string{"nosuch"}) {
			t.Errorf("%s = %+v", raw, got)
		}
	}
}

func postCommand(t *testing.T, s *Server, text string) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"text": text})
	req := httptest.NewRequest(http.MethodPost, "/api/command", strings.NewReader(string(body)))
	w := httptest.NewRecorder()
	s.handleCommand(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return got
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyCommandRouteAnswersCodeArgsAndFailed(t *testing.T) {
	s := newTestServer(t, nil, nil)

	got := postCommand(t, s, "xyzzy")
	if !reflect.DeepEqual(sortedKeys(got), []string{"args", "code", "failed"}) {
		t.Errorf("xyzzy keys = %v, want args code failed", sortedKeys(got))
	}
	if list, ok := got["args"].([]any); !ok || len(list) != 0 {
		t.Errorf("xyzzy args = %#v, want an empty list", got["args"])
	}
	if got["code"] != "unknown_command" || got["failed"] != false {
		t.Errorf("xyzzy body = %v", got)
	}

	got = postCommand(t, s, "sendkey nosuch: Up")
	if args, _ := got["args"].([]any); got["code"] != "session_not_found" || len(args) != 1 || args[0] != "nosuch" || got["failed"] != false {
		t.Errorf("sendkey body = %v", got)
	}

	got = postCommand(t, s, "status nosuch")
	if got["code"] != "command_error" || got["failed"] != true {
		t.Errorf("a command error must answer failed true, body = %v", got)
	}

	got = postCommand(t, s, "help")
	if got["code"] != "command_output" || got["failed"] != false {
		t.Errorf("help body code = %v failed = %v", got["code"], got["failed"])
	}
	if _, ok := got["result"]; ok {
		t.Errorf("help body still carries result: %v", got)
	}
}

func wsNotification(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		var f struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(raw, &f) == nil && f.Type == "notification" {
			return f.Data
		}
	}
}

func dialReplyWS(t *testing.T, s *Server, srvURL string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"admin-token"}}
	conn, _, err := dialer.Dial("ws://"+mustHost(t, srvURL)+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() }) //nolint:errcheck
	return conn
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyWebSocketCommandFrameHasOnlyCodeAndArgs(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)

	send := func(text string) map[string]any {
		frame, _ := json.Marshal(map[string]any{"type": "command", "data": map[string]string{"text": text}})
		if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
			t.Fatal(err)
		}
		return wsNotification(t, conn)
	}

	d := send("sendkey nosuch: Up")
	args, _ := d["args"].([]any)
	if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) || d["code"] != "session_not_found" || len(args) != 1 || args[0] != "nosuch" {
		t.Errorf("sendkey frame data = %v", d)
	}
	d = send("xyzzy")
	if list, ok := d["args"].([]any); !ok || len(list) != 0 || d["code"] != "unknown_command" || len(d) != 2 {
		t.Errorf("xyzzy frame data = %v", d)
	}
	d = send("help")
	if d["code"] != "command_output" || len(d) != 2 {
		t.Errorf("help frame data = %v", d)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyWebSocketSendPathsCarryTheErrorCodeOnly(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)

	frames := map[string]map[string]any{
		"send_input":                   {"type": "send_input", "data": map[string]any{"session_id": "nosuch", "text": "hi"}},
		"send_input with an image tag": {"type": "send_input", "data": map[string]any{"session_id": "nosuch", "text": "look [image:x]"}},
		"command with an image tag":    {"type": "command", "data": map[string]string{"text": "send nosuch: look [image:x]"}},
		"new_session refused":          {"type": "new_session", "data": map[string]any{"task": "x", "project_dir": "/no-such-root-for-reply-test/x"}},
	}
	for name, f := range frames {
		raw, _ := json.Marshal(f)
		if err := conn.WriteMessage(websocket.TextMessage, raw); err != nil {
			t.Fatal(err)
		}
		d := wsNotification(t, conn)
		args, _ := d["args"].([]any)
		if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) || d["code"] != "command_error" || len(args) != 1 {
			t.Errorf("%s: frame data = %v", name, d)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyEnglishBundleEqualsCatalog(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	for _, c := range registeredReplyCodes() {
		if got, ok := en[c.key()]; !ok || got != c.english {
			t.Errorf("en.json %s = %q, the catalog says %q", c.key(), got, c.english)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyFailureTextForTheCommandLine(t *testing.T) {
	if got, err := ReplyFailureText("command_error", []string{"x"}); err != nil || got != "x" {
		t.Errorf("command_error = %q %v, want x", got, err)
	}
	if got, err := ReplyFailureText("session_not_found", []string{"ab12"}); err != nil || got != "Session ab12 not found" {
		t.Errorf("a code with no detail arg = %q %v, want the catalog sentence", got, err)
	}
	if _, err := ReplyFailureText("no_such_code", nil); err == nil || !strings.Contains(err.Error(), "no_such_code") {
		t.Errorf("unknown code error = %v, want one naming the code", err)
	}
	if _, err := ReplyFailureText("command_error", nil); err == nil || !strings.Contains(err.Error(), "command_error") {
		t.Errorf("wrong arg count error = %v, want one naming the code", err)
	}
}

var placeholderRe = regexp.MustCompile(`%\d+\$[sd]`)

func placeholderSet(v string) map[string]bool {
	set := map[string]bool{}
	for _, p := range placeholderRe.FindAllString(v, -1) {
		set[p] = true
	}
	return set
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 "Do the 2 replies and fix it everywhere"
func TestDaemonReplyCodesHaveLocaleKeys(t *testing.T) {
	bundles := map[string]map[string]string{}
	for _, lang := range requiredLocales {
		bundles[lang] = loadLocaleBundle(t, lang)
	}
	for _, c := range registeredReplyCodes() {
		en := bundles["en"][c.key()]
		if strings.TrimSpace(en) == "" {
			t.Errorf("en.json: key %s must exist with a non-empty value", c.key())
			continue
		}
		enSet := placeholderSet(en)
		if len(enSet) != len(c.argNames) {
			t.Errorf("en.json %s has %d distinct placeholders, the code has %d args", c.key(), len(enSet), len(c.argNames))
		}
		for _, lang := range requiredLocales[1:] {
			v := bundles[lang][c.key()]
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s.json: key %s must exist with a non-empty value", lang, c.key())
				continue
			}
			got := placeholderSet(v)
			for p := range enSet {
				if !got[p] {
					t.Errorf("%s.json %s lacks placeholder %s", lang, c.key(), p)
				}
			}
			for p := range got {
				if !enSet[p] {
					t.Errorf("%s.json %s has placeholder %s that en lacks", lang, c.key(), p)
				}
			}
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 "Do the 2 replies and fix it everywhere"
func TestDaemonReplyLocaleKeysAreRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, c := range registeredReplyCodes() {
		registered[c.key()] = true
	}
	for k := range loadLocaleBundle(t, "en") {
		if strings.HasPrefix(k, "daemon_reply_") && !registered[k] {
			t.Errorf("en.json key %s has no registered reply code", k)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyCommandErrorCodesCarryTheErrorText(t *testing.T) {
	s := newTestServer(t, nil, nil)
	for _, raw := range []string{"send nosuch: hi", "kill nosuch", "tail nosuch"} {
		got := replyOf(s, raw)
		if got.Code != "command_error" || !reflect.DeepEqual(got.Args, []string{"session nosuch not found"}) || !got.Failed {
			t.Errorf("%s = %+v", raw, got)
		}
		if renderedReply(t, got) != "Error: session nosuch not found" {
			t.Errorf("%s renders %q", raw, renderedReply(t, got))
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyFinishedWorkerSendkeyRefusalIsCoded(t *testing.T) {
	s, id, _ := signalledServer(t)
	got := replyOf(s, "sendkey "+id+": Enter")
	if got.Code != "command_error" || len(got.Args) != 1 || !strings.HasPrefix(got.Args[0], "not delivered") || !got.Failed {
		t.Errorf("sendkey refusal = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyNewCommandRefusalIsCoded(t *testing.T) {
	s := newTestServer(t, nil, nil)
	got := s.executeCommand(router.Command{Type: router.CmdNew, Text: "x", ProjectDir: "/no-such-root-for-reply-test/x"}, "", "test")
	if got.Code != "command_error" || len(got.Args) != 1 || !strings.HasPrefix(got.Args[0], "project dir refused") || !got.Failed {
		t.Errorf("new = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplySessionSentencesAreCodedNotCommandOutput(t *testing.T) {
	s := newTestServer(t, nil, nil)
	for raw, want := range map[string]string{
		"list":          "no_active_sessions",
		"attach nosuch": "session_not_found_short",
	} {
		got := replyOf(s, raw)
		if got.Code != want || len(got.Args) != 0 || got.Failed {
			t.Errorf("%s = %+v, want %s with no args", raw, got, want)
		}
	}
	usage := s.executeCommand(router.Command{Type: router.CmdNew}, "", "test")
	if usage.Code != "new_usage" || len(usage.Args) != 0 {
		t.Errorf("new with no task = %+v", usage)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyStartedAttachSendAndKillAreCodedAndTheAttachCommandIsData(t *testing.T) {
	s := newTestServer(t, nil, nil)
	started := s.executeCommand(router.Command{Type: router.CmdNew, Text: "probe task", ProjectDir: t.TempDir()}, "", "test")
	if started.Code != "session_started" || len(started.Args) != 4 || started.Args[2] != "probe task" {
		t.Fatalf("new = %+v", started)
	}
	sessions := s.manager.ListSessions()
	if len(sessions) != 1 {
		t.Fatalf("%d sessions after new, want 1", len(sessions))
	}
	id := sessions[0].ID
	if got := replyOf(s, "attach "+id); got.Code != "command_output" || len(got.Args) != 1 || !strings.Contains(got.Args[0], sessions[0].TmuxSession) {
		t.Errorf("attach = %+v", got)
	}
	if got := replyOf(s, "send "+id+": hello"); got.Code != "input_sent" || !reflect.DeepEqual(got.Args, []string{id}) {
		t.Errorf("send = %+v", got)
	}
	if got := replyOf(s, "kill "+id); got.Code != "session_killed" || !reflect.DeepEqual(got.Args, []string{id}) {
		t.Errorf("kill = %+v", got)
	}
}

func noticeText(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	d := wsNotification(t, conn)
	args, _ := d["args"].([]any)
	if !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) || d["code"] != "command_output" || len(args) != 1 {
		t.Fatalf("notice = %v, want code command_output with one arg and nothing else", d)
	}
	return args[0].(string)
}

func settleWS(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	probe, _ := json.Marshal(map[string]any{"type": "command", "data": map[string]string{"text": "xyzzy"}})
	if err := conn.WriteMessage(websocket.TextMessage, probe); err != nil {
		t.Fatal(err)
	}
	wsNotification(t, conn)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyRestartNoticesHaveOnlyCodeAndArgs(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	s.restartForceFn = func(bool) {}
	s.cfg = &config.Config{}
	s.cfg.Stats.EBPFEnabled = true
	settleWS(t, conn)

	s.handleRestart(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/restart", nil))
	exe, _ := os.Executable()
	wantEbpf, _ := renderReply("ebpf_cap_missing", []string{exe})
	if got := noticeRendered(t, conn, "ebpf_cap_missing"); got != wantEbpf || !strings.HasPrefix(got, "Warning: eBPF enabled but CAP_BPF missing") {
		t.Errorf("first notice = %q, want the eBPF warning naming %s", got, exe)
	}
	if got := noticeRendered(t, conn, "daemon_restarting"); got != "Daemon restarting…" {
		t.Errorf("second notice = %q", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyUpdateNoticesHaveOnlyCodeAndArgs(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	settleWS(t, conn)
	s.latestVersion = func() (string, error) { return "99.0.0", nil }
	s.restartForceFn = func(bool) {}
	s.autonomousMgr = guardReportAPI{rep: needsForceReport()}

	s.installUpdate = func(string, func(int64, int64)) error { return errors.New("boom") }
	s.handleUpdate(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update", nil))
	for _, w := range [][2]string{{"update_downloading", "[update] Downloading v99.0.0…"}, {"update_failed", "[update] Install failed: boom"}} {
		if got := noticeRendered(t, conn, w[0]); got != w[1] {
			t.Errorf("notice = %q, want %q", got, w[1])
		}
	}

	s.installUpdate = func(string, func(int64, int64)) error { return nil }
	s.handleUpdate(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update", nil))
	for _, w := range [][2]string{
		{"update_downloading", "[update] Downloading v99.0.0…"},
		{"update_installed_restarting", "[update] Installed v99.0.0. Daemon restarting…"},
		{"update_restart_deferred", "[update] Installed v99.0.0. Restart deferred: running work would be interrupted. Restart with force to apply."},
	} {
		if got := noticeRendered(t, conn, w[0]); got != w[1] {
			t.Errorf("notice = %q, want %q", got, w[1])
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyWebSocketCapabilityRefusalsHaveOnlyCodeAndArgs(t *testing.T) {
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

	for frame, want := range map[string]string{
		`{"type":"command","data":{"text":"help"}}`:  "federation peer lacks capability: " + federation.CapSessionsInput,
		`{"type":"new_session","data":{"task":"x"}}`: "federation peer lacks capability: " + federation.CapSessionsWrite,
	} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
			t.Fatal(err)
		}
		if got := noticeRendered(t, conn, "peer_lacks_capability"); got != want {
			t.Errorf("%s: notice = %q, want %q", frame, got, want)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyWebSocketStartedAndFinishingRefusalNoticesHaveOnlyCodeAndArgs(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	frame, _ := json.Marshal(map[string]any{"type": "new_session", "data": map[string]any{"task": "probe task", "project_dir": t.TempDir()}})
	if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
		t.Fatal(err)
	}
	if d := wsNotification(t, conn); d["code"] != "session_started" || !reflect.DeepEqual(sortedKeys(d), []string{"args", "code"}) {
		t.Errorf("new_session notice = %v", d)
	}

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
	if got := noticeRendered(t, fconn, "command_error"); !strings.HasPrefix(got, "Error: not delivered") {
		t.Errorf("raw send notice = %q", got)
	}
}

func seedTmuxSession(t *testing.T, s *Server, id, fullID string) {
	t.Helper()
	sess := seedSession(t, s, id, fullID, "")
	sess.TmuxSession = "cs-" + fullID
	if err := s.manager.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession(%s): %v", id, err)
	}
}

func fakeTmuxOnPath(t *testing.T, exit string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nexit "+exit+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyTmuxFailuresAreCodedErrorsAndTheKeyFailureIsOutput(t *testing.T) {
	fakeTmuxOnPath(t, "1")
	s := newTestServer(t, nil, nil)
	fake := s.manager.WithFakeTmux()
	seedTmuxSession(t, s, "pr1", "testhost-pr1")
	for _, c := range []struct{ raw, op string }{
		{"tmux-copy-mode testhost-pr1", "copy-mode"},
		{"tmux-page-up testhost-pr1", "pane-keys"},
		{"tmux-page-down testhost-pr1", "pane-keys"},
	} {
		fake.FailNextOp = map[string]int{c.op: 1}
		r := replyOf(s, c.raw)
		if r.Code != "command_error" || !r.Failed || len(r.Args) != 1 || r.Args[0] != session.ErrInjected.Error() {
			t.Errorf("%s = %+v", c.raw, r)
		}
	}
	r := replyOf(s, "sendkey testhost-pr1: Up")
	if r.Code != "key_send_failed" || r.Failed || len(r.Args) != 2 || r.Args[0] != "Up" || r.Args[1] != "exit status 1" {
		t.Errorf("sendkey failure = %+v", r)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDaemonReplyTmuxSuccessesAreCodedReplies(t *testing.T) {
	fakeTmuxOnPath(t, "0")
	s := newTestServer(t, nil, nil)
	s.manager.WithFakeTmux()
	seedTmuxSession(t, s, "pr1", "testhost-pr1")
	want := map[string]string{
		"tmux-copy-mode testhost-pr1": "copy_mode_entered",
		"tmux-page-up testhost-pr1":   "page_up_sent",
		"tmux-page-down testhost-pr1": "page_down_sent",
	}
	for raw, code := range want {
		r := replyOf(s, raw)
		if r.Code != code || r.Failed || len(r.Args) != 1 || r.Args[0] != "testhost-pr1" {
			t.Errorf("%s = %+v, want %s testhost-pr1", raw, r, code)
		}
	}
	r := replyOf(s, "sendkey testhost-pr1: Up")
	if r.Code != "key_sent" || r.Failed || len(r.Args) != 2 || r.Args[0] != "testhost-pr1" || r.Args[1] != "Up" {
		t.Errorf("sendkey = %+v, want key_sent testhost-pr1 Up", r)
	}
}
