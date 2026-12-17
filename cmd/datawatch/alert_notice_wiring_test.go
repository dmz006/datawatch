package main

import (
	"path/filepath"
	"reflect"
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeJudgeAlertReachesTheManagerSinkAsExternalWithItsLevel(t *testing.T) {
	mgr, err := autonomouspkg.NewManager(t.TempDir(), autonomouspkg.DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []alertspkg.Notice
	mgr.SetAlertSink(func(n alertspkg.Notice) string {
		got = append(got, n)
		return "a1"
	})
	emitJudgeAlert(mgr, alertspkg.ExternalNotice(alertspkg.LevelWarn, "Judge slow", "took too long"))
	emitJudgeAlert(mgr, alertspkg.ExternalNotice(alertspkg.LevelError, "Judge held", "held after retries"))
	if len(got) != 2 {
		t.Fatalf("sink took %d notices, want 2", len(got))
	}
	for i, want := range []struct {
		level       alertspkg.Level
		title, body string
	}{{alertspkg.LevelWarn, "Judge slow", "took too long"}, {alertspkg.LevelError, "Judge held", "held after retries"}} {
		if got[i].Code() != "external" || got[i].Level() != want.level || !reflect.DeepEqual(got[i].Args(), []string{want.title, want.body}) {
			t.Fatalf("notice %d = %q %q %q, want external %q [%q %q]", i, got[i].Code(), got[i].Level(), got[i].Args(), want.level, want.title, want.body)
		}
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeLifecycleAndHostLoadSinksStoreTheNoticeAsGiven(t *testing.T) {
	store, err := alertspkg.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	lifecycleAlertSink(store)(alertspkg.ExternalNotice(alertspkg.LevelInfo, "prd.done", "PRD prd-1: running -> done"))
	hostLoadAlertSink(store)(alertspkg.ExternalNotice(alertspkg.LevelWarn, "Host load high", "details"))
	all := store.List()
	if len(all) != 2 {
		t.Fatalf("store holds %d alerts, want 2", len(all))
	}
	byTitle := map[string]*alertspkg.Alert{}
	for _, a := range all {
		if a.Code != "external" || len(a.Args) != 2 {
			t.Fatalf("alert %s = code %q args %q, want external with two args", a.ID, a.Code, a.Args)
		}
		byTitle[a.Args[0]] = a
	}
	if a := byTitle["prd.done"]; a == nil || a.Level != alertspkg.LevelInfo || !a.SkipCommFanout || a.Args[1] != "PRD prd-1: running -> done" {
		t.Fatalf("lifecycle alert = %+v", a)
	}
	if a := byTitle["Host load high"]; a == nil || a.Level != alertspkg.LevelWarn || a.SkipCommFanout || a.Args[1] != "details" {
		t.Fatalf("host load alert = %+v", a)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertNoticeSystemAlertSinkStoresOneExternalAlertAndReturnsItsID(t *testing.T) {
	store, err := alertspkg.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	id := systemAlertSink(store)(alertspkg.ExternalNotice(alertspkg.LevelError, "Gate held", "the gate failed twice"))
	all := store.List()
	if len(all) != 1 || id == "" || all[0].ID != id {
		t.Fatalf("id %q, stored %+v; want one alert with that id", id, all)
	}
	if a := all[0]; a.Code != "external" || a.Level != alertspkg.LevelError || a.SessionID != "" || !reflect.DeepEqual(a.Args, []string{"Gate held", "the gate failed twice"}) {
		t.Fatalf("stored alert = %+v", a)
	}
}
