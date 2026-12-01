package delivery

import (
	"context"
	"errors"
	"testing"
	"time"
)

type bugGateFake struct {
	verdict Verdict
	err     error
}

func (f *bugGateFake) Prepare(ctx context.Context, r Request, content RequestContent) error {
	return nil
}

func (f *bugGateFake) Holder(ctx context.Context, requestID, sessionID string) error { return nil }

func (f *bugGateFake) Started(ctx context.Context, requestID string, kind RequestKind) error {
	return nil
}

func (f *bugGateFake) Check(ctx context.Context, r Request) (Verdict, error) { return f.verdict, f.err }

func (f *bugGateFake) Rework(ctx context.Context, r Request) (bool, error) { return true, nil }

func (f *bugGateFake) Waive(ctx context.Context, c Caller, r Request, in ReasonInput) (Verdict, error) {
	return f.verdict, f.err
}

func TestSrcBugCloseWaitsForMain(t *testing.T) {
	onMainErr := errors.New("cannot tell")
	innerErr := errors.New("inner failed")
	nonClosingReason := "needs_rework"

	closing := Verdict{At: time.Now(), Status: "verified", Closes: true}
	nonClosing := Verdict{At: time.Now(), Status: "open", NotMet: true, Reason: nonClosingReason}

	cases := []struct {
		name          string
		kind          RequestKind
		verdict       Verdict
		innerErr      error
		onMain        func(r Request) (bool, error)
		viaWaive      bool
		wantErr       error
		wantCloses    bool
		wantReason    string
		wantStatus    string
		wantNotMet    bool
		wantMainCalls int
	}{
		{
			name:          "bug closes and fix is on main",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return true, nil },
			wantCloses:    true,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "bug not on main",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return false, nil },
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "bug onMain error",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return true, onMainErr },
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "bug onMain nil",
			kind:          ReqBug,
			verdict:       closing,
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 0,
		},
		{
			name:          "waive bug closes and fix is on main",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return true, nil },
			viaWaive:      true,
			wantCloses:    true,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "waive bug not on main",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return false, nil },
			viaWaive:      true,
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "waive bug onMain error",
			kind:          ReqBug,
			verdict:       closing,
			onMain:        func(r Request) (bool, error) { return true, onMainErr },
			viaWaive:      true,
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 1,
		},
		{
			name:          "waive bug onMain nil",
			kind:          ReqBug,
			verdict:       closing,
			viaWaive:      true,
			wantCloses:    false,
			wantReason:    ReasonBugNotOnMain,
			wantStatus:    "verified",
			wantMainCalls: 0,
		},
		{
			name:          "ask verdict untouched",
			kind:          ReqAsk,
			verdict:       closing,
			wantCloses:    true,
			wantStatus:    "verified",
			wantMainCalls: 0,
		},
		{
			name:          "non closing bug keeps own reason",
			kind:          ReqBug,
			verdict:       nonClosing,
			wantCloses:    false,
			wantReason:    nonClosingReason,
			wantStatus:    "open",
			wantNotMet:    true,
			wantMainCalls: 0,
		},
		{
			name:          "check inner error returned as is",
			kind:          ReqBug,
			verdict:       closing,
			innerErr:      innerErr,
			wantErr:       innerErr,
			wantMainCalls: 0,
		},
		{
			name:          "waive inner error returned as is",
			kind:          ReqBug,
			verdict:       closing,
			innerErr:      innerErr,
			viaWaive:      true,
			wantErr:       innerErr,
			wantMainCalls: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			onMain := tc.onMain
			if onMain != nil {
				probe := onMain
				onMain = func(r Request) (bool, error) {
					calls++
					return probe(r)
				}
			}
			inner := &bugGateFake{verdict: tc.verdict, err: tc.innerErr}
			gate := NewBugGate(inner, onMain)

			var v Verdict
			var err error
			if tc.viaWaive {
				v, err = gate.Waive(context.Background(), Caller{Kind: CallerOperator}, Request{ID: "r-bug", Kind: tc.kind}, ReasonInput{})
			} else {
				v, err = gate.Check(context.Background(), Request{ID: "r-bug", Kind: tc.kind})
			}

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
			if v.Closes != tc.wantCloses {
				t.Errorf("Closes = %v, want %v", v.Closes, tc.wantCloses)
			}
			if v.Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", v.Reason, tc.wantReason)
			}
			if v.Status != tc.wantStatus {
				t.Errorf("Status = %q, want %q", v.Status, tc.wantStatus)
			}
			if v.NotMet != tc.wantNotMet {
				t.Errorf("NotMet = %v, want %v", v.NotMet, tc.wantNotMet)
			}
			if calls != tc.wantMainCalls {
				t.Errorf("onMain called %d times, want %d", calls, tc.wantMainCalls)
			}
		})
	}
}
