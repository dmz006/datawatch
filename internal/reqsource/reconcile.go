package reqsource

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const maxSourceRequestsPerPass = 50

var ErrNoSourceMark = errors.New("the start mark of the request sources is missing or unreadable; nothing is created")

type SourceCapture struct {
	At   time.Time       `json:"at"`
	Keys map[string]bool `json:"keys"`
}

type SourceMark struct {
	Sources map[string]SourceCapture `json:"sources"`
}

type SourceMarkStore interface {
	EnabledBefore() (bool, error)
	Load() (m SourceMark, found bool, err error)
	Save(SourceMark) error
}

type SourceOccurrence struct {
	Key    string
	Create func(ctx context.Context) (created bool, err error)
}

type OccurrenceSource struct {
	Name string
	List func(ctx context.Context) ([]SourceOccurrence, error)
}

type ReconcileSeen interface {
	Has(ctx context.Context, key string) (bool, error)
}

type ReconcileAlarm interface {
	Open() (bool, error)
	Raise(waiting int) error
}

type ReconcileResult struct {
	Created, Captured, Waiting int
}

func Reconcile(ctx context.Context, marks SourceMarkStore, seen ReconcileSeen, alarm ReconcileAlarm,
	hash func(string) string, sources []OccurrenceSource, now time.Time) (ReconcileResult, error) {

	var result ReconcileResult

	enabledBefore, err := marks.EnabledBefore()
	if err != nil {
		return result, errors.Join(ErrNoSourceMark, err)
	}
	mark, found, err := marks.Load()
	if err != nil {
		return result, errors.Join(ErrNoSourceMark, err)
	}
	// Enabled with no mark means the mark was lost, not a fresh start:
	// treating it as a first pass would capture real work as baseline.
	if enabledBefore && !found {
		return result, ErrNoSourceMark
	}

	if mark.Sources == nil {
		mark.Sources = make(map[string]SourceCapture)
	}

	var listErrs []error
	type listedSource struct {
		name string
		occs []SourceOccurrence
	}
	var listed []listedSource
	for _, src := range sources {
		occs, err := src.List(ctx)
		if err != nil {
			listErrs = append(listErrs, fmt.Errorf("source %s: %w", src.Name, err))
			continue
		}
		listed = append(listed, listedSource{name: src.Name, occs: occs})
	}

	capturedAny := false
	for _, ls := range listed {
		if _, ok := mark.Sources[ls.name]; ok {
			continue
		}
		keys := make(map[string]bool, len(ls.occs))
		for _, occ := range ls.occs {
			keys[hash(occ.Key)] = true
		}
		mark.Sources[ls.name] = SourceCapture{At: now, Keys: keys}
		result.Captured += len(ls.occs)
		capturedAny = true
	}

	// The capture is only real once saved: nothing is created from a mark
	// that is not persisted, and captured keys are frozen at that point.
	if capturedAny {
		if err := marks.Save(mark); err != nil {
			return result, err
		}
	}

	fail := func(err error) (ReconcileResult, error) {
		return result, errors.Join(append(listErrs, err)...)
	}

	var pending []SourceOccurrence
	for _, ls := range listed {
		capture := mark.Sources[ls.name]
		for _, occ := range ls.occs {
			if capture.Keys[hash(occ.Key)] {
				continue
			}
			have, err := seen.Has(ctx, occ.Key)
			if err != nil {
				return fail(err)
			}
			if have {
				continue
			}
			pending = append(pending, occ)
		}
	}

	if len(pending) > 0 {
		open, err := alarm.Open()
		if err != nil {
			return fail(err)
		}
		if open {
			result.Waiting = len(pending)
			if len(listErrs) > 0 {
				return result, errors.Join(listErrs...)
			}
			return result, nil
		}
	}

	for i, occ := range pending {
		created, err := occ.Create(ctx)
		if err != nil {
			return fail(err)
		}
		if !created {
			continue
		}
		result.Created++
		remaining := len(pending) - i - 1
		if result.Created >= maxSourceRequestsPerPass && remaining > 0 {
			if err := alarm.Raise(remaining); err != nil {
				return fail(err)
			}
			result.Waiting = remaining
			break
		}
	}

	if len(listErrs) > 0 {
		return result, errors.Join(listErrs...)
	}
	return result, nil
}
