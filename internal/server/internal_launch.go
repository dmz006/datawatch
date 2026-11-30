package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/dmz006/datawatch/internal/capacity"
	"github.com/dmz006/datawatch/internal/federation"
)

// InternalLaunchHeader marks a session start the daemon itself issued over its
// own loopback (an autonomous worker, a verifier, a judge, a supervisor loop
// job). Its value is "<class>:<token>". The token is random per daemon
// process and never leaves it, so no client can forge the marker; the request
// body (one_shot included) has no say in admission.
const InternalLaunchHeader = "X-Datawatch-Internal-Launch"

// InternalModelUseHeader names the use (plan, task, check) a daemon start is
// for. A start that carries it is refused when the resolved model entry does
// not allow that use. It only ever restricts a start, so it needs no token.
const InternalModelUseHeader = "X-Datawatch-Model-Use"

// agentStart reports whether a request starts sessions for an agent: it carries
// a session's own credential, or it is a call the daemon makes for one
// (federation.HeaderAgentStart). An agent using the daemon's token cannot be
// told apart from the operator.
func agentStart(r *http.Request) bool {
	return sessionCapsFromContext(r.Context()) != nil || r.Header.Get(federation.HeaderAgentStart) != ""
}

var internalLaunchToken = func() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("internal launch token: " + err.Error())
	}
	return hex.EncodeToString(b)
}()

// InternalLaunchValue is the header value the daemon's own loopback callers
// send for class (capacity.ClassWorker or capacity.ClassSupervisor).
func InternalLaunchValue(class capacity.Class) string {
	return string(class) + ":" + internalLaunchToken
}

// startAdmissionClass decides how a session start is admitted, and, for a
// supervisor credential, which credential did it. Only a request carrying the
// daemon's own marker is a worker (already admitted upstream by the manager that
// launched it) or a supervisor; a request authenticated with a supervisor
// credential is a supervisor too. Everything else, including a request that
// claims one_shot, is an operator start.
func (s *Server) startAdmissionClass(r *http.Request) (capacity.Class, string) {
	v := r.Header.Get(InternalLaunchHeader)
	if class, token, ok := strings.Cut(v, ":"); ok && subtle.ConstantTimeCompare([]byte(token), []byte(internalLaunchToken)) == 1 {
		switch c := capacity.Class(class); c {
		case capacity.ClassWorker, capacity.ClassSupervisor:
			return c, ""
		}
	}
	if name := s.supervisorCredentialName(r); name != "" {
		return capacity.ClassSupervisor, name
	}
	return capacity.ClassOperator, ""
}
