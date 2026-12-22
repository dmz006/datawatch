package main

import (
	"fmt"
	"runtime/debug"
)

// A panic on a router's goroutine would end the daemon. A backend that runs its
// handlers elsewhere has to recover there: recover does not cross goroutines.
func runRouterGuarded(name string, run func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Printf("[%s] router panic (recovered): %v\n%s", name, p, debug.Stack())
			err = fmt.Errorf("%s router panic: %v", name, p)
		}
	}()
	return run()
}
