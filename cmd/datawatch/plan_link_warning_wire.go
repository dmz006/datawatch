package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	autonomouspkg "github.com/dmz006/datawatch/internal/autonomous"
	"github.com/dmz006/datawatch/internal/config"
	planrecordspkg "github.com/dmz006/datawatch/internal/planrecords"
)

const planLinkActor = "plan_link_check"

// wirePlanLinkWarning wires the warning and runs its pass now and every 24 hours.
// The returned channel closes after the first pass.
func wirePlanLinkWarning(ctx context.Context, cfg *config.Config, m *autonomouspkg.Manager, st *planrecordspkg.Store) <-chan struct{} {
	first := make(chan struct{})
	if m == nil || st == nil {
		close(first)
		return first
	}
	m.SetPlanLinkWarning(planLinkWarningHooks(cfg, st))
	pass := func() {
		if err := m.CheckPlanLinks(); err != nil {
			fmt.Printf("[warn] plan link check: %v\n", err)
		}
	}
	go func() {
		pass()
		close(first)
		// The pass also runs at start: a daemon restarted within a day never ticks.
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pass()
			}
		}
	}()
	return first
}

// planLinkFind returns the finding whose title, or former title, is exactly title.
func planLinkFind(st *planrecordspkg.Store, title string) (planrecordspkg.Record, bool, error) {
	want := planrecordspkg.NormTitle(title)
	same := func(t string) bool { return planrecordspkg.NormTitle(t) == want }
	is := func(r planrecordspkg.Record) bool {
		return r.Kind == planrecordspkg.KindFinding && (same(r.Title) || slices.ContainsFunc(r.Aliases, same))
	}
	rec, err := st.Resolve(title, "")
	var several *planrecordspkg.ErrAmbiguous
	switch {
	case errors.As(err, &several):
		if i := slices.IndexFunc(several.Candidates, is); i >= 0 {
			return several.Candidates[i], true, nil
		}
		return planrecordspkg.Record{}, false, nil
	case errors.Is(err, planrecordspkg.ErrNotFound):
		return planrecordspkg.Record{}, false, nil
	case err != nil:
		return planrecordspkg.Record{}, false, err
	}
	return rec, is(rec), nil
}

func planLinkWarningHooks(cfg *config.Config, st *planrecordspkg.Store) autonomouspkg.PlanLinkWarningHooks {
	return autonomouspkg.PlanLinkWarningHooks{
		Enabled: func() bool { return cfg.Autonomous.PlanRecords.EffectiveEnabled() },
		Linked: func(id string) bool {
			_, ok := st.PlanOf(id)
			return ok
		},
		Find: func(title string) (autonomouspkg.PlanLinkFinding, bool, error) {
			rec, found, err := planLinkFind(st, title)
			if err != nil || !found {
				return autonomouspkg.PlanLinkFinding{}, false, err
			}
			f := autonomouspkg.PlanLinkFinding{Ref: rec.UID, Attached: rec.AttachKind != ""}
			switch rec.State {
			case planrecordspkg.StateFixed:
				f.State = autonomouspkg.PlanLinkFindingFixed
			case planrecordspkg.StateWontfix, planrecordspkg.StateDuplicate:
				f.State = autonomouspkg.PlanLinkFindingDismissed
			}
			return f, true, nil
		},
		Create: func(project, title, body string) (string, error) {
			rec, err := st.Create(planrecordspkg.Record{Kind: planrecordspkg.KindFinding, Project: project,
				Actor: planLinkActor, Title: title, Body: body})
			var refused *planrecordspkg.ErrInvalid
			if errors.As(err, &refused) {
				// A project name the store refuses cannot hold a finding, the same as no project.
				return "", nil
			}
			return rec.UID, err
		},
		Attach: func(ref, id string) error {
			_, err := st.AttachFinding(ref, planrecordspkg.Target{Kind: planrecordspkg.AttachAutomaton, Ref: id})
			return err
		},
		SetFixed: func(ref string, fixed bool) error {
			state := planrecordspkg.StateOpen
			if fixed {
				state = planrecordspkg.StateFixed
			}
			_, err := st.Update(ref, planrecordspkg.Patch{Actor: planLinkActor, State: &state})
			return err
		},
		Unclosed: func() (out []autonomouspkg.PlanLinkUnclosed) {
			// List returns one page, so every page is read before any close.
			f := planrecordspkg.Filter{Kind: planrecordspkg.KindFinding, Limit: planrecordspkg.MaxLimit,
				States: []planrecordspkg.State{planrecordspkg.StateOpen, planrecordspkg.StateTriaged}}
			for {
				recs, total := st.List(f)
				for _, r := range recs {
					out = append(out, autonomouspkg.PlanLinkUnclosed{Ref: r.UID, Title: r.Title, Body: r.Body})
				}
				f.Offset += len(recs)
				if len(recs) == 0 || f.Offset >= total {
					return out
				}
			}
		},
		Dismiss: func(ref string) error {
			state := planrecordspkg.StateWontfix
			_, err := st.Update(ref, planrecordspkg.Patch{Actor: planLinkActor, State: &state})
			return err
		},
	}
}
