package observer

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/alerts"
)

func requireObserverAlert(t *testing.T, a *alerts.Alert, code string, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if a.Code != code || a.Level != level || !reflect.DeepEqual(a.Args, args) {
		t.Fatalf("alert = code %q level %q args %q, want code %q level %q args %q", a.Code, a.Level, a.Args, code, level, args)
	}
	gt, gb, ok := alerts.Render(a.Code, a.Args)
	if !ok || gt != title || gb != body {
		t.Fatalf("English = %q / %q (ok %v), want %q / %q", gt, gb, ok, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimePeerSilenceAlertsCarryTheirCodeAndValues(t *testing.T) {
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := &PeerRegistry{peers: map[string]*PeerEntry{"edge-1": {Name: "edge-1", RegisteredAt: silenceT0, LastPushAt: silenceT0}}}
	w := NewPeerSilenceWatcher(reg, store, func() int { return 10 }, func() time.Time { return silenceT0 })
	w.Check(silenceT0.Add(25 * time.Minute))
	got := store.List()
	if len(got) != 1 {
		t.Fatalf("alerts = %d, want 1", len(got))
	}
	requireObserverAlert(t, got[0], "observer_peer_silent", alerts.LevelWarn, []string{"edge-1", "25m0s", "10m0s", "2026-01-01T12:00:00Z"},
		"Observer peer silent: edge-1",
		`Peer "edge-1" has not pushed stats for 25m0s (threshold 10m0s). Last push: 2026-01-01T12:00:00Z.`)
	reg.peers["edge-1"].LastPushAt = silenceT0.Add(26 * time.Minute)
	w.Check(silenceT0.Add(27 * time.Minute))
	got = store.List()
	if len(got) != 2 {
		t.Fatalf("alerts = %d, want 2", len(got))
	}
	requireObserverAlert(t, got[0], "observer_peer_recovered", alerts.LevelInfo, []string{"edge-1"},
		"Observer peer recovered: edge-1", `Peer "edge-1" is pushing stats again.`)
}
