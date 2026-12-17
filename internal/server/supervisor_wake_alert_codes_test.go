package server

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/supervisorloop"
)

type noticeSource struct {
	*fakeEventSource
	mu  *sync.Mutex
	got *[]alerts.Notice
}

func (s noticeSource) AlertSink() alerts.Sink {
	return func(n alerts.Notice) string {
		s.mu.Lock()
		defer s.mu.Unlock()
		*s.got = append(*s.got, n)
		return "a1"
	}
}

func bootWakeNotices(t *testing.T, path string) []alerts.Notice {
	t.Helper()
	var mu sync.Mutex
	var got []alerts.Notice
	w := wakeOn(wakeEvent.Kind)
	w.CoalesceSeconds = 30
	ctl := NewSupervisorWakeController(SupervisorWakeControllerConfig{
		Subscriber: noticeSource{&fakeEventSource{}, &mu, &got},
		Settings: func() supervisorloop.Settings {
			s := supervisorloop.DefaultSettings()
			s.Wake = w
			return s
		},
		Run:       func(supervisorloop.WakeBatch) {},
		Session:   func() string { return "sup" },
		SendInput: func(_, _ string) error { return nil },
		Clock:     &heldWakeClock{}, MemoryPath: path,
	})
	t.Cleanup(ctl.Close)
	mu.Lock()
	defer mu.Unlock()
	return append([]alerts.Notice(nil), got...)
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDamagedWakeMemoryAlertsKeepTheirEnglish(t *testing.T) {
	t.Run("kept aside", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "supervisor_wake_memory.json")
		if err := os.WriteFile(path, []byte("{ not the wake memory"), 0o600); err != nil {
			t.Fatal(err)
		}
		first := bootWake(t, path)
		aside, err := filepath.Glob(path + ".damaged-*")
		if err != nil || len(aside) != 1 {
			t.Fatalf("damaged files kept aside: %v %v", aside, err)
		}
		_, _, got := first.got()
		prefix := "error|Supervisor wake: saved wakes could not be read|the saved wake memory could not be loaded: "
		suffix := ". The file is kept unchanged as " + aside[0] + ". Its waiting wakes are not typed, and a wake typed before can be typed once more. New wakes are saved again."
		if len(got) != 1 || !strings.HasPrefix(got[0], prefix) || !strings.HasSuffix(got[0], suffix) {
			t.Fatalf("alerts = %q", got)
		}
	})
	t.Run("left in place", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "supervisor_wake_memory.json")
		if err := os.WriteFile(path, []byte("{ damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		r := bootWake(t, path)
		_, _, got := r.got()
		prefix := "error|Supervisor wake: saved wakes could not be read|the saved wake memory could not be loaded: "
		if len(got) != 1 || !strings.HasPrefix(got[0], prefix) || !strings.Contains(got[0], ". It could not be set aside (") ||
			!strings.HasSuffix(got[0], "), so it is left unchanged and wakes are not saved: a restart will lose them.") {
			t.Fatalf("alerts = %q", got)
		}
	})
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestDamagedWakeMemoryAlertsRaiseTheirCodes(t *testing.T) {
	t.Run("kept aside", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "supervisor_wake_memory.json")
		if err := os.WriteFile(path, []byte("{ not the wake memory"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := bootWakeNotices(t, path)
		aside, _ := filepath.Glob(path + ".damaged-*")
		if len(got) != 1 || len(aside) != 1 || got[0].Code() != "supervisor_wake_memory_set_aside" || got[0].Level() != alerts.LevelError ||
			len(got[0].Args()) != 2 || got[0].Args()[1] != aside[0] {
			t.Fatalf("notices = %v, aside = %v", got, aside)
		}
	})
	t.Run("left in place", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "supervisor_wake_memory.json")
		if err := os.WriteFile(path, []byte("{ damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		got := bootWakeNotices(t, path)
		if len(got) != 1 || got[0].Code() != "supervisor_wake_memory_left_in_place" || got[0].Level() != alerts.LevelError || len(got[0].Args()) != 2 {
			t.Fatalf("notices = %v", got)
		}
	})
}
