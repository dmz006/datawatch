package main

import (
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestApnsAlertPayloadCarriesTheEnglishOfTheCatalog(t *testing.T) {
	store, err := alertspkg.NewStore(t.TempDir() + "/alerts.json")
	if err != nil {
		t.Fatal(err)
	}
	a := store.AddSystemNotice(alertspkg.ExternalNotice(alertspkg.LevelWarn, "Disk full", "on /data"))
	p := apnsAlertPayload(a)
	if p.Title != "Disk full" || p.Body != "on /data" {
		t.Errorf("payload = %+v, want the English title and body", p)
	}
	if p.Title == a.Code || p.Body == a.Code {
		t.Error("the code was sent as the push text")
	}
}
