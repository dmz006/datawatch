package alertrules

import (
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/observer"
)

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestEvaluatorFiresOneWarningNoticeForEachActionKind(t *testing.T) {
	const base = `alert-rule "hot": cpu_pct=90.00 > 50.00 (envelope=env-1)`
	for _, tc := range []struct {
		kind string
		body string
	}{
		{"alert", base},
		{"scale_up", `[scale_up] ` + base + ` — added 2 instance(s) on "node-a"`},
		{"scale_down", `[scale_down] ` + base + ` — removed 2 instance(s) on "node-a"`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			store, err := NewStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			rule := AlertRule{Name: "hot", Enabled: true, Condition: Condition{Metric: "cpu_pct", Operator: ">", Threshold: 50},
				Action: Action{Kind: tc.kind, ScaleTarget: "node-a", ScaleAmount: 2}}
			if err := store.Add(rule); err != nil {
				t.Fatal(err)
			}
			var got []alerts.Notice
			ev := NewEvaluator(store, func() []observer.Envelope { return []observer.Envelope{{ID: "env-1", CPUPct: 90}} },
				func(n alerts.Notice) { got = append(got, n) }, func(string, int) error { return nil })
			ev.evaluate()
			if len(got) != 1 {
				t.Fatalf("%s fired %d notices, want 1", tc.kind, len(got))
			}
			title, body := got[0].Text()
			if got[0].Code() != "external" || got[0].Level() != alerts.LevelWarn || title != "alert-rule: hot" || body != tc.body {
				t.Fatalf("notice = code %q level %q %q / %q, want external warn %q / %q", got[0].Code(), got[0].Level(), title, body, "alert-rule: hot", tc.body)
			}
		})
	}
}
