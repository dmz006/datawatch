package main

import (
	"sync/atomic"

	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	"github.com/dmz006/datawatch/internal/session"
)

func systemNoticeSink(store *alertspkg.Store) func(alertspkg.Notice) {
	sink := systemAlertSink(store)
	return func(n alertspkg.Notice) { sink(n) }
}

func sessionNoticeSink(store *alertspkg.Store) func(sessionID string, n alertspkg.Notice) {
	return func(sessionID string, n alertspkg.Notice) {
		store.AddNotice(n, sessionID)
	}
}

func queueNoticeSink(store *alertspkg.Store) func(alertspkg.Notice) {
	return func(n alertspkg.Notice) {
		store.AddNotice(n, "")
	}
}

func scheduleNoticeHook(a session.ScheduleAlert) {
	alertspkg.EmitNotice(scheduleAlertNotice(a))
}

func lazySessionNoticeSink(store *atomic.Pointer[alertspkg.Store]) func(sessionID string, n alertspkg.Notice) {
	return func(sessionID string, n alertspkg.Notice) {
		if st := store.Load(); st != nil {
			st.AddNotice(n, sessionID)
		}
	}
}
