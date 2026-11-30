package main

import (
	"slices"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/session"
)

func TestReusableCheckerAfterRestart(t *testing.T) {
	up := time.Now()
	mk := func(id string, at time.Time) *session.Session {
		return &session.Session{FullID: id, Name: "autonomous:verify:t1", CreatedAt: at}
	}
	all := func(string) bool { return true }
	for name, c := range map[string]struct {
		sessions []*session.Session
		started  []string
		want     string
		ended    []string
	}{
		"left by the restart, never started": {
			sessions: []*session.Session{mk("shell", up.Add(-time.Second))}, ended: []string{"shell"}},
		"left by the restart, started": {
			sessions: []*session.Session{mk("run", up.Add(-time.Minute))}, started: []string{"run"}, want: "run"},
		"a newer bare shell does not hide a started one": {
			sessions: []*session.Session{mk("run", up.Add(-time.Minute)), mk("shell", up.Add(-time.Second))},
			started:  []string{"run"}, want: "run", ended: []string{"shell"}},
		"started by this daemon, still starting": {
			sessions: []*session.Session{mk("new", up.Add(time.Second))}, want: "new"},
	} {
		t.Run(name, func(t *testing.T) {
			var ended []string
			got := reusableChecker(c.sessions, "autonomous:verify:t1", up, all,
				func(id string) bool { return slices.Contains(c.started, id) },
				func(id string) { ended = append(ended, id) })
			if got != c.want || !slices.Equal(ended, c.ended) {
				t.Fatalf("got %q ended %v, want %q ended %v", got, ended, c.want, c.ended)
			}
		})
	}
}
