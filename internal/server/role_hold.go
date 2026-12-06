package server

import (
	"fmt"
	"strings"
)

// holdLaunchRole holds the named role so it cannot be deleted while a start
// records it. The returned release is always safe to call.
func (s *Server) holdLaunchRole(role string) (release func(), err error) {
	role = strings.TrimSpace(role)
	if role == "" || s.roleList == nil {
		return func() {}, nil
	}
	release, err = s.roleList.Hold(role)
	if err != nil {
		return func() {}, fmt.Errorf("launch_role %q: %w", role, err)
	}
	return release, nil
}
