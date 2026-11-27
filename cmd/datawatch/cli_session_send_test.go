package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// A send from inside a session is not a person's, and the sender is told when
// it is held or refused.
func TestSessionSend_SourceAndWhatTheSenderIsTold(t *testing.T) {
	t.Setenv("DATAWATCH_SESSION_ID", "")
	if got := cliSendSource(); got != "cli" || session.IsAutomatedInputSource(got) {
		t.Errorf("a person's shell sends as %q", got)
	}
	t.Setenv("DATAWATCH_SESSION_ID", "host-ab12")
	if got := cliSendSource(); !session.IsAutomatedInputSource(got) {
		t.Errorf("a session sends as %q, which is not held to the check", got)
	}
	for name, tc := range map[string]struct {
		status          int
		body            string
		held, errorText string
	}{
		"typed":   {200, `{"ok":true}`, "", ""},
		"held":    {202, `{"ok":false,"held":true,"schedule_id":"ab","error":"not typed yet: held as ab"}`, "held as ab", ""},
		"refused": {400, `{"ok":false,"error":"session x cannot accept input"}`, "", "cannot accept input"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		reached, held, err := trySessionSend(&config.Config{}, srv.URL, []byte(`{}`))
		srv.Close()
		if !reached || !strings.Contains(held, tc.held) || (tc.held == "") != (held == "") {
			t.Errorf("%s: reached=%v held=%q", name, reached, held)
		}
		if (tc.errorText == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.errorText)) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}
