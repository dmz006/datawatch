package session

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestManagerStart_BeforeLaunchRunsAfterTheGrantAndBeforeTheLaunch(t *testing.T) {
	for _, preAdmitted := range []bool{false, true} {
		mgr := admissionManager(t)
		var steps []string
		mgr.SetStartAdmitter(func(context.Context, StartAdmission) (func(), func(string), error) {
			steps = append(steps, "grant")
			return func() { steps = append(steps, "release") }, func(string) {}, nil
		})
		mgr.SetLLMBackend("test", func(context.Context, string, string, string, string) error {
			steps = append(steps, "launch")
			return nil
		})
		opts := &StartOptions{PreAdmitted: preAdmitted, BeforeLaunch: func() error {
			steps = append(steps, "before")
			return nil
		}}
		if _, err := mgr.Start(context.Background(), "task", "", t.TempDir(), opts); err != nil {
			t.Fatal(err)
		}
		want := []string{"grant", "before", "launch"}
		if preAdmitted {
			want = want[1:]
		}
		if !slices.Equal(steps, want) {
			t.Fatalf("preAdmitted=%v: %v, want %v", preAdmitted, steps, want)
		}

		steps = nil
		opts.BeforeLaunch = func() error { return errors.New("not saved") }
		before := len(mgr.ListSessions())
		if _, err := mgr.Start(context.Background(), "task", "", t.TempDir(), opts); err == nil {
			t.Fatal("started although BeforeLaunch failed")
		}
		want = []string{"grant", "release"}
		if preAdmitted {
			want = nil
		}
		if !slices.Equal(steps, want) || len(mgr.ListSessions()) != before {
			t.Fatalf("preAdmitted=%v after a refusal: %v, sessions %d->%d", preAdmitted, steps, before, len(mgr.ListSessions()))
		}
	}
}
