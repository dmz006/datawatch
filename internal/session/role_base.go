package session

import "sync/atomic"

var roleBaseResolver atomic.Value // func(string) string

// SetRoleBaseResolver gives the package the role list as a function (it cannot
// import the list); f returns a role's built-in base, or the name itself.
func SetRoleBaseResolver(f func(name string) string) { roleBaseResolver.Store(f) }

// baseRole is the built-in role a role behaves like; identity with no resolver.
func baseRole(name string) string {
	if f, ok := roleBaseResolver.Load().(func(string) string); ok && f != nil {
		return f(name)
	}
	return name
}

// BaseRole is baseRole for callers outside the package that must treat a
// custom role like its base (the capacity admission query).
func BaseRole(name string) string { return baseRole(name) }
