package autonomous

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/capacity"
)

type capWatchPool struct {
	name        string
	limit, held int
}

type capWatchWorker struct {
	family   string
	alive    bool
	operator bool
}

func capWatchFindings(t *testing.T, pools []capWatchPool, workers []capWatchWorker) map[string][]string {
	t.Helper()
	m := newEmitManager(t, DefaultConfig(), nil)
	led := capacity.New(capacity.Options{})
	for _, p := range pools {
		led.SetLimit(p.name, p.limit)
		for i := 0; i < p.held; i++ {
			led.Adopt(capacity.Request{Holder: fmt.Sprintf("%s-h%d", p.name, i), PRDID: "prd", Pools: []string{p.name}}, fmt.Sprintf("%s-lease%d", p.name, i))
		}
	}
	m.SetCapacity(led, func(string, string) ([]string, string) { return nil, "" })

	var infos []SessionInfo
	family := map[string]string{}
	for i, w := range workers {
		id := fmt.Sprintf("worker-%d", i)
		info := SessionInfo{ID: id, Name: "autonomous:task " + id, PRDID: "prd", TaskID: "t" + id, Alive: w.alive}
		if w.operator {
			info = SessionInfo{ID: id, Name: "my session", Alive: w.alive}
		}
		infos = append(infos, info)
		family[id] = w.family
	}
	m.SetSessionListerFn(func() []SessionInfo { return infos })
	m.SetSessionBackend(func(id string) (string, string) { return family[id], "" })

	got := map[string][]string{}
	for _, f := range m.supervisorWatchRawFindings(time.Now(), SupervisorWatchConfig{}, nil) {
		if f.Text == "" || strings.ContainsAny(f.Text, "\r\n") {
			t.Fatalf("finding %s/%s needs a one-line text, got %q", f.Kind, f.Subject, f.Text)
		}
		got[string(f.Kind)] = append(got[string(f.Kind)], f.Subject)
	}
	for k := range got {
		sort.Strings(got[k])
	}
	return got
}

func capWatchWorkers(family string, n int) []capWatchWorker {
	out := make([]capWatchWorker, n)
	for i := range out {
		out[i] = capWatchWorker{family: family, alive: true}
	}
	return out
}

// Design piece 14: three cases per check; spec: results/K-D1 and the kind table in
// docs/howto/automation-supervisor-watch.md.
func TestSupervisorWatchDetectorCapacityChecks(t *testing.T) {
	const pi, claude = "llm:pi-prompt", "account:claude"
	twoEntries := []capWatchPool{{"llm:claude-code", 1, 1}, {"llm:claude-lean", 1, 1}, {claude, 2, 2}}
	leanOnly := []capWatchPool{{"llm:claude-code", 1, 0}, {"llm:claude-lean", 1, 1}, {claude, 2, 1}}
	cases := []struct {
		name    string
		kind    string
		pools   []capWatchPool
		workers []capWatchWorker
		want    []string
	}{
		{"pool_over fires over the limit", "pool_over", []capWatchPool{{pi, 2, 3}}, nil, []string{pi}},
		{"pool_over quiet under the limit", "pool_over", []capWatchPool{{pi, 2, 1}}, nil, nil},
		{"pool_over quiet exactly on the limit", "pool_over", []capWatchPool{{pi, 2, 2}}, nil, nil},
		{"pool_over one finding per pool", "pool_over", []capWatchPool{{"a", 1, 2}, {"b", 3, 4}}, nil, []string{"a", "b"}},
		{"pool_over skips the host pool", "pool_over", []capWatchPool{{"host", 1, 3}}, nil, nil},
		{"pool_over reads limit 0 as unlimited", "pool_over", []capWatchPool{{pi, 0, 2}}, nil, nil},

		{"claude_over fires over the limit", "claude_over", []capWatchPool{{claude, 2, 0}}, capWatchWorkers("claude-code", 3), []string{"claude-code"}},
		{"claude_over quiet under the limit", "claude_over", []capWatchPool{{claude, 2, 0}}, capWatchWorkers("claude-code", 1), nil},
		{"claude_over quiet exactly on the limit", "claude_over", []capWatchPool{{claude, 2, 0}}, capWatchWorkers("claude-code", 2), nil},
		{"claude_over limit 0 counts as 1", "claude_over", []capWatchPool{{claude, 0, 0}}, capWatchWorkers("claude-code", 2), []string{"claude-code"}},
		{"claude_over absent pool counts as 1", "claude_over", nil, capWatchWorkers("claude-code", 2), []string{"claude-code"}},
		{"claude_over limit 0 quiet with one worker", "claude_over", []capWatchPool{{claude, 0, 0}}, capWatchWorkers("claude-code", 1), nil},
		{"claude_over absent pool quiet with one worker", "claude_over", nil, capWatchWorkers("claude-code", 1), nil},
		{"claude_over ignores other families and dead sessions", "claude_over", []capWatchPool{{claude, 1, 0}},
			append(capWatchWorkers("pi-prompt", 2), capWatchWorker{family: "claude-code"}, capWatchWorker{family: "claude-code", alive: true}), nil},

		{"ledger_mismatch fires with more live than held", "ledger_mismatch", []capWatchPool{{pi, 5, 1}}, capWatchWorkers("pi-prompt", 2), []string{pi}},
		{"ledger_mismatch quiet with more held than live", "ledger_mismatch", []capWatchPool{{pi, 5, 3}}, capWatchWorkers("pi-prompt", 2), nil},
		{"ledger_mismatch quiet exactly equal", "ledger_mismatch", []capWatchPool{{pi, 5, 2}}, capWatchWorkers("pi-prompt", 2), nil},
		{"ledger_mismatch absent pool counts as 0 held", "ledger_mismatch", nil, capWatchWorkers("claude-code", 1), []string{claude}},
		{"ledger_mismatch does not count dead sessions", "ledger_mismatch", []capWatchPool{{claude, 5, 0}}, []capWatchWorker{{family: "claude-code"}}, nil},

		{"claude_over quiet with claude-code and claude-lean workers", "claude_over", twoEntries, capWatchWorkers("claude-code", 2), nil},
		{"ledger_mismatch quiet with claude-code and claude-lean workers", "ledger_mismatch", twoEntries, capWatchWorkers("claude-code", 2), nil},
		{"claude_over quiet with a claude-lean worker only", "claude_over", leanOnly, capWatchWorkers("claude-code", 1), nil},
		{"ledger_mismatch quiet with a claude-lean worker only", "ledger_mismatch", leanOnly, capWatchWorkers("claude-code", 1), nil},
		{"claude_over quiet with operator claude sessions", "claude_over", []capWatchPool{{claude, 1, 0}}, []capWatchWorker{{family: "claude-code", alive: true, operator: true}, {family: "claude-code", alive: true, operator: true}}, nil},
		{"ledger_mismatch quiet with an operator claude session", "ledger_mismatch", nil, []capWatchWorker{{family: "claude-code", alive: true, operator: true}}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := capWatchFindings(t, tc.pools, tc.workers)[tc.kind]
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("%s subjects = %v, want %v", tc.kind, got, tc.want)
			}
		})
	}
}

// K-D1 POOL_OVER and CLAUDE_OVER, design piece 14: the finding text carries the counts in order.
func TestSupervisorWatchDetectorCapacityTexts(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{SupervisorWatchPoolOverText("llm:pi-prompt", 3, 2, []string{"w1", "w2"}), "Pool over its limit: llm:pi-prompt 3 of 2 (holders: w1, w2)"},
		{SupervisorWatchClaudeOverText(3, 2), "Claude workers 3 over the pool limit 2: relaunch paths do not take a lease"},
		{SupervisorWatchLedgerMismatchText("llm:pi-prompt", 1, 2), "Ledger shows llm:pi-prompt 1 held but 2 workers are live: workers started by relaunch, route or adopt paths hold no lease"},
	} {
		if tc.got != tc.want {
			t.Errorf("text = %q, want %q", tc.got, tc.want)
		}
	}
}
