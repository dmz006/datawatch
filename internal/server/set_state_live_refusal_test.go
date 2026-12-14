package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/session"
)

func setStateLiveRefusalPost(t *testing.T, srv *Server, id string, state session.State) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"id": id, "state": string(state)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	rr := httptest.NewRecorder()
	srv.handleSetSessionState(rr, httptest.NewRequest(http.MethodPost, "/api/sessions/state", bytes.NewReader(body)))
	return rr
}

func setStateLiveRefusalRecord(t *testing.T, sm *session.Manager, id string) string {
	t.Helper()
	sess, ok := sm.GetSession(id)
	if !ok {
		t.Fatalf("session %s is gone", id)
	}
	raw, err := json.Marshal(sess)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(raw)
}

// Source: operator decision 2026-12-13, set-state on a live session: killed and failed are refused.
// Stand-in: a fake terminal; release-smoke section 32h is the run on a real daemon.
func TestSetStateLiveRefusalKilledAndFailed(t *testing.T) {
	live := []session.State{session.StateRunning, session.StateWaitingInput, session.StateStalled, session.StateRateLimited}
	for _, from := range live {
		for _, to := range []session.State{session.StateKilled, session.StateFailed} {
			t.Run(string(from)+"/"+string(to), func(t *testing.T) {
				sm, dir, _ := newEndAttrManager(t)
				srv := NewServer(NewHub(), sm, "h", "", nil, nil, "")
				sess := saveEndAttrSession(t, sm, dir, "lr01", from)
				before := setStateLiveRefusalRecord(t, sm, sess.FullID)

				for _, id := range []string{sess.FullID, sess.ID} {
					rr := setStateLiveRefusalPost(t, srv, id, to)
					msg := rr.Body.String()
					if rr.Code != http.StatusBadRequest {
						t.Fatalf("%s: status = %d %q, want 400", id, rr.Code, msg)
					}
					for _, want := range []string{string(from), "kill action", "POST /api/sessions/kill"} {
						if !strings.Contains(msg, want) {
							t.Errorf("%s: message %q does not say %q", id, msg, want)
						}
					}
				}
				if after := setStateLiveRefusalRecord(t, sm, sess.FullID); after != before {
					t.Errorf("record changed:\n before %s\n after  %s", before, after)
				}
			})
		}
	}
}

func TestSetStateLiveRefusalOtherTargetsAsBefore(t *testing.T) {
	cases := []struct{ from, to, want session.State }{
		{session.StateRunning, session.StateWaitingInput, session.StateWaitingInput},
		{session.StateRunning, session.StateComplete, session.StateComplete},
		{session.StateWaitingInput, session.StateRunning, session.StateRunning},
		{session.StateComplete, session.StateFailed, session.StateFailed},
		{session.StateFailed, session.StateKilled, session.StateKilled},
		{session.StateKilled, session.StateFailed, session.StateFailed},
	}
	for _, c := range cases {
		t.Run(string(c.from)+"/"+string(c.to), func(t *testing.T) {
			sm, dir, _ := newEndAttrManager(t)
			srv := NewServer(NewHub(), sm, "h", "", nil, nil, "")
			sess := saveEndAttrSession(t, sm, dir, "lr02", c.from)

			rr := setStateLiveRefusalPost(t, srv, sess.FullID, c.to)
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d %q, want 200", rr.Code, rr.Body.String())
			}
			got, ok := sm.GetSession(sess.FullID)
			if !ok || got.State != c.want {
				t.Fatalf("state = %v, want %s", got, c.want)
			}
		})
	}
}

func TestSetStateLiveRefusalUnknownSession(t *testing.T) {
	sm, dir, _ := newEndAttrManager(t)
	srv := NewServer(NewHub(), sm, "h", "", nil, nil, "")
	saveEndAttrSession(t, sm, dir, "lr03", session.StateRunning)

	for _, to := range []session.State{session.StateKilled, session.StateFailed} {
		if rr := setStateLiveRefusalPost(t, srv, "h-none", to); rr.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d %q, want 404", to, rr.Code, rr.Body.String())
		}
	}
}
