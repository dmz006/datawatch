package main

import (
	"net/http"
	"testing"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/server"
)

type kindQueue struct {
	t     *testing.T
	dir   string
	rule  string
	h     http.Handler
	amgr  *autonomouspkg.Manager
	batch string
}

func newKindQueue(t *testing.T, rule string) *kindQueue {
	t.Helper()
	q := &kindQueue{t: t, dir: t.TempDir(), rule: rule}
	q.open()
	return q
}

func (q *kindQueue) open() {
	q.t.Helper()
	amgr, err := autonomouspkg.NewManager(q.dir, autonomouspkg.Config{PriorityByKind: config.DefaultPriorityByKindMap()}, nil)
	if err != nil {
		q.t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.DataDir = q.dir
	if q.rule != "" {
		cfg.Autonomous.DefectQueue.Batch.PriorityRule = q.rule
	}
	hs := server.New(&cfg.Server, cfg, "", q.dir, nil, "test-host", nil)
	wireDefectQueue(hs, amgr, cfg)
	q.h, q.amgr = hs.Handler(), amgr
}

func (q *kindQueue) file(id, priority string) {
	q.t.Helper()
	body := `{"id":"` + id + `","title":"crash ` + id + `","project":"proj","area":"web","kind":"bug"`
	if priority != "" {
		body += `,"priority":` + priority
	}
	code, out := defectDo(q.t, q.h, http.MethodPost, "/api/autonomous/defects/intake", body+"}")
	if code != http.StatusOK {
		q.t.Fatalf("intake %s = %d %v", id, code, out)
	}
	got := out["batch_id"].(string)
	if q.batch != "" && got != q.batch {
		q.t.Fatalf("intake %s went to %s, want %s", id, got, q.batch)
	}
	q.batch = got
}

func (q *kindQueue) split(id string) string {
	q.t.Helper()
	code, out := defectDo(q.t, q.h, http.MethodPost, "/api/autonomous/defects/batches/"+q.batch+"/split",
		`{"story_id":"`+q.batch+`-story-`+id+`"}`)
	if code != http.StatusOK {
		q.t.Fatalf("split %s = %d %v", id, code, out)
	}
	return out["automaton_id"].(string)
}

func (q *kindQueue) pin(n int) {
	q.t.Helper()
	if err := q.amgr.SetPRDPriority(q.batch, n, "operator"); err != nil {
		q.t.Fatal(err)
	}
}

func (q *kindQueue) want(id string, priority int, source string) {
	q.t.Helper()
	assertAutomatonPriority(q.t, q.amgr, id, priority, source)
}

const (
	bugKind  = 80
	byKind   = autonomouspkg.PrioritySourceKind
	explicit = autonomouspkg.PrioritySourceExplicit
)

// Source: docs/howto/automata-defect-queue.md, "Leaving the priority out" (whether each defect was given a priority survives a split).
func TestDefectSplitKeepsWhetherEachDefectWasGivenAPriority(t *testing.T) {
	for _, given := range []struct {
		raw string
		n   int
	}{{"40", 40}, {"0", 0}} {
		t.Run("split out the one without, other "+given.raw, func(t *testing.T) {
			q := newKindQueue(t, "")
			q.file("d1", "")
			q.file("d2", given.raw)
			q.open()
			moved := q.split("d1")
			q.want(moved, bugKind, byKind)
			q.want(q.batch, given.n, explicit)
		})
		t.Run("split out the given one "+given.raw, func(t *testing.T) {
			q := newKindQueue(t, "")
			q.file("d1", "")
			q.file("d2", given.raw)
			q.open()
			moved := q.split("d2")
			q.want(moved, given.n, explicit)
			q.want(q.batch, bugKind, byKind)
		})
	}
	t.Run("none given", func(t *testing.T) {
		q := newKindQueue(t, "")
		q.file("d1", "")
		q.file("d2", "")
		moved := q.split("d2")
		q.want(moved, bugKind, byKind)
		q.want(q.batch, bugKind, byKind)
	})
	t.Run("a given member keeps the batch pinned when more join", func(t *testing.T) {
		q := newKindQueue(t, "")
		q.file("d1", "40")
		q.open()
		q.file("d2", "")
		q.want(q.batch, 40, explicit)
	})
}

func TestDefectQueueKeepsAnOperatorPin(t *testing.T) {
	t.Run("adds and splits", func(t *testing.T) {
		q := newKindQueue(t, "")
		q.file("d1", "")
		q.pin(90)
		q.open()
		q.file("d2", "")
		q.want(q.batch, 90, explicit)
		q.file("d3", "10")
		q.want(q.batch, 90, explicit)
		moved := q.split("d2")
		q.want(moved, bugKind, byKind)
		q.want(q.batch, 90, explicit)
		q.split("d3")
		q.want(q.batch, 90, explicit)
	})
	t.Run("same number as intake had", func(t *testing.T) {
		q := newKindQueue(t, "")
		q.file("d1", "40")
		q.file("d2", "")
		q.pin(40)
		q.open()
		q.split("d1")
		q.want(q.batch, 40, explicit)
	})
	t.Run("first_member never raises it", func(t *testing.T) {
		q := newKindQueue(t, config.DefectPriorityFirstMember)
		q.file("d1", "")
		q.pin(90)
		q.file("d2", "95")
		q.want(q.batch, 90, explicit)
	})
	t.Run("highest_member raised by a defect, which then leaves", func(t *testing.T) {
		q := newKindQueue(t, "")
		q.file("d1", "")
		q.pin(90)
		q.file("d2", "95")
		q.want(q.batch, 95, explicit)
		q.split("d2")
		q.want(q.batch, bugKind, byKind)
	})
}

func TestDefectQueueOldSavedBatchKeepsItsMeaning(t *testing.T) {
	q := newKindQueue(t, "")
	q.file("d1", "30")
	q.file("d2", "30")
	q.amgr.Store().MutatePRD(q.batch, func(p *autonomouspkg.PRD) bool {
		p.PriorityFromIntake = false
		return true
	})
	q.open()
	q.file("d3", "")
	q.want(q.batch, 30, explicit)
	q.want(q.split("d1"), 30, explicit)
	q.want(q.batch, 30, explicit)
	q.want(q.split("d3"), bugKind, byKind)
	q.want(q.batch, 30, explicit)
}
