package autonomous

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/supervisorloop"
)

// swDoerStore is a stand-in for the request store: a request is open until a
// test closes it, and a condition holds until the finding is released. The real
// store is covered by internal/delivery/doer_requests_test.go.
type swDoerStore struct {
	open     map[string]bool
	held     map[string]bool
	created  int
	attempts int
	failNext bool
}

func (s *swDoerStore) OpenFor(_ context.Context, key string) (bool, error) {
	return s.open[key], nil
}

func (s *swDoerStore) Create(_ context.Context, _ string, f supervisorloop.DoerFinding) (string, error) {
	s.attempts++
	if s.failNext {
		s.failNext = false
		return "", errors.New("store unavailable")
	}
	if s.held[f.Key] {
		return "", nil
	}
	s.held[f.Key] = true
	s.open[f.Key] = true
	s.created++
	return "r", nil
}

func (s *swDoerStore) Release(_ context.Context, key string) error {
	s.held[key] = false
	return nil
}

// Design piece 17: one doer request per finding key, asked again only after the finding resolves and its request closes.
func TestSupervisorWatchDoerOneRequestPerFindingEpisode(t *testing.T) {
	m := swNewManager(t)
	store := &swDoerStore{open: map[string]bool{}, held: map[string]bool{}}
	m.SetSupervisorWatchDoer(store, nil)
	var current []SupervisorWatchFinding
	m.SetSupervisorWatchFindingsFn(func(SupervisorWatchConfig, []*PRD) []SupervisorWatchFinding { return current })
	stalled := swFinding(SupervisorWatchTmuxRestart, "tmux", "restarted")
	current = []SupervisorWatchFinding{stalled}

	for i := 0; i < 3; i++ {
		m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	}
	if store.created != 1 {
		t.Fatalf("one finding over 3 passes made %d request(s), want 1", store.created)
	}

	current = nil
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	current = []SupervisorWatchFinding{stalled}
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.created != 1 {
		t.Fatalf("resolved then seen again while its first request is open made %d request(s), want 1", store.created)
	}

	store.open[stalled.Key()] = false
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.created != 2 {
		t.Fatalf("after the first request closed: %d request(s), want 2", store.created)
	}
}

// Design piece 17: a create that fails is tried again on the next pass.
func TestSupervisorWatchDoerRetriesAFailedCreate(t *testing.T) {
	m := swNewManager(t)
	store := &swDoerStore{open: map[string]bool{}, held: map[string]bool{}, failNext: true}
	m.SetSupervisorWatchDoer(store, nil)
	m.SetSupervisorWatchFindingsFn(func(SupervisorWatchConfig, []*PRD) []SupervisorWatchFinding {
		return []SupervisorWatchFinding{swFinding(SupervisorWatchTmuxRestart, "tmux", "restarted")}
	})

	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.created != 0 {
		t.Fatalf("a failed create made %d request(s), want 0", store.created)
	}
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.created != 1 {
		t.Fatalf("the next pass made %d request(s), want 1 (attempts %d)", store.created, store.attempts)
	}
}

// Design piece 17: a finding recorded before the doer path is installed gets its request once it is.
func TestSupervisorWatchDoerAsksForAFindingRecordedEarlier(t *testing.T) {
	m := swNewManager(t)
	m.SetSupervisorWatchFindingsFn(func(SupervisorWatchConfig, []*PRD) []SupervisorWatchFinding {
		return []SupervisorWatchFinding{swFinding(SupervisorWatchTmuxRestart, "tmux", "restarted")}
	})
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})

	store := &swDoerStore{open: map[string]bool{}, held: map[string]bool{}}
	m.SetSupervisorWatchDoer(store, nil)
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.created != 1 {
		t.Fatalf("finding recorded before the doer path made %d request(s), want 1", store.created)
	}
}

// Design piece 17: removing the doer path stops the requests.
func TestSupervisorWatchDoerStopsWhenRemoved(t *testing.T) {
	m := swNewManager(t)
	store := &swDoerStore{open: map[string]bool{}, held: map[string]bool{}}
	m.SetSupervisorWatchDoer(store, nil)
	m.SetSupervisorWatchFindingsFn(func(SupervisorWatchConfig, []*PRD) []SupervisorWatchFinding {
		return []SupervisorWatchFinding{swFinding(SupervisorWatchTmuxRestart, "tmux", "restarted")}
	})
	m.SetSupervisorWatchDoer(nil, nil)
	m.supervisorWatchPoll(time.Now(), SupervisorWatchConfig{})
	if store.attempts != 0 || store.created != 0 {
		t.Fatalf("removed doer path still asked: %d attempt(s), %d request(s)", store.attempts, store.created)
	}
}
