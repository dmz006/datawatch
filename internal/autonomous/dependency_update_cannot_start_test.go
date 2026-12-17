// A weekly run that cannot start raises one alert per scheduled time, and the
// last run read carries the reported outcome.
package autonomous

import (
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

func alertTitles(h *duHarness) *[]string {
	var got []string
	h.c.alertFn = func(n alerts.Notice) string {
		title, body := n.Text()
		got = append(got, title+" | "+body)
		return ""
	}
	return &got
}

// 2026-11-16 and 2026-11-23 are Mondays; the default schedule is monday 05:00.
func TestDependencyUpdateAlertsWhenPreviousRunUnfinished(t *testing.T) {
	dir := t.TempDir()
	h := newDUHarness(t, dir)
	alerts := alertTitles(h)
	h.tick("2026-11-14 20:00")
	h.tick("2026-11-16 05:00") // creates the first Automaton, which stays a draft
	if len(*alerts) != 0 {
		t.Fatalf("alert on a normal start: %v", *alerts)
	}
	h.tick("2026-11-23 05:00")
	h.tick("2026-11-23 05:05")
	if len(*alerts) != 1 {
		t.Fatalf("want one alert for the skipped week, got %v", *alerts)
	}
	id := h.m.store.ListPRDs()[0].ID
	if !strings.Contains((*alerts)[0], "could not start") || !strings.Contains((*alerts)[0], id) || !strings.Contains((*alerts)[0], "draft") {
		t.Fatalf("alert does not say what blocks the run: %v", *alerts)
	}
	// A restart does not alert the same scheduled time again.
	h2 := newDUHarness(t, dir)
	alerts2 := alertTitles(h2)
	h2.tick("2026-11-23 06:00")
	if len(*alerts2) != 0 {
		t.Fatalf("alerted again after restart: %v", *alerts2)
	}
	h2.tick("2026-11-30 05:00")
	if len(*alerts2) != 1 {
		t.Fatalf("want one alert for the next skipped week, got %v", *alerts2)
	}
}

func TestDependencyUpdateAlertsWhenAutomatonCannotBeCreated(t *testing.T) {
	h := newDUHarness(t, t.TempDir())
	alerts := alertTitles(h)
	h.tick("2026-11-14 20:00")
	delete(h.m.templates.templates, TemplateDependencyUpdate)
	h.tick("2026-11-16 05:00")
	h.tick("2026-11-16 05:02")
	h.tick("2026-11-17 05:00")
	if len(*alerts) != 1 || !strings.Contains((*alerts)[0], "could not start") {
		t.Fatalf("want one could-not-start alert, got %v", *alerts)
	}
}

func TestDependencyUpdateRunCarriesReportedOutcome(t *testing.T) {
	h := newDUHarness(t, t.TempDir())
	h.tick("2026-11-14 20:00")
	h.tick("2026-11-16 05:00")
	if got := h.c.DependencyUpdateRun().Outcome; got != "" {
		t.Fatalf("outcome before the run ended: %q", got)
	}
	prd := h.m.store.ListPRDs()[0]
	h.m.store.WithLock(func() { prd.Status = PRDCancelled })
	h.tick("2026-11-16 06:00")
	if got := h.c.DependencyUpdateRun().Outcome; got != DependencyUpdateNeedsAttention {
		t.Fatalf("outcome = %q", got)
	}
}
