//go:build !unix

package runner

import "os/exec"

// There are no process groups to use here: a timeout stops the command itself.
func ownProcessGroup(*exec.Cmd) func() { return func() {} }
