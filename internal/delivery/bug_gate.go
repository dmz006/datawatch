package delivery

import "context"

const ReasonBugNotOnMain = "bug_not_on_main"

type bugGate struct {
	Verifier
	onMain func(r Request) (bool, error)
}

func NewBugGate(inner Verifier, onMain func(r Request) (bool, error)) Verifier {
	return &bugGate{Verifier: inner, onMain: onMain}
}

func (g *bugGate) Check(ctx context.Context, r Request) (Verdict, error) {
	v, err := g.Verifier.Check(ctx, r)
	if err != nil {
		return Verdict{}, err
	}
	return g.gate(r, v)
}

func (g *bugGate) Waive(ctx context.Context, c Caller, r Request, in ReasonInput) (Verdict, error) {
	v, err := g.Verifier.Waive(ctx, c, r, in)
	if err != nil {
		return Verdict{}, err
	}
	return g.gate(r, v)
}

func (g *bugGate) gate(r Request, v Verdict) (Verdict, error) {
	if r.Kind != ReqBug || !v.Closes {
		return v, nil
	}
	// A nil or failing onMain cannot tell, so the bug stays open.
	if g.onMain != nil {
		if on, err := g.onMain(r); err == nil && on {
			return v, nil
		}
	}
	v.Closes = false
	v.Reason = ReasonBugNotOnMain
	return v, nil
}
