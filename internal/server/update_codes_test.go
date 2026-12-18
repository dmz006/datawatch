package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var updateFlowKeys = []string{
	"daemon_reply_update_installing",
	"update_overlay_title",
	"update_phase_starting",
	"update_phase_downloading",
	"update_phase_installed",
	"update_phase_restarting",
	"update_phase_failed",
	"update_failed_generic",
	"update_progress_pct",
	"update_progress_unknown_total",
	"update_available_line",
	"update_up_to_date_line",
	"update_already_current_line",
	"update_downloading_wait",
	"update_installing_toast",
	"update_failed_line",
	"restart_toast_restarting",
	"restart_failed_title",
}

func jsonKeys(t *testing.T, v any) ([]string, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return sortedKeys(m), m
}

func updateProgressFrame(t *testing.T, conn *websocket.Conn) map[string]any {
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
		if json.Unmarshal(raw, &f) == nil && f.Type == "update_progress" {
			return f.Data
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesInstallingBodyIsCodeAndArgsWithoutAMessage(t *testing.T) {
	keys, m := jsonKeys(t, updateInstallingBody("test-ver"))
	if !reflect.DeepEqual(keys, []string{"args", "code", "status", "version"}) {
		t.Fatalf("installing body keys = %v, want args code status version", keys)
	}
	if m["status"] != "installing" || m["version"] != "test-ver" || m["code"] != "update_installing" || !reflect.DeepEqual(m["args"], []any{"test-ver"}) {
		t.Errorf("installing body = %v", m)
	}
	got, ok := renderReply("update_installing", []string{"test-ver"})
	if !ok || got != "Downloading vtest-ver… daemon will restart automatically." {
		t.Errorf("update_installing renders %q (ok=%v)", got, ok)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesFailedFrameIsCodeAndArgsWithoutAnError(t *testing.T) {
	keys, m := jsonKeys(t, updateFailedFrame("1.2.3", "disk full"))
	if !reflect.DeepEqual(keys, []string{"args", "code", "phase", "version"}) {
		t.Fatalf("failed frame keys = %v, want args code phase version", keys)
	}
	if m["phase"] != "failed" || m["version"] != "1.2.3" || m["code"] != "update_failed" || !reflect.DeepEqual(m["args"], []any{"disk full"}) {
		t.Errorf("failed frame = %v", m)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesAnswerAndFailedFrameOverTheRealHandler(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	settleWS(t, conn)
	s.latestVersion = func() (string, error) { return "99.0.0", nil }
	s.installUpdate = func(_ string, progress func(int64, int64)) error {
		progress(50, 100)
		return errors.New("disk full")
	}

	rec := httptest.NewRecorder()
	s.handleUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sortedKeys(body), []string{"args", "code", "status", "version"}) ||
		body["status"] != "installing" || body["version"] != "99.0.0" || body["code"] != "update_installing" || !reflect.DeepEqual(body["args"], []any{"99.0.0"}) {
		t.Errorf("POST /api/update answered %v", body)
	}

	starting := updateProgressFrame(t, conn)
	if !reflect.DeepEqual(starting, map[string]any{"version": "99.0.0", "phase": "starting", "downloaded": float64(0), "total": float64(0)}) {
		t.Errorf("starting frame = %v", starting)
	}
	downloading := updateProgressFrame(t, conn)
	if !reflect.DeepEqual(downloading, map[string]any{"version": "99.0.0", "phase": "downloading", "downloaded": float64(50), "total": float64(100)}) {
		t.Errorf("downloading frame = %v", downloading)
	}
	failed := updateProgressFrame(t, conn)
	if !reflect.DeepEqual(failed, map[string]any{"version": "99.0.0", "phase": "failed", "code": "update_failed", "args": []any{"disk full"}}) {
		t.Errorf("failed frame = %v", failed)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesInstalledAndRestartingFramesStayAsTheyWere(t *testing.T) {
	s, srv := newWSTestServer(t)
	conn := dialReplyWS(t, s, srv.URL)
	settleWS(t, conn)
	s.latestVersion = func() (string, error) { return "99.0.0", nil }
	s.restartForceFn = func(bool) {}
	s.autonomousMgr = guardReportAPI{rep: needsForceReport()}
	s.installUpdate = func(string, func(int64, int64)) error { return nil }

	s.handleUpdate(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/update", nil))
	updateProgressFrame(t, conn)
	installed := updateProgressFrame(t, conn)
	if !reflect.DeepEqual(installed, map[string]any{"version": "99.0.0", "phase": "installed"}) {
		t.Errorf("installed frame = %v", installed)
	}
	restarting := updateProgressFrame(t, conn)
	if !reflect.DeepEqual(restarting, map[string]any{"version": "99.0.0", "phase": "restarting"}) {
		t.Errorf("restarting frame = %v", restarting)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesUpToDateAnswerIsUnchanged(t *testing.T) {
	s, _ := newWSTestServer(t)
	s.latestVersion = func() (string, error) { return Version, nil }
	s.installUpdate = func(string, func(int64, int64)) error {
		t.Error("installUpdate must not run when the daemon is current")
		return nil
	}
	rec := httptest.NewRecorder()
	s.handleUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body, map[string]any{"status": "up_to_date", "version": Version}) {
		t.Errorf("up_to_date answer = %v", body)
	}
}

var updatePlaceholderRe = regexp.MustCompile(`%\d+\$[sd]`)

func placeholderList(s string) []string {
	return updatePlaceholderRe.FindAllString(s, -1)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestUpdateCodesLocaleBlockIsInEveryBundleTranslatedWithTheSamePlaceholders(t *testing.T) {
	en := loadLocaleBundle(t, "en")
	for _, key := range updateFlowKeys {
		enValue, ok := en[key]
		if !ok || enValue == "" {
			t.Errorf("en.json has no value for %s", key)
			continue
		}
		for _, lang := range []string{"de", "es", "fr", "ja"} {
			value, ok := loadLocaleBundle(t, lang)[key]
			if !ok || value == "" {
				t.Errorf("%s.json has no value for %s", lang, key)
				continue
			}
			if value == enValue {
				t.Errorf("%s.json %s is the English text %q", lang, key, value)
			}
			if !reflect.DeepEqual(placeholderList(value), placeholderList(enValue)) {
				t.Errorf("%s.json %s has placeholders %v, en has %v", lang, key, placeholderList(value), placeholderList(enValue))
			}
		}
	}
}
