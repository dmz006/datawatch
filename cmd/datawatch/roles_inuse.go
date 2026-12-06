package main

import (
	"fmt"
	"sort"
	"time"

	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/session"
)

const maxHoldersShown = 5

type sessionSource interface {
	ListSessions() []*session.Session
	ListArchivedSessions(f session.SessionFilter, extra func(*session.Session) bool, text string, before time.Time, limit int) []*session.Session
}

type scheduleSource interface {
	List(states ...string) []*session.ScheduledCommand
}

type requestSource interface {
	Bindings() []delivery.RoleBinding
	Requests(f delivery.RequestFilter) []delivery.Request
}

// limitHolders sorts so the same holders always read the same, and keeps the
// first few so a refusal stays one readable line.
func limitHolders(all []string) []string {
	if len(all) <= maxHoldersShown {
		sort.Strings(all)
		return all
	}
	sort.Strings(all)
	out := append([]string(nil), all[:maxHoldersShown]...)
	return append(out, fmt.Sprintf("and %d more", len(all)-maxHoldersShown))
}

// sessionRoleReader: any session record, live or finished, started with the role.
type sessionRoleReader struct{ src sessionSource }

func (r sessionRoleReader) HoldersOf(role string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s *session.Session) {
		if s.LaunchRole != role || seen[s.FullID] {
			return
		}
		seen[s.FullID] = true
		out = append(out, fmt.Sprintf("session %s (%s)", s.FullID, s.State))
	}
	for _, s := range r.src.ListSessions() {
		add(s)
	}
	byRole := func(s *session.Session) bool { return s.LaunchRole == role }
	for _, s := range r.src.ListArchivedSessions(session.SessionFilter{}, byRole, "", time.Time{}, 0) {
		add(s)
	}
	return limitHolders(out)
}

// scheduledStartRoleReader: a scheduled start of that role that has not fired.
// The store is looked up on each ask because the manager sets it after start.
type scheduledStartRoleReader struct{ store func() scheduleSource }

func (r scheduledStartRoleReader) HoldersOf(role string) []string {
	st := r.store()
	if st == nil {
		return nil
	}
	var out []string
	for _, sc := range st.List(session.SchedPending) {
		if sc.Type != session.SchedTypeNewSession && sc.Type != session.SchedTypeSpawn {
			continue
		}
		if sc.DeferredSession == nil || sc.DeferredSession.LaunchRole != role {
			continue
		}
		out = append(out, "scheduled start "+sc.ID)
	}
	return limitHolders(out)
}

// bindingRoleReader: a session that holds the role in some scope.
type bindingRoleReader struct{ src requestSource }

func (r bindingRoleReader) HoldersOf(role string) []string {
	var out []string
	for _, b := range r.src.Bindings() {
		if string(b.Role) == role {
			out = append(out, fmt.Sprintf("role holder %s (%s %s)", b.SessionID, b.Scope.Kind, b.Scope.ID))
		}
	}
	return limitHolders(out)
}

// openRequestRoleReader: a request addressed to the role that is not closed.
type openRequestRoleReader struct{ src requestSource }

func (r openRequestRoleReader) HoldersOf(role string) []string {
	var out []string
	for _, q := range r.src.Requests(delivery.RequestFilter{Role: delivery.Role(role)}) {
		if q.Role == delivery.Role(role) && !q.State.Closed() {
			out = append(out, "open request "+q.ID)
		}
	}
	return limitHolders(out)
}

// wireRoleReaders registers the four holders on the role list. reqs is nil
// when the request store is off, so no request can name a role.
func wireRoleReaders(mgr *session.Manager, reqs *delivery.Requests) {
	if roleList == nil || mgr == nil {
		return
	}
	roleList.AddInUseReader(sessionRoleReader{src: mgr})
	roleList.AddInUseReader(scheduledStartRoleReader{store: func() scheduleSource {
		if st := mgr.GetScheduleStore(); st != nil {
			return st
		}
		return nil
	}})
	if reqs != nil {
		roleList.AddInUseReader(bindingRoleReader{src: reqs})
		roleList.AddInUseReader(openRequestRoleReader{src: reqs})
	}
}
