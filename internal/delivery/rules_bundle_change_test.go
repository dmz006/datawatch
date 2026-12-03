package delivery

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

func rulesChangeView(st RequestState, created time.Time, in CreateInput) RequestView {
	return RequestView{
		Request: Request{
			Kind:    in.Kind,
			Role:    in.Role,
			Scope:   in.Scope,
			State:   st,
			Source:  in.Source,
			Created: created,
		},
	}
}

func rulesChangeIn(sID, version string, n int) CreateInput {
	return CreateInput{
		Kind:   ReqRules,
		Role:   RoleSession,
		Scope:  Scope{Kind: ScopeSession, ID: sID},
		Source: SourceRef{Type: rulesSourceType, ID: version + ":" + strconv.Itoa(n)},
	}
}

func rulesChangeExpectInput(t *testing.T, in CreateInput, sID, key, sourceID, detail string) {
	t.Helper()
	if in.Kind != ReqRules || in.Role != RoleSession || in.Scope != (Scope{Kind: ScopeSession, ID: sID}) {
		t.Fatalf("input is not a rules request for this session: %+v", in)
	}
	if in.Key != key {
		t.Fatalf("key %q, want %q", in.Key, key)
	}
	if in.Source.Type != rulesSourceType || in.Source.ID != sourceID {
		t.Fatalf("source %+v, want %s %s", in.Source, rulesSourceType, sourceID)
	}
	if in.Content.Detail != detail || in.Content.Ask != "" {
		t.Fatalf("content %+v, want detail %q and no ask", in.Content, detail)
	}
}

func TestRulesChangeNumberRisesAndABAGivesTwoRequests(t *testing.T) {
	text := "the new rules"
	t0 := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

	t.Run("same baseline and current need nothing", func(t *testing.T) {
		in, needed, err := NextRulesRequest("s1", "va", time.Time{}, "va", text, nil)
		if err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
	})

	t.Run("a first request asks change one", func(t *testing.T) {
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vb", text, nil)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:1", "vb:1", text)
	})

	t.Run("no baseline still needs the rules", func(t *testing.T) {
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, "va", text, nil)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:1", "va:1", text)
	})

	t.Run("baseline given after the view wins over it", func(t *testing.T) {
		views := []RequestView{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1))}
		after := t0.Add(time.Hour)
		in, needed, err := NextRulesRequest("s1", "vb", after, "va", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:2", "va:2", text)
		if in, needed, err := NextRulesRequest("s1", "vb", after, "vb", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
	})

	t.Run("baseline given before the view loses to it", func(t *testing.T) {
		views := []RequestView{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1))}
		if in, needed, err := NextRulesRequest("s1", "vb", t0.Add(-time.Hour), "va", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
	})

	t.Run("a back and forth gives two changes", func(t *testing.T) {
		views := []RequestView{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "vb", 1))}
		if in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vb", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, "va", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a second request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:2", "va:2", text)
	})

	t.Run("a failed or cancelled view is still the newest", func(t *testing.T) {
		for _, st := range []RequestState{StateFailed, StateCancelled} {
			views := []RequestView{rulesChangeView(st, t0, rulesChangeIn("s1", "vb", 1))}
			v, c, err := NewestRulesVersion("s1", views)
			if err != nil || v != "vb" || c != 1 {
				t.Fatalf("state %s: got %q %d %v, want vb 1 none", st, v, c, err)
			}
			if in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vb", text, views); err != nil || needed {
				t.Fatalf("state %s: got %v %v %v, want nothing needed", st, in, needed, err)
			}
		}
	})

	t.Run("another session and an ask request change nothing", func(t *testing.T) {
		other := rulesChangeView(StateWaiting, t0, rulesChangeIn("s2", "vx", 7))
		ask := rulesChangeView(StateWaiting, t0, CreateInput{
			Kind:   ReqAsk,
			Role:   RoleSession,
			Scope:  Scope{Kind: ScopeSession, ID: "s1"},
			Source: SourceRef{Type: "work", ID: "w1"},
		})
		views := []RequestView{other, ask}
		if v, c, err := NewestRulesVersion("s1", views); err != nil || v != "" || c != 0 {
			t.Fatalf("got %q %d %v, want nothing for this session", v, c, err)
		}
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vb", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:1", "vb:1", text)
	})

	t.Run("views given out of order still give the highest change", func(t *testing.T) {
		older := rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1))
		newest := rulesChangeView(StateWaiting, t0.Add(time.Minute), rulesChangeIn("s1", "vc", 3))
		for _, views := range [][]RequestView{{newest, older}, {older, newest}} {
			v, c, err := NewestRulesVersion("s1", views)
			if err != nil || v != "vc" || c != 3 {
				t.Fatalf("got %q %d %v, want vc 3 none", v, c, err)
			}
		}
		views := []RequestView{older, newest}
		if in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vc", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vd", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:4", "vd:4", text)
	})

	t.Run("a readable view gives version and change", func(t *testing.T) {
		v, c, ok := RulesRequestVersion(rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 7)).Request)
		if !ok || v != "va" || c != 7 {
			t.Fatalf("got %q %d %v, want va 7 true", v, c, ok)
		}
		bad := rulesChangeIn("s1", "vb", 1)
		bad.Source.ID = "vb:01"
		if _, _, ok := RulesRequestVersion(rulesChangeView(StateWaiting, t0, bad).Request); ok {
			t.Fatal("a change written with a leading zero is not a change")
		}
		ask := rulesChangeIn("s1", "vb", 1)
		ask.Kind = ReqAsk
		if _, _, ok := RulesRequestVersion(rulesChangeView(StateWaiting, t0, ask).Request); ok {
			t.Fatal("a request of another kind is not a rules request")
		}
	})

	t.Run("an unclear record refuses to decide", func(t *testing.T) {
		viewFor := func(sourceID string) RequestView {
			in := rulesChangeIn("s1", "vb", 1)
			in.Source.ID = sourceID
			return rulesChangeView(StateWaiting, t0, in)
		}
		wrongType := rulesChangeIn("s1", "vb", 1)
		wrongType.Source.Type = "work"
		cases := [][]RequestView{
			{rulesChangeView(StateWaiting, t0, wrongType)},
			{viewFor("vb")},
			{viewFor("vb:0")},
			{viewFor("vb:01")},
			{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1)), rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "vb", 1))},
		}
		for i, views := range cases {
			if v, c, err := NewestRulesVersion("s1", views); err == nil || !errors.Is(err, ErrRulesRecordUnclear) {
				t.Fatalf("case %d: got %q %d %v, want %v", i, v, c, err, ErrRulesRecordUnclear)
			}
			if in, needed, err := NextRulesRequest("s1", "", time.Time{}, "vb", text, views); err == nil || !errors.Is(err, ErrRulesRecordUnclear) || needed {
				t.Fatalf("case %d: got %v %v %v, want %v and nothing", i, in, needed, err, ErrRulesRecordUnclear)
			}
		}
	})

	t.Run("a current that is not a version is refused", func(t *testing.T) {
		for _, cur := range []string{"", "a:b", "a+b"} {
			in, needed, err := NextRulesRequest("s1", "", time.Time{}, cur, text, nil)
			if err == nil || !errors.Is(err, ErrRequestInput) || needed {
				t.Fatalf("current %q: got %v %v %v, want %v and nothing", cur, in, needed, err, ErrRequestInput)
			}
		}
	})

	t.Run("only this session's rules views with a readable version count", func(t *testing.T) {
		otherRole := rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "vb", 1))
		otherRole.Role = Role("other")
		if v, c, err := NewestRulesVersion("s1", []RequestView{otherRole}); err != nil || v != "" || c != 0 {
			t.Fatalf("got %q %d %v, want nothing for another role", v, c, err)
		}
		badVersion := rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "-a", 1))
		if _, _, err := NewestRulesVersion("s1", []RequestView{badVersion}); !errors.Is(err, ErrRulesRecordUnclear) {
			t.Fatalf("got %v, want ErrRulesRecordUnclear for a version starting with a dash", err)
		}
		plus := rulesChangeIn("s1", "vb", 1)
		plus.Source.ID = "vb:+1"
		if _, _, ok := RulesRequestVersion(rulesChangeView(StateWaiting, t0, plus).Request); ok {
			t.Fatal("a change written with a plus sign is not a change")
		}
	})

	t.Run("the latest view of the newest change decides the baseline", func(t *testing.T) {
		views := []RequestView{
			rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1)),
			rulesChangeView(StateWaiting, t0.Add(2*time.Hour), rulesChangeIn("s1", "va", 1)),
		}
		if in, needed, err := NextRulesRequest("s1", "vb", t0.Add(time.Hour), "va", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
	})

	t.Run("a current too long for a source ID is refused", func(t *testing.T) {
		long := "a" + strings.Repeat("b", 127)
		in, needed, err := NextRulesRequest("s1", "", time.Time{}, long, text, nil)
		if err == nil || !errors.Is(err, ErrRequestInput) || needed {
			t.Fatalf("got %v %v %v, want %v and nothing", in, needed, err, ErrRequestInput)
		}
	})

	t.Run("a session that is not an ID is refused", func(t *testing.T) {
		for _, sID := range []string{"", "s 1"} {
			in, needed, err := NextRulesRequest(sID, "", time.Time{}, "vb", text, nil)
			if err == nil || !errors.Is(err, ErrRequestInput) || needed {
				t.Fatalf("session %q: got %v %v %v, want %v and nothing", sID, in, needed, err, ErrRequestInput)
			}
		}
	})

	t.Run("another session's later view does not hide a needed request", func(t *testing.T) {
		views := []RequestView{
			rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1)),
			rulesChangeView(StateWaiting, t0.Add(2*time.Hour), rulesChangeIn("s2", "va", 1)),
		}
		in, needed, err := NextRulesRequest("s1", "vb", t0.Add(time.Hour), "va", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:2", "va:2", text)
	})

	t.Run("a later view of another role does not hide a needed request", func(t *testing.T) {
		other := rulesChangeView(StateWaiting, t0.Add(2*time.Hour), rulesChangeIn("s1", "va", 1))
		other.Role = Role("other")
		views := []RequestView{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1)), other}
		in, needed, err := NextRulesRequest("s1", "vb", t0.Add(time.Hour), "va", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:2", "va:2", text)
	})

	t.Run("a later view of an older change does not hide a needed request", func(t *testing.T) {
		views := []RequestView{
			rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 2)),
			rulesChangeView(StateWaiting, t0.Add(2*time.Hour), rulesChangeIn("s1", "vb", 1)),
		}
		in, needed, err := NextRulesRequest("s1", "vb", t0.Add(time.Hour), "va", text, views)
		if err != nil || !needed {
			t.Fatalf("got %v %v %v, want a request", in, needed, err)
		}
		rulesChangeExpectInput(t, in, "s1", "rules:session@session:s1:3", "va:3", text)
	})

	t.Run("a baseline given at the same time as the newest view loses to it", func(t *testing.T) {
		views := []RequestView{rulesChangeView(StateWaiting, t0, rulesChangeIn("s1", "va", 1))}
		if in, needed, err := NextRulesRequest("s1", "vb", t0, "va", text, views); err != nil || needed {
			t.Fatalf("got %v %v %v, want nothing needed", in, needed, err)
		}
	})
}
