package main

import (
	"fmt"
	"strconv"
	"time"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/session"
)

// scheduleRearmPolicy turns the schedule config into the policy the manager
// reads at every failed start.
func scheduleRearmPolicy(c config.ScheduleConfig) session.RearmPolicy {
	return session.RearmPolicy{
		Mode:       c.EffectiveRearmMode(),
		MaxRetries: c.EffectiveRearmMaxRetries(),
		Backoff:    time.Duration(c.EffectiveRearmBackoffSeconds()) * time.Second,
		BackoffMax: time.Duration(c.EffectiveRearmBackoffMaxSeconds()) * time.Second,
		// One-time schedules refused for capacity wait this long, then fail.
		OneTimeMaxWait: time.Duration(c.EffectiveOneTimeMaxWaitHours()) * time.Hour,
	}
}

// scheduleAlertNotice words the operator alert for a schedule that keeps waiting
// for capacity, that the re-arm policy gave up on, that has no live session
// with its name, or whose send a restart cut off.
func scheduleAlertNotice(a session.ScheduleAlert) alertspkg.Notice {
	name := a.Schedule.ScheduleName
	if name == "" {
		name = a.Schedule.ID
	}
	id := a.Schedule.ID
	named := a.Schedule.SessionName != ""
	pick := func(plain, byName *alertspkg.Code) *alertspkg.Code {
		if named {
			return byName
		}
		return plain
	}
	target := a.Schedule.SessionID
	if named {
		target = a.Schedule.SessionName
	}
	switch {
	case a.Count > 0:
		return alertspkg.CodeScheduleCommandsNotRun.Notice(alertspkg.LevelWarn, strconv.Itoa(a.Count), a.Settled)
	case a.Settled != "":
		return pick(alertspkg.CodeScheduleCommandNotRun, alertspkg.CodeScheduleCommandNotRunNamed).Notice(alertspkg.LevelWarn,
			name, id, target, string(a.Schedule.State), a.Settled)
	case a.InputBox && a.Schedule.NotTypedAgain:
		return pick(alertspkg.CodeScheduleTaskPaused, alertspkg.CodeScheduleTaskPausedNamed).Notice(alertspkg.LevelWarn,
			name, id, target, a.Schedule.LastError)
	case a.InputBox:
		return pick(alertspkg.CodeScheduleMessageWaiting, alertspkg.CodeScheduleMessageWaitingNamed).Notice(alertspkg.LevelWarn,
			name, id, target, a.Schedule.LastError)
	case a.SendFailed:
		return alertspkg.CodeScheduleSendFailed.Notice(alertspkg.LevelWarn,
			name, id, strconv.Itoa(a.Schedule.ConsecutiveFailures), fmt.Sprint(a.Err), a.Schedule.RunAt.Local().Format("2006-01-02 15:04"))
	case a.Interrupted:
		code := alertspkg.CodeScheduleCutOffFailed
		switch a.Schedule.State {
		case session.SchedPending:
			code = alertspkg.CodeScheduleCutOffPending
		case session.SchedDone:
			code = alertspkg.CodeScheduleCutOffDone
		}
		return code.Notice(alertspkg.LevelWarn, name, id)
	case a.NoSession:
		return alertspkg.CodeScheduleWaitingForSession.Notice(alertspkg.LevelWarn, name, id, a.Schedule.SessionName)
	case a.Outcome.WaitLimit:
		return alertspkg.CodeScheduleSpawnGaveUpWaiting.Notice(alertspkg.LevelError, name, id, fmt.Sprint(a.Err))
	case a.Outcome.GaveUp:
		return alertspkg.CodeScheduleSpawnGaveUp.Notice(alertspkg.LevelError, name, id, strconv.Itoa(a.Outcome.Consecutive), fmt.Sprint(a.Err))
	case a.Outcome.Wait:
		return alertspkg.CodeScheduleSpawnWaiting.Notice(alertspkg.LevelWarn,
			name, id, strconv.Itoa(a.Outcome.Waits), fmt.Sprint(a.Err), a.Outcome.NextAt.Local().Format("15:04:05"))
	default:
		if a.Outcome.Rearmed {
			return alertspkg.CodeScheduleSpawnFailedRearmed.Notice(alertspkg.LevelWarn,
				name, id, strconv.Itoa(a.Outcome.Consecutive), fmt.Sprint(a.Err), a.Outcome.NextAt.Local().Format("2006-01-02 15:04"))
		}
		return alertspkg.CodeScheduleSpawnFailed.Notice(alertspkg.LevelWarn, name, id, strconv.Itoa(a.Outcome.Consecutive), fmt.Sprint(a.Err))
	}
}

// wireScheduleRearm hands the manager the live re-arm policy and the alert
// hook. The policy is read from cfg at every failed start.
func wireScheduleRearm(mgr *session.Manager, cfg *config.Config) {
	// A schedule that could never run is refused when it is made.
	mgr.EnableScheduleTargetCheck()
	mgr.SetScheduleRearmPolicy(func() session.RearmPolicy { return scheduleRearmPolicy(cfg.Schedule) })
	mgr.SetScheduleAlertHook(scheduleNoticeHook)
}
