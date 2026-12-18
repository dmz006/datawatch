package inboundq

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
)

func collectNotices(q *Queue) *[]alertspkg.Notice {
	var got []alertspkg.Notice
	q.SetAlert(func(n alertspkg.Notice) { got = append(got, n) })
	return &got
}

func requireInboundNotice(t *testing.T, n alertspkg.Notice, code string, args []string, title, body string) {
	t.Helper()
	if n.Code() != code || n.Level() != alertspkg.LevelWarn || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want code %q level warn args %q", n.Code(), n.Level(), n.Args(), code, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("English = %q / %q, want %q / %q", gt, gb, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeInboundQueueAlertsCarryTheirCodeAndValues(t *testing.T) {
	t.Run("saved file unreadable", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "q.json")
		if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		q, err := Open(p, nil, 4)
		if err != nil {
			t.Fatal(err)
		}
		got := collectNotices(q)
		if len(*got) != 1 {
			t.Fatalf("notices = %d, want 1", len(*got))
		}
		detail := (*got)[0].Args()[1]
		requireInboundNotice(t, (*got)[0], "inbound_queue_unreadable", []string{p, detail, p + ".unreadable"},
			"Saved inbound items could not be read",
			p+" could not be read ("+detail+"). It was kept as "+p+".unreadable and the queue started empty.")
		if detail == "" {
			t.Fatal("the read error is not one of the values")
		}
	})
	t.Run("started item paused after a restart", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "q.json")
		q, _ := Open(p, nil, 4)
		_, _ = q.Add("a", []byte(`1`))
		if err := q.Start("a"); err != nil {
			t.Fatal(err)
		}
		q2, _ := Open(p, nil, 4)
		got := collectNotices(q2)
		q2.Recover()
		reason := q2.Paused()[0].Paused
		requireInboundNotice(t, (*got)[0], "inbound_item_paused", []string{"a", p, reason},
			"Saved inbound item paused", "Item a in "+p+" is paused: "+reason+".")
	})
	t.Run("item paused before a sink is set is held", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "q.json")
		q, _ := Open(p, nil, 4)
		_, _ = q.Add("a", []byte(`1`))
		if err := q.Start("a"); err != nil {
			t.Fatal(err)
		}
		q2, _ := Open(p, nil, 4)
		q2.Recover()
		got := collectNotices(q2)
		if len(*got) != 1 {
			t.Fatalf("notices after the sink was set = %d, want the 1 held", len(*got))
		}
		requireInboundNotice(t, (*got)[0], "inbound_item_paused", []string{"a", p, q2.Paused()[0].Paused},
			"Saved inbound item paused", "Item a in "+p+" is paused: "+q2.Paused()[0].Paused+".")
	})
	t.Run("item set aside", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "q.json")
		q, _ := Open(p, nil, 4)
		got := collectNotices(q)
		_, _ = q.Add("a", []byte(`"x"`))
		if err := q.SetAside("a", "unreadable saved item"); err != nil {
			t.Fatal(err)
		}
		requireInboundNotice(t, (*got)[0], "inbound_item_set_aside", []string{"a", p, "unreadable saved item"},
			"Saved inbound item set aside", "Item a in "+p+" is set aside: unreadable saved item.")
	})
}
