// A one-shot worker that has signalled takes no more messages on the routes
// that reach its pane or its channel bridge without the session manager's send.

package server

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dmz006/datawatch/internal/router"
	"github.com/dmz006/datawatch/internal/session"
)

// signalledServer has one running one-shot pi session that has signalled; its
// channel bridge counts what reaches it.
func signalledServer(t *testing.T) (*Server, string, *atomic.Int32) {
	t.Helper()
	s, _, sm := reportServerFixture(t)
	s.hub = NewHub()
	var posts atomic.Int32
	bridge := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { posts.Add(1) }))
	t.Cleanup(bridge.Close)
	_, p, err := net.SplitHostPort(bridge.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	sess := &session.Session{
		ID: "ab12", FullID: s.hostname + "-ab12", Hostname: s.hostname, State: session.StateRunning,
		OneShot: true, BackendFamily: "pi", TmuxSession: "cs-finish-signal-test-ab12", ChannelPort: port,
	}
	if err := sm.SaveSession(sess); err != nil {
		t.Fatal(err)
	}
	path := sm.FinishSignalPath(sess)
	if err := os.MkdirAll(path[:strings.LastIndex(path, "/")], 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("done\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, sess.FullID, &posts
}

func TestChannelSendToASignalledWorkerIsRefusedWithTheReason(t *testing.T) {
	s, id, posts := signalledServer(t)
	rr := httptest.NewRecorder()
	s.handleChannelSend(rr, httptest.NewRequest(http.MethodPost, "/api/channel/send",
		strings.NewReader(`{"session_id":"`+id+`","text":"MSG-channel"}`)))
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "said it is finished") {
		t.Errorf("answer = %d %q, want 409 with the reason", rr.Code, rr.Body.String())
	}
	if n := posts.Load(); n != 0 {
		t.Errorf("the channel bridge got %d messages, want 0", n)
	}
}

func TestSessionSendAndSendkeyToASignalledWorkerSayWhy(t *testing.T) {
	s, id, _ := signalledServer(t)
	rr := httptest.NewRecorder()
	s.handleSessionSend(rr, httptest.NewRequest(http.MethodPost, "/api/sessions/send",
		strings.NewReader(`{"session_id":"`+id+`","text":"MSG-rest","source":"mcp"}`)))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "said it is finished") {
		t.Errorf("send answer = %d %q, want a refusal with the reason", rr.Code, rr.Body.String())
	}
	for name, got := range map[string]string{
		"sendkey": renderedReply(t, s.executeCommand(router.Command{}, "sendkey "+id+": Enter", "test")),
		"send":    renderedReply(t, s.executeCommand(router.Command{Type: router.CmdSend, SessionID: id, Text: "MSG-command"}, "", "test")),
	} {
		if !strings.HasPrefix(got, "Error: not delivered") {
			t.Errorf("%s answer = %q, want the reason", name, got)
		}
	}
}
