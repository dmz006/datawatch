package autonomous

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

type nonJSONEntry struct {
	name string
	run  func(m *Manager, id string) error
}

func nonJSONEntries() []nonJSONEntry {
	return []nonJSONEntry{
		{"Decompose", func(m *Manager, id string) error { _, err := m.Decompose(id); return err }},
		{"StreamingCore", func(m *Manager, id string) error { _, err := m.decomposeStreamingCore(id, nil); return err }},
	}
}

type nonJSONPlanner struct {
	mu      sync.Mutex
	replies []string
	specs   []string
}

func (p *nonJSONPlanner) fn(req DecomposeRequest) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.specs = append(p.specs, req.Spec)
	i := len(p.specs) - 1
	if i >= len(p.replies) {
		i = len(p.replies) - 1
	}
	return p.replies[i], nil
}

func (p *nonJSONPlanner) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.specs)
}

func nonJSONSetup(t *testing.T, cfg Config, replies ...string) (*Manager, *PRD, *nonJSONPlanner) {
	t.Helper()
	planner := &nonJSONPlanner{replies: replies}
	m, prd := newDecomposeCovManager(t, "/p", cfg, planner.fn)
	return m, prd, planner
}

func requireNonJSONFinalRecord(t *testing.T, m *Manager, prdID, offending string) {
	t.Helper()
	requireDecomposeFailureState(t, m, prdID, "decompose-parse", offending)
	stored, _ := m.store.GetPRD(prdID)
	fr := stored.LastDecomposeFailure
	if fr.Category != "invalid-response" {
		t.Errorf("Category = %q, want invalid-response", fr.Category)
	}
	if fr.Retryable {
		t.Error("Retryable = true, want false")
	}
	if !strings.HasPrefix(fr.Detail, "decompose output unparseable: ") {
		t.Errorf("Detail = %q, want it to start with the named error text", fr.Detail)
	}
	if got := stored.RetryCountsByCategory["infra"]; got != 0 {
		t.Errorf("infra budget = %d, want 0", got)
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_ThenAPlanAsksAgainWithTheFailure(t *testing.T) {
	for _, entry := range nonJSONEntries() {
		t.Run(entry.name, func(t *testing.T) {
			m, prd, planner := nonJSONSetup(t, DefaultConfig(), "this is not json at all", validPlanJSON)
			if err := entry.run(m, prd.ID); err != nil {
				t.Fatalf("err = %v, want the second reply's plan", err)
			}
			if planner.calls() != 2 {
				t.Fatalf("planner calls = %d, want 2", planner.calls())
			}
			for _, want := range []string{"decompose output unparseable: parse:", "invalid character", "this is not json at all", "one valid JSON object", "nothing before or after"} {
				if !strings.Contains(planner.specs[1], want) {
					t.Errorf("second request lacks %q", want)
				}
			}
			if strings.Contains(planner.specs[0], "Your previous attempt failed") {
				t.Error("first request already carries a failure")
			}
			if n := len(m.store.storiesSnapshot(prd.ID)); n != 1 {
				t.Errorf("stored stories = %d, want 1", n)
			}
			stored, _ := m.store.GetPRD(prd.ID)
			if stored.LastDecomposeFailure != nil {
				t.Errorf("LastDecomposeFailure = %+v, want nil after the plan was stored", stored.LastDecomposeFailure)
			}
			if got := stored.RetryCountsByCategory["content"]; got != 1 {
				t.Errorf("content budget spent = %d, want 1", got)
			}
			if got := stored.RetryCountsByCategory["infra"]; got != 0 {
				t.Errorf("infra budget spent = %d, want 0", got)
			}
		})
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_TwiceFailsAsInvalidResponse(t *testing.T) {
	for _, entry := range nonJSONEntries() {
		t.Run(entry.name, func(t *testing.T) {
			m, prd, planner := nonJSONSetup(t, DefaultConfig(), "this is not json at all")
			err := entry.run(m, prd.ID)
			if !errors.Is(err, ErrDecomposeOutputUnparseable) {
				t.Fatalf("err = %v, want ErrDecomposeOutputUnparseable", err)
			}
			if planner.calls() != 2 {
				t.Fatalf("planner calls = %d, want 2 (the default content budget is 1)", planner.calls())
			}
			requireNonJSONFinalRecord(t, m, prd.ID, "this is not json at all")
			stored, _ := m.store.GetPRD(prd.ID)
			if got := stored.RetryCountsByCategory["content"]; got != 1 {
				t.Errorf("content budget spent = %d, want 1", got)
			}
		})
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_BudgetIsTheContentBudget(t *testing.T) {
	retryPolicy := DefaultConfig()
	retryPolicy.RetryPolicy = map[string]int{"content": 2}
	for _, tc := range []struct {
		name      string
		cfg       func() Config
		wantCalls int
	}{
		{"AutoFixRetriesZero", func() Config { c := DefaultConfig(); c.AutoFixRetries = 0; return c }, 1},
		{"AutoFixRetriesTwo", func() Config { c := DefaultConfig(); c.AutoFixRetries = 2; return c }, 3},
		{"ContentRetryPolicyTwo", func() Config { return retryPolicy }, 3},
	} {
		for _, entry := range nonJSONEntries() {
			t.Run(tc.name+"/"+entry.name, func(t *testing.T) {
				m, prd, planner := nonJSONSetup(t, tc.cfg(), "this is not json at all")
				if err := entry.run(m, prd.ID); !errors.Is(err, ErrDecomposeOutputUnparseable) {
					t.Fatalf("err = %v, want ErrDecomposeOutputUnparseable", err)
				}
				if planner.calls() != tc.wantCalls {
					t.Fatalf("planner calls = %d, want %d", planner.calls(), tc.wantCalls)
				}
				requireNonJSONFinalRecord(t, m, prd.ID, "this is not json at all")
			})
		}
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_WrongShapeIsRetriedTheSameWay(t *testing.T) {
	for _, entry := range nonJSONEntries() {
		t.Run(entry.name, func(t *testing.T) {
			m, prd, planner := nonJSONSetup(t, DefaultConfig(), `{"stories":"x"}`, validPlanJSON)
			if err := entry.run(m, prd.ID); err != nil {
				t.Fatalf("err = %v, want the second reply's plan", err)
			}
			if planner.calls() != 2 {
				t.Fatalf("planner calls = %d, want 2", planner.calls())
			}
			for _, want := range []string{"decompose output unparseable: parse:", "one valid JSON object"} {
				if !strings.Contains(planner.specs[1], want) {
					t.Errorf("second request lacks %q", want)
				}
			}
		})
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_EmptyAndOversizeStayTerminal(t *testing.T) {
	oversize := strings.Repeat("a", MaxDecomposeOutputBytes+1)
	for name, reply := range map[string]string{"Empty": "```json\n```", "Oversize": oversize} {
		for _, entry := range nonJSONEntries() {
			t.Run(name+"/"+entry.name, func(t *testing.T) {
				m, prd, planner := nonJSONSetup(t, DefaultConfig(), reply)
				if err := entry.run(m, prd.ID); !errors.Is(err, ErrDecomposeOutputUnparseable) {
					t.Fatalf("err = %v, want ErrDecomposeOutputUnparseable", err)
				}
				if planner.calls() != 1 {
					t.Fatalf("planner calls = %d, want 1", planner.calls())
				}
				requireNonJSONFinalRecord(t, m, prd.ID, "")
				stored, _ := m.store.GetPRD(prd.ID)
				if got := stored.RetryCountsByCategory["content"]; got != 0 {
					t.Errorf("content budget spent = %d, want 0", got)
				}
			})
		}
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_RecoveredRoundIsNotRetried(t *testing.T) {
	m, prd, planner := nonJSONSetup(t, DefaultConfig(), validPlanJSON)
	stored, _ := m.store.GetPRD(prd.ID)
	stored.Status = PRDPlanning
	if err := m.store.SavePRD(stored); err != nil {
		t.Fatal(err)
	}
	if err := m.IngestPlannerOutput(prd.ID, "this is not json at all"); !errors.Is(err, ErrDecomposeOutputUnparseable) {
		t.Fatalf("err = %v, want ErrDecomposeOutputUnparseable", err)
	}
	if planner.calls() != 0 {
		t.Fatalf("planner calls = %d, want 0 for a recovered round", planner.calls())
	}
	requireNonJSONFinalRecord(t, m, prd.ID, "this is not json at all")
	final, _ := m.store.GetPRD(prd.ID)
	if got := final.RetryCountsByCategory["content"]; got != 0 {
		t.Errorf("content budget spent = %d, want 0", got)
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_OnlyNotValidJSONRetriesAsContent(t *testing.T) {
	_, _, notJSON := ParsePlanning("this is not json at all")
	_, _, wrongShape := ParsePlanning(`{"stories":"x"}`)
	_, _, empty := ParsePlanning("```json\n```")
	_, _, oversize := ParsePlanning(strings.Repeat("a", MaxDecomposeOutputBytes+1))
	panicked := guardDecomposeOutput("raw", func() error { panic("probe") })
	for name, want := range map[string]struct {
		err     error
		content bool
	}{"notJSON": {notJSON, true}, "wrongShape": {wrongShape, true}, "empty": {empty, false}, "oversize": {oversize, false}, "panic": {panicked, false}} {
		var oerr *DecomposeOutputError
		if !errors.As(want.err, &oerr) || !errors.Is(want.err, ErrDecomposeOutputUnparseable) {
			t.Fatalf("%s: err = %v, want a DecomposeOutputError matching ErrDecomposeOutputUnparseable", name, want.err)
		}
		if !strings.HasPrefix(oerr.Error(), "decompose output unparseable: ") {
			t.Errorf("%s: text = %q, want the named prefix", name, oerr.Error())
		}
		if got := oerr.retriesAsContent(); got != want.content {
			t.Errorf("%s: retriesAsContent = %v, want %v", name, got, want.content)
		}
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_GuidanceFollowsTheFailureText(t *testing.T) {
	m, prd, _ := nonJSONSetup(t, DefaultConfig(), validPlanJSON)
	_, _, perr := ParsePlanning("this is not json at all")
	if !m.retryDecomposeParseFailure(prd, perr, false) {
		t.Fatal("retryDecomposeParseFailure = false, want a retry within the content budget")
	}
	fr := prd.LastDecomposeFailure
	if fr == nil || fr.Category != "content" || !fr.Retryable || fr.Source != "decompose-parse" {
		t.Fatalf("record = %+v, want content, retryable, source decompose-parse while a retry is to come", fr)
	}
	if !strings.HasPrefix(fr.Detail, perr.Error()) {
		t.Errorf("Detail = %q, want it to start with the error text %q", fr.Detail, perr.Error())
	}
	if rest := strings.TrimPrefix(fr.Detail, perr.Error()); !strings.Contains(rest, "one valid JSON object") || !strings.Contains(rest, "nothing before or after") {
		t.Errorf("text after the failure = %q, want the sentence about one valid JSON object and nothing around it", rest)
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_AFixableFieldStillTakesTheContentRetry(t *testing.T) {
	for _, entry := range nonJSONEntries() {
		t.Run(entry.name, func(t *testing.T) {
			m, prd, planner := nonJSONSetup(t, DefaultConfig(), badVerificationPlanJSON, validPlanJSON)
			if err := entry.run(m, prd.ID); err != nil {
				t.Fatalf("err = %v, want the second reply's plan", err)
			}
			if planner.calls() != 2 {
				t.Fatalf("planner calls = %d, want 2", planner.calls())
			}
			if !strings.Contains(planner.specs[1], "Your previous attempt failed: plan field \"verification\"") || strings.Contains(planner.specs[1], "nothing before or after") {
				t.Errorf("second request = %q, want the parse error naming the field and no JSON-shape guidance", planner.specs[1])
			}
			stored, _ := m.store.GetPRD(prd.ID)
			if got := stored.RetryCountsByCategory["content"]; got != 1 {
				t.Errorf("content budget spent = %d, want 1", got)
			}
		})
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_ARecordClosedDuringPlanningIsLeftAlone(t *testing.T) {
	_, _, perr := ParsePlanning("this is not json at all")
	for name, previous := range map[string]*FailureReason{
		"NoPreviousFailure": nil,
		"PreviousFailure":   {Category: "content", Source: "decompose-parse", Detail: "an earlier failure", Retryable: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, prd, _ := nonJSONSetup(t, DefaultConfig(), validPlanJSON)
			stored, _ := m.store.GetPRD(prd.ID)
			m.store.WithLock(func() { stored.Status = PRDCancelled; stored.LastDecomposeFailure = previous })
			if m.retryDecomposeParseFailure(stored, perr, false) {
				t.Fatal("retryDecomposeParseFailure = true for a closed record")
			}
			if previous != nil && (previous.Category != "content" || previous.Detail != "an earlier failure") {
				t.Errorf("earlier record = %+v, want it left as it was", previous)
			}
		})
	}
}

// Source: docs/howto/retry-policy.md, decompose: a reply that is not valid JSON takes the content retry with the failure and what is needed shown to the planner; empty, over-size and panic stay terminal
func TestDecomposeNonJSON_AFixableFieldInARecoveredRoundSpendsBudgetAndEnds(t *testing.T) {
	m, prd, planner := nonJSONSetup(t, DefaultConfig(), validPlanJSON)
	stored, _ := m.store.GetPRD(prd.ID)
	stored.Status = PRDPlanning
	if err := m.store.SavePRD(stored); err != nil {
		t.Fatal(err)
	}
	if err := m.IngestPlannerOutput(prd.ID, badVerificationPlanJSON); err == nil {
		t.Fatal("err = nil, want the parse error")
	}
	if planner.calls() != 0 {
		t.Fatalf("planner calls = %d, want 0 for a recovered round", planner.calls())
	}
	final, _ := m.store.GetPRD(prd.ID)
	if final.Status != PRDDraft {
		t.Errorf("status = %s, want draft", final.Status)
	}
	if got := final.RetryCountsByCategory["content"]; got != 1 {
		t.Errorf("content budget spent = %d, want 1", got)
	}
	if fr := final.LastDecomposeFailure; fr == nil || fr.Category != "content" || fr.Source != "decompose-parse" {
		t.Errorf("record = %+v, want content from decompose-parse", fr)
	}
}
