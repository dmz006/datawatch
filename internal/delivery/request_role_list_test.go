package delivery

import (
	"context"
	"errors"
	"testing"
)

// listRoles stands in for the role list: the built-ins a request may now name.
func listRoles(names ...string) func(Role) bool {
	return func(r Role) bool {
		for _, n := range names {
			if string(r) == n {
				return true
			}
		}
		return false
	}
}

func roleListFx(t *testing.T) *reqFx {
	t.Helper()
	f := newReqFx(t, nil)
	o := f.options()
	o.RoleKnown = listRoles("planner", "judge", "session")
	s, err := OpenRequests(o)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	f.s = s
	return f
}

// Decision 2026-12-03 (one role list in core): a role of the list is a request address.
func TestRequestToAnOperatorRoleIsSavedAndListed(t *testing.T) {
	f := roleListFx(t)
	in := CreateInput{Kind: ReqAsk, Role: Role("planner"), Scope: projScope, Key: "operator:planner",
		Content: RequestContent{Ask: "plan it"}}
	v, created, err := f.s.Create(context.Background(), opCaller, in)
	if err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	if got := f.get(v.ID).Role; got != Role("planner") {
		t.Fatalf("saved role %q", got)
	}
	var listed bool
	for _, r := range f.s.Requests(RequestFilter{}) {
		listed = listed || r.ID == v.ID
	}
	if !listed {
		t.Fatalf("request %s is not in the list", v.ID)
	}
}

// Decision 2026-12-03 (one role list in core): a name outside the list is refused as before.
func TestRequestToAnUnknownRoleIsRefused(t *testing.T) {
	f := roleListFx(t)
	before := len(f.s.Requests(RequestFilter{}))
	_, _, err := f.s.Create(context.Background(), opCaller, CreateInput{Kind: ReqAsk, Role: Role("nobody"),
		Scope: projScope, Key: "operator:nobody", Content: RequestContent{Ask: "x"}})
	if !errors.Is(err, ErrRequestInput) {
		t.Fatalf("an unknown role: %v", err)
	}
	if len(f.s.Requests(RequestFilter{})) != before {
		t.Fatal("a refused request was saved")
	}
	g := newReqFx(t, nil)
	if _, _, err := g.s.Create(context.Background(), opCaller, CreateInput{Kind: ReqAsk, Role: Role("planner"),
		Scope: projScope, Key: "operator:p", Content: RequestContent{Ask: "x"}}); !errors.Is(err, ErrRequestInput) {
		t.Fatalf("without a list the fixed names only: %v", err)
	}
}

// Decision 2026-12-03 (one role list in core): the session address is not a role of the list.
func TestSessionAddressStaysReserved(t *testing.T) {
	f := roleListFx(t)
	_, _, err := f.s.Create(context.Background(), opCaller, CreateInput{Kind: ReqAsk, Role: RoleSession,
		Scope: projScope, Key: "operator:sess", Content: RequestContent{Ask: "x"}})
	if !errors.Is(err, ErrRequestInput) {
		t.Fatalf("session role with a project scope: %v", err)
	}
	if _, _, err := f.s.Create(context.Background(), opCaller, CreateInput{Kind: ReqAsk, Role: Role("planner"),
		Scope: Scope{Kind: ScopeSession, ID: "s1"}, Key: "operator:ps", Content: RequestContent{Ask: "x"}}); !errors.Is(err, ErrRequestInput) {
		t.Fatalf("a list role with the session scope: %v", err)
	}
}

// Decision 2026-12-03 (one role list in core): only the supervisor of a project can still be given.
func TestSupervisorGiveIsUnchanged(t *testing.T) {
	f := cxRoles()
	if _, _, err := f.k.Give(context.Background(), f.b, cxOp,
		RoleInput{Role: Role("planner"), Scope: cxProject("p1"), SessionID: "s1"}); err == nil {
		t.Fatal("a list role was given like the supervisor")
	}
	if _, hello := f.give(t, cxOp, cxGive("s1")); hello == nil {
		t.Fatal("the supervisor give made no hello")
	}
}
