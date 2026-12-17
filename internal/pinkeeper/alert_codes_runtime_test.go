package pinkeeper

import (
	"reflect"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeRepinAlertCarriesItsCodeAndValues(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replaced []string
		code     string
		args     []string
		body     string
	}{
		{"nothing took its place", nil, "pinkeeper_repinned", []string{testModel, "gpu1"},
			"Ollama on node gpu1 had no " + testModel + " loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned."},
		{"other models took its place", []string{"mistral", "phi"}, "pinkeeper_repinned_replaced", []string{testModel, "gpu1", "mistral, phi"},
			"Ollama on node gpu1 had no " + testModel + " loaded, so datawatch loaded it again with keep_alive -1 to keep it pinned. It had been replaced by mistral, phi."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newAlertStore(t)
			k := newKeeper(newFakeOllama(t), store, &logRecorder{}, func(string) bool { return false })
			k.alert(tc.replaced)
			got := store.List()
			if len(got) != 1 {
				t.Fatalf("alerts = %d, want 1", len(got))
			}
			a := got[0]
			if a.Code != tc.code || a.Level != alerts.LevelWarn || a.Source != "system" || !reflect.DeepEqual(a.Args, tc.args) {
				t.Fatalf("alert = code %q level %q source %q args %q", a.Code, a.Level, a.Source, a.Args)
			}
			title, body, ok := alerts.Render(a.Code, a.Args)
			wantTitle := "Repinned " + testModel + " on gpu1 — it had been evicted"
			if !ok || title != wantTitle || body != tc.body {
				t.Fatalf("English = %q / %q, want %q / %q", title, body, wantTitle, tc.body)
			}
		})
	}
}
