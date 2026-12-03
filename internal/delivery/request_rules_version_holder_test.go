package delivery

import "testing"

// Source: CHANGELOG.md [Unreleased] Fixed, rules version given is cleared when the holder ends.
func TestReqRulesVersionGivenDoesNotFollowToANewHolder(t *testing.T) {
	f := newReqFx(t, nil)
	version := "rules-a"
	f.s.opts.RulesVersion = func(Scope) string { return version }
	f.supervise("a", "claude-code")
	v := f.create(ReqWake)
	f.take(v.ID, "a")
	f.end("a")

	version = "rules-b"
	f.supervise("b", "claude-code")
	rep := f.take(v.ID, "b")
	if rep.RulesVersion != "rules-b" || rep.Request.RulesVersionGiven != "rules-b" {
		t.Fatalf("reply %+v", rep)
	}
	if got := f.get(v.ID).RulesVersionGiven; got != "rules-b" {
		t.Fatalf("saved request names %q, want rules-b", got)
	}
}

func TestReqRulesVersionGivenStaysWithTheSameHolder(t *testing.T) {
	f := newReqFx(t, nil)
	version := "rules-a"
	f.s.opts.RulesVersion = func(Scope) string { return version }
	f.supervise("a", "claude-code")
	v := f.create(ReqWake)
	f.take(v.ID, "a")

	version = "rules-b"
	rep := f.take(v.ID, "a")
	if rep.RulesVersion != "rules-a" || rep.Request.RulesVersionGiven != "rules-a" {
		t.Fatalf("repeat take reply %+v, want rules-a", rep)
	}
	if got := f.get(v.ID).RulesVersionGiven; got != "rules-a" {
		t.Fatalf("saved request names %q, want rules-a", got)
	}
}
