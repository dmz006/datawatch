package main

import (
	"errors"
	"strings"
	"testing"
)

// Source: feature 05-F037 line 3, a panic in one chat router must not end the daemon.
// Stand-in: a panicking func replaces r.Run; the four call sites in runStart are covered only by a later daemon run.
func TestRunRouterGuarded_PanicIsContained(t *testing.T) {
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("runRouterGuarded let a panic out of the router: %v", p)
			}
		}()
		err = runRouterGuarded("Telegram", func() error { panic("backend callback blew up") })
	}()
	if err == nil || !strings.Contains(err.Error(), "Telegram") || !strings.Contains(err.Error(), "backend callback blew up") {
		t.Errorf("error = %v, want one naming the router and the panic value", err)
	}
}

// Source: feature 05-F037 line 3, the guard must not change a router's own result.
func TestRunRouterGuarded_PassesResultThrough(t *testing.T) {
	want := errors.New("listen failed")
	if got := runRouterGuarded("Slack", func() error { return want }); got != want {
		t.Errorf("error = %v, want %v", got, want)
	}
	if got := runRouterGuarded("Slack", func() error { return nil }); got != nil {
		t.Errorf("error = %v, want nil", got)
	}
}
