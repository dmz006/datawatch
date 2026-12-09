// Package roles holds the one list of roles a session can have.
package roles

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
)

// Role is one entry of the list. Its settings are rows of the settings table
// and a role grants no permissions, so neither is a field here.
type Role struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Base        string `json:"base,omitempty"`
	BuiltIn     bool   `json:"built_in"`
}

const maxNameLen = 64

var builtInNames = []string{"worker", "verifier", "planner", "judge", "supervisor", "doer", "watcher"}

var reservedNames = []string{"session", "interactive", "operator"}

var namePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func builtIns() []Role {
	out := make([]Role, 0, len(builtInNames))
	for _, n := range builtInNames {
		out = append(out, Role{ID: "builtin-" + n, Name: n, Base: n, BuiltIn: true})
	}
	return out
}

func isBuiltIn(name string) bool {
	for _, n := range builtInNames {
		if n == name {
			return true
		}
	}
	return false
}

func isReserved(name string) bool {
	if isBuiltIn(name) {
		return true
	}
	for _, n := range reservedNames {
		if n == name {
			return true
		}
	}
	return false
}

func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("role name is empty")
	}
	if len(name) > maxNameLen || !namePattern.MatchString(name) {
		return fmt.Errorf("role name %q must be lower case letters, digits and hyphens, at most %d characters", name, maxNameLen)
	}
	if isReserved(name) {
		return fmt.Errorf("role name %q is reserved", name)
	}
	return nil
}

func validateBase(base string) error {
	if !isBuiltIn(base) {
		return fmt.Errorf("base %q is not a built-in role", base)
	}
	return nil
}

func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("role id: %w", err)
	}
	return "role-" + hex.EncodeToString(b[:]), nil
}
