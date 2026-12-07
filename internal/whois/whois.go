// Package whois answers who made a call. It imports no datawatch package so that every one can use it.
package whois

import (
	"regexp"
	"strings"
)

// CallerKind is what datawatch saw from the credential.
type CallerKind string

const (
	// CallerOperator is the daemon's own token. It is not proof of a person.
	CallerOperator CallerKind = "operator"
	// CallerSession is a per-session credential whose session datawatch named.
	CallerSession CallerKind = "session"
	// CallerSessionUnknown is a session credential with no known session.
	CallerSessionUnknown CallerKind = "session_unknown"
	CallerPeer           CallerKind = "peer"
	// CallerDatawatch is the daemon itself. No surface may build one.
	CallerDatawatch CallerKind = "datawatch"
)

// Surface is the way a call came in.
type Surface string

const (
	SurfaceREST   Surface = "rest"
	SurfaceMCP    Surface = "mcp"
	SurfaceCLI    Surface = "cli"
	SurfaceChat   Surface = "chat"
	SurfaceDaemon Surface = "daemon"
)

// Caller is who made a call. Every field but the two Claimed ones comes from
// the credential. No request body can set them.
type Caller struct {
	Kind      CallerKind
	SessionID string // CallerSession only: the full session ID
	Peer      string // CallerPeer only
	Surface   Surface
	// ClaimedName is what the call said about itself, as is ClaimedSession.
	// A claimed session may only count against a caller, never make it a holder.
	ClaimedName    string
	ClaimedSession string
}

// Observed is the caller as it is recorded.
func (c Caller) Observed() string {
	switch c.Kind {
	case CallerSession:
		return "session:" + c.SessionID
	case CallerSessionUnknown:
		return "session:unknown"
	case CallerPeer:
		return "peer:" + c.Peer
	case CallerDatawatch:
		return "datawatch"
	case CallerOperator:
		return "admin-token"
	}
	return "unknown"
}

// Holds is the only test behind take, seen, accept, report and decline:
// everyone else is refused, and the real caller is recorded.
func (c Caller) Holds(holderID string) bool {
	return c.Kind == CallerSession && c.SessionID != "" && c.SessionID == holderID
}

// Attribution keeps the real caller apart from the name the call gave, in a stored record of an action.
type Attribution struct {
	Caller    string  `json:"caller"`
	NameGiven string  `json:"name_given,omitempty"`
	Surface   Surface `json:"surface"`
}

func (c Caller) Attribution() Attribution {
	return Attribution{Caller: c.Observed(), NameGiven: c.ClaimedName, Surface: c.Surface}
}

// Credential is what a surface extracted from a call; the surface extracts, From decides.
type Credential struct {
	Surface          Surface // the surface asking: SurfaceREST or SurfaceMCP
	SessionPresented bool
	SessionID        string
	SharedID         bool // SessionID belongs to no one session
	PeerPresented    bool // set for a peer even when its name is empty
	Peer             string
	Principal        string
	CallerHeader     string
	SurfaceHeader    string
	OwnSession       string // the tool server's own session setting
}

var callerHeaderRe = regexp.MustCompile(`^(session|peer):[A-Za-z0-9._-]{1,128}$`)

// From leaves Kind empty for a surface it has no rules for, so that nothing becomes the operator by omission.
func From(cred Credential) Caller {
	switch cred.Surface {
	case SurfaceREST:
		return fromWebAPI(cred)
	case SurfaceMCP:
		return fromToolServer(cred)
	}
	return Caller{Surface: cred.Surface}
}

// The caller header can only lower an admin call to an unnamed session or a peer: neither holds anything.
func fromWebAPI(cred Credential) Caller {
	c := Caller{Kind: CallerOperator, Surface: SurfaceREST}
	switch Surface(cred.SurfaceHeader) {
	case SurfaceCLI:
		c.Surface = SurfaceCLI
	case SurfaceChat:
		c.Surface = SurfaceChat
	}
	if cred.SessionPresented {
		if cred.SessionID == "" || cred.SharedID {
			c.Kind = CallerSessionUnknown
		} else {
			c.Kind, c.SessionID = CallerSession, cred.SessionID
		}
		return c
	}
	if cred.PeerPresented || cred.Peer != "" {
		c.Kind, c.Peer = CallerPeer, cred.Peer
		return c
	}
	kind, name, found := strings.Cut(cred.CallerHeader, ":")
	if !found || (kind != "session" && kind != "peer") {
		return c
	}
	if !callerHeaderRe.MatchString(cred.CallerHeader) || name == "unknown" {
		name = ""
	}
	if kind == "peer" {
		c.Kind, c.Peer = CallerPeer, name
	} else {
		c.Kind, c.ClaimedSession = CallerSessionUnknown, name
	}
	return c
}

func fromToolServer(cred Credential) Caller {
	c := Caller{Kind: CallerOperator, Surface: SurfaceMCP}
	switch {
	case cred.SessionID != "" && !cred.SharedID:
		c.Kind, c.SessionID = CallerSession, cred.SessionID
	case cred.SessionID != "" || cred.Principal == "session-scoped":
		c.Kind = CallerSessionUnknown
	case cred.PeerPresented || cred.Peer != "":
		c.Kind, c.Peer = CallerPeer, cred.Peer
	case strings.HasPrefix(cred.Principal, "peer:"):
		c.Kind, c.Peer = CallerPeer, strings.TrimPrefix(cred.Principal, "peer:")
	case cred.Principal != "" && cred.Principal != "admin":
		c.Kind = CallerSessionUnknown
	case cred.OwnSession != "":
		// The tool server's own setting is not a credential.
		c.Kind, c.ClaimedSession = CallerSessionUnknown, cred.OwnSession
	}
	return c
}
