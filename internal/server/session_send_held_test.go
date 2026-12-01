package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

// POST /api/sessions/send from a sender that is not a person is accepted and
// held when the input box is not free; a person's send goes through.
func TestSessionSend_HeldAnswersAcceptedWithTheSchedule(t *testing.T) {
	s := newTestServer(t, nil, nil)
	store, err := session.NewScheduleStore(filepath.Join(t.TempDir(), "schedule.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.manager.SetScheduleStore(store)
	if err := s.manager.SaveSession(&session.Session{ID: "ab12", FullID: "testhost-ab12", TmuxSession: "cs-ab12",
		BackendFamily: "shell", State: session.StateRunning, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	post := func(source string) (int, map[string]any) {
		rr := httptest.NewRecorder()
		body := `{"session_id":"testhost-ab12","text":"hello","source":"` + source + `"}`
		s.handleSessionSend(rr, httptest.NewRequest(http.MethodPost, "/api/sessions/send", strings.NewReader(body)))
		out := map[string]any{}
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}
	code, out := post(session.SessionCLIInputSource)
	if code != http.StatusAccepted || out["held"] != true || out["ok"] != false {
		t.Fatalf("status %d body %v, want 202 held", code, out)
	}
	id, _ := out["schedule_id"].(string)
	if sc, ok := store.Get(id); !ok || sc.RearmState != session.RearmStateWaitingInputBox {
		t.Errorf("schedule %q not waiting: %+v", id, sc)
	}
	if code, out := post("cli"); code != http.StatusOK || out["ok"] != true {
		t.Errorf("a person's send: status %d body %v", code, out)
	}
}
