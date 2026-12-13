package whois

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

type row struct {
	name string
	in   Credential
	want Caller
}

func check(t *testing.T, rows []row) {
	t.Helper()
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			if got := From(r.in); got != r.want {
				t.Fatalf("From(%+v) = %+v, want %+v", r.in, got, r.want)
			}
		})
	}
}

// Source: design piece 68 (who is this), second design read change 19: one row per branch of the web API builder.
func TestFromReproducesTheWebAPIRules(t *testing.T) {
	web := func(c Credential) Credential { c.Surface = SurfaceREST; return c }
	operator := Caller{Kind: CallerOperator, Surface: SurfaceREST}
	unknown := Caller{Kind: CallerSessionUnknown, Surface: SurfaceREST}
	long := strings.Repeat("a", 129)
	check(t, []row{
		{"none of these", web(Credential{}), operator},
		{"surface header cli", web(Credential{SurfaceHeader: "cli"}), Caller{Kind: CallerOperator, Surface: SurfaceCLI}},
		{"surface header chat", web(Credential{SurfaceHeader: "chat"}), Caller{Kind: CallerOperator, Surface: SurfaceChat}},
		{"surface header anything else", web(Credential{SurfaceHeader: "daemon"}), operator},
		{"session credential with a session id",
			web(Credential{SessionPresented: true, SessionID: "host-1a2b"}),
			Caller{Kind: CallerSession, SessionID: "host-1a2b", Surface: SurfaceREST}},
		{"session credential with an empty id", web(Credential{SessionPresented: true}), unknown},
		{"session credential shared by no one session",
			web(Credential{SessionPresented: true, SessionID: "instance:tool", SharedID: true}), unknown},
		{"session credential wins over peer and headers",
			web(Credential{SessionPresented: true, Peer: "y", CallerHeader: "peer:z", SurfaceHeader: "cli"}),
			Caller{Kind: CallerSessionUnknown, Surface: SurfaceCLI}},
		{"peer", web(Credential{PeerPresented: true, Peer: "y", CallerHeader: "session:x"}),
			Caller{Kind: CallerPeer, Peer: "y", Surface: SurfaceREST}},
		{"peer with no name is still a peer", web(Credential{PeerPresented: true}),
			Caller{Kind: CallerPeer, Surface: SurfaceREST}},
		{"peer set by name only", web(Credential{Peer: "y"}), Caller{Kind: CallerPeer, Peer: "y", Surface: SurfaceREST}},
		{"caller header session", web(Credential{CallerHeader: "session:x"}),
			Caller{Kind: CallerSessionUnknown, ClaimedSession: "x", Surface: SurfaceREST}},
		{"caller header peer", web(Credential{CallerHeader: "peer:y"}),
			Caller{Kind: CallerPeer, Peer: "y", Surface: SurfaceREST}},
		{"caller header malformed session", web(Credential{CallerHeader: "session:a b"}), unknown},
		{"caller header malformed peer", web(Credential{CallerHeader: "peer:" + long}), Caller{Kind: CallerPeer, Surface: SurfaceREST}},
		{"caller header session named unknown", web(Credential{CallerHeader: "session:unknown"}), unknown},
		{"caller header peer named unknown", web(Credential{CallerHeader: "peer:unknown"}), Caller{Kind: CallerPeer, Surface: SurfaceREST}},
		{"caller header with another prefix", web(Credential{CallerHeader: "operator:x"}), operator},
		{"tool server fields are not read",
			web(Credential{SessionID: "host-1a2b", Principal: "session-scoped", OwnSession: "x"}), operator},
		{"a surface with no rules is never the operator", Credential{Surface: SurfaceDaemon}, Caller{Surface: SurfaceDaemon}},
		{"no surface is never the operator", Credential{}, Caller{}},
	})
}

// Source: design piece 68 (who is this), second design read change 19: one row per case of the tool server builder.
func TestFromReproducesTheToolServerRules(t *testing.T) {
	tool := func(c Credential) Credential { c.Surface = SurfaceMCP; return c }
	operator := Caller{Kind: CallerOperator, Surface: SurfaceMCP}
	unknown := Caller{Kind: CallerSessionUnknown, Surface: SurfaceMCP}
	peer := Caller{Kind: CallerPeer, Peer: "y", Surface: SurfaceMCP}
	check(t, []row{
		{"session id", tool(Credential{SessionID: "host-1a2b", Principal: "session-scoped", Peer: "y"}),
			Caller{Kind: CallerSession, SessionID: "host-1a2b", Surface: SurfaceMCP}},
		{"shared id", tool(Credential{SessionID: "instance:tool", SharedID: true, Peer: "y"}), unknown},
		{"principal session-scoped", tool(Credential{Principal: "session-scoped", Peer: "y"}), unknown},
		{"peer", tool(Credential{PeerPresented: true, Peer: "y", Principal: "peer:z"}), peer},
		{"peer with no name is still a peer", tool(Credential{PeerPresented: true}), Caller{Kind: CallerPeer, Surface: SurfaceMCP}},
		{"peer set by name only", tool(Credential{Peer: "y"}), peer},
		{"principal peer", tool(Credential{Principal: "peer:y", OwnSession: "x"}), peer},
		{"any other principal", tool(Credential{Principal: "someone", OwnSession: "x"}), unknown},
		{"tool server's own session setting", tool(Credential{Principal: "admin", OwnSession: "x"}),
			Caller{Kind: CallerSessionUnknown, ClaimedSession: "x", Surface: SurfaceMCP}},
		{"principal admin", tool(Credential{Principal: "admin"}), operator},
		{"none", tool(Credential{}), operator},
		{"web fields are not read",
			tool(Credential{SessionPresented: true, CallerHeader: "peer:y", SurfaceHeader: "cli"}), operator},
	})
}

// Source: design piece 68, "every new record of an action keeps three fields, separately".
func TestAttributionKeepsCallerNameGivenAndSurfaceApart(t *testing.T) {
	c := Caller{Kind: CallerSession, SessionID: "host-1a2b", Surface: SurfaceMCP, ClaimedName: "planner"}
	for _, tc := range []struct {
		in   Caller
		want string
	}{
		{c, `{"caller":"session:host-1a2b","name_given":"planner","surface":"mcp"}`},
		{Caller{Kind: CallerOperator, Surface: SurfaceCLI}, `{"caller":"admin-token","surface":"cli"}`},
	} {
		got, err := json.Marshal(tc.in.Attribution())
		if err != nil || string(got) != tc.want {
			t.Fatalf("attribution = %s, %v, want %s", got, err, tc.want)
		}
	}
}

// Source: second design read change 19: the package imports no other datawatch package.
func TestWhoisImportsNoDatawatchPackage(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	parsed := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		parsed++
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(path, "github.com/dmz006/datawatch/") {
				t.Errorf("%s imports %s", name, path)
			}
		}
	}
	if parsed < 2 {
		t.Fatalf("parsed %d files of the package", parsed)
	}
}
