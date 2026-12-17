package plugins

import (
	"context"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/dmz006/datawatch/internal/alerts"
)

type noticeLog struct {
	mu  sync.Mutex
	got []alerts.Notice
}

func (l *noticeLog) add(n alerts.Notice) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, n)
}

func (l *noticeLog) last(t *testing.T) alerts.Notice {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.got) == 0 {
		t.Fatal("no alert was raised")
	}
	return l.got[len(l.got)-1]
}

func requireNotice(t *testing.T, n alerts.Notice, code string, level alerts.Level, args []string, title, body string) {
	t.Helper()
	if n.Code() != code || n.Level() != level || !reflect.DeepEqual(n.Args(), args) {
		t.Fatalf("notice = code %q level %q args %q, want code %q level %q args %q", n.Code(), n.Level(), n.Args(), code, level, args)
	}
	if gt, gb := n.Text(); gt != title || gb != body {
		t.Fatalf("English = %q / %q, want %q / %q", gt, gb, title, body)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeServiceEventsCarryTheirCodeAndValues(t *testing.T) {
	log := &noticeLog{}
	r := NewServiceEventRecorder(ServiceEventOptions{Alert: log.add})

	for i := 0; i < 3; i++ {
		r.RecordHealthProbe("memos", false)
	}
	requireNotice(t, log.last(t), "plugin_service_down", alerts.LevelWarn, []string{"memos", "3", "3"},
		"Plugin memos is down",
		"The memos service failed 3 health checks in a row (the limit is 3) and datawatch is treating it as down. Next: confirm the memos service is running and reachable from this machine, then wait for the recovery alert.")
	r.RecordHealthProbe("memos", true)
	requireNotice(t, log.last(t), "plugin_service_back_up", alerts.LevelInfo, []string{"memos", "3"},
		"Plugin memos is back up",
		"The memos service passed its health check again after 3 failed checks. Next: nothing to do — the service is back up.")

	r.RecordHTTPStatus("memos", "probe", 401)
	requireNotice(t, log.last(t), "plugin_service_token_rejected", alerts.LevelWarn, []string{"memos", "probe", "401"},
		"Plugin memos token rejected",
		"The memos service answered the probe with HTTP 401 (authenticating or authorisation refused). Next: check the memos token in Settings and update it if it has expired.")
	r.RecordHTTPStatus("memos", "probe", 200)
	requireNotice(t, log.last(t), "plugin_service_token_accepted", alerts.LevelInfo, []string{"memos"},
		"Plugin memos token accepted again",
		"The memos service accepted its token again. Next: nothing to do — the earlier refusal has cleared.")

	r.RecordBacklogCount("memos", 10)
	r.RecordBacklogCount("memos", 20)
	r.RecordBacklogCount("memos", 30)
	r.RecordBacklogCount("memos", 40)
	requireNotice(t, log.last(t), "plugin_service_backlog_growing", alerts.LevelWarn, []string{"memos", "3", "1", "40"},
		"Plugin memos backlog is growing",
		"The memos enrichment backlog has risen 3 pulls in a row (by at least 1 items per pull) and now holds 40 pending. Next: open memos in Settings and check its processing rate and queue, or raise its worker count.")
	r.RecordBacklogCount("memos", 12)
	requireNotice(t, log.last(t), "plugin_service_backlog_stopped", alerts.LevelInfo, []string{"memos", "12"},
		"Plugin memos backlog stopped rising",
		"The memos enrichment backlog stopped rising — the latest pull shows 12 pending. Next: nothing to do — the backlog condition is lifted.")

	r.RecordModelNode("memos", "llama3", false)
	requireNotice(t, log.last(t), "plugin_service_model_node_unreachable", alerts.LevelWarn, []string{"memos", "llama3"},
		"Plugin memos model node unreachable",
		"The Ollama node running llama3 for memos did not answer its reachability check. Next: confirm the Ollama service on that node is running and that the model llama3 is loaded there.")
	r.RecordModelNode("memos", "llama3", true)
	requireNotice(t, log.last(t), "plugin_service_model_node_reachable", alerts.LevelInfo, []string{"memos", "llama3"},
		"Plugin memos model node is reachable again",
		"The Ollama node running llama3 for memos is answering again. Next: nothing to do — the node is reachable.")
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimeDefaultServiceEventSinkReachesTheGlobalStoreWithTheCode(t *testing.T) {
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	alerts.SetGlobal(store)
	t.Cleanup(func() { alerts.SetGlobal(nil) })
	r := NewServiceEventRecorder(ServiceEventOptions{})
	for i := 0; i < 3; i++ {
		r.RecordHealthProbe("memos", false)
	}
	got := store.List()
	if len(got) != 1 || got[0].Code != "plugin_service_down" || got[0].Source != "system" || got[0].Level != alerts.LevelWarn || !reflect.DeepEqual(got[0].Args, []string{"memos", "3", "3"}) {
		t.Fatalf("alerts = %+v", got)
	}
}

// Source: AGENT.md "Localization Rule": every user-facing string is a locale key shown through t(); operator decision 2026-12-16 q-18f1d907fc124bc28106: a code and values instead of a sentence, no compatibility
func TestAlertSitesRuntimePluginInvocationFailedAlertCarriesItsCode(t *testing.T) {
	store, err := alerts.NewStore(filepath.Join(t.TempDir(), "alerts.json"))
	if err != nil {
		t.Fatal(err)
	}
	alerts.SetGlobal(store)
	t.Cleanup(func() { alerts.SetGlobal(nil) })
	r, err := NewRegistry(Config{Enabled: true, Dir: t.TempDir(), TimeoutMs: 2000})
	if err != nil {
		t.Fatal(err)
	}
	r.byName["elsewhere"] = &Plugin{Manifest: Manifest{Name: "scanner", Hooks: []string{string(HookPostSessionOutput)}}, Enabled: true}
	if _, err := r.Fanout(context.Background(), HookPostSessionOutput, Request{Line: "x"}); err == nil {
		t.Fatal("Fanout returned no error for a plugin that cannot be found")
	}
	got := store.List()
	if len(got) != 1 {
		t.Fatalf("alerts = %d, want 1", len(got))
	}
	a := got[0]
	if a.Code != "plugin_invocation_failed" || a.Level != alerts.LevelWarn || !reflect.DeepEqual(a.Args, []string{"scanner", "post_session_output", `plugin "scanner" not found`}) {
		t.Fatalf("alert = code %q level %q args %q", a.Code, a.Level, a.Args)
	}
	if title, body, _ := alerts.Render(a.Code, a.Args); title != "Plugin invocation failed" || body != `plugin "scanner" hook "post_session_output": plugin "scanner" not found` {
		t.Fatalf("English = %q / %q", title, body)
	}
}
