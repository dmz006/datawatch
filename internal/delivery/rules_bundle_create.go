package delivery

import (
	"context"
)

type RulesCreator interface {
	Create(ctx context.Context, c Caller, in CreateInput) (v RequestView, created bool, err error)
}

type RulesAlarm interface {
	Open() (bool, error)
	Raise(waiting int) error
}

type RulesCreateResult struct{ Created, Waiting int }

func CreateRulesRequests(ctx context.Context, creator RulesCreator, alarm RulesAlarm, pending []CreateInput) (RulesCreateResult, error) {
	result := RulesCreateResult{}
	if len(pending) == 0 {
		return result, nil
	}
	for _, in := range pending {
		if in.Kind != ReqRules {
			return result, ErrRequestInput
		}
	}
	open, err := alarm.Open()
	if err != nil {
		result.Waiting = len(pending)
		return result, err
	}
	if open {
		result.Waiting = len(pending)
		return result, nil
	}

	caller := Caller{Kind: CallerDatawatch, Surface: SurfaceDaemon}
	for idx, in := range pending {
		if result.Created == maxNewPerPass {
			remaining := len(pending) - idx
			// the alarm is raised once, then blocks later passes via Open
			if err := alarm.Raise(remaining); err != nil {
				result.Waiting = remaining
				return result, err
			}
			result.Waiting = remaining
			return result, nil
		}
		_, created, err := creator.Create(ctx, caller, in)
		if err != nil {
			result.Waiting = len(pending) - idx
			return result, err
		}
		if created {
			result.Created++
		}
	}
	return result, nil
}
