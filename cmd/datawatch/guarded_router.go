package main

import (
	"fmt"
	"runtime/debug"
)

// runRouterGuarded runs one chat router and turns a panic into an error, so a
// fault in one backend's callbacks ends that router and not the daemon.
func runRouterGuarded(name string, run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Printf("[%s] router panic (recovered): %v\n%s", name, p, debug.Stack())
			err = fmt.Errorf("%s router panic: %v", name, p)
		}
	}()
	return run()
}
