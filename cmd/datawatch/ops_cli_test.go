// Source: the operation definition design (piece 58), part A item 3, "the command line adapter".

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dmz006/datawatch/internal/ops"
)

type opsCLIStandInInput struct {
	Project  string   `json:"project" desc:"Pause only this project"`
	Reason   string   `json:"reason" required:"true" desc:"Why work is paused"`
	Actor    string   `json:"actor" cli:"-"`
	Peers    []string `json:"peers" cli:"peer" desc:"Also send to this peer"`
	AllPeers bool     `json:"all_peers" cli:"peers"`
}

// opsCLIStandIn stands in for the pause-set definition, which has not moved yet.
func opsCLIStandIn(t *testing.T, form ops.ReplyForm) *ops.Registry {
	t.Helper()
	reg := &ops.Registry{}
	out := ops.Offer{Reason: "stand-in"}
	if err := reg.Register(ops.Definition{
		ID:          "pause.set",
		Summary:     "Pause new work",
		Description: "Running tasks finish.",
		Examples:    []ops.Example{{Name: "freeze", Input: json.RawMessage(`{"reason":"release freeze","all_peers":true}`)}},
		Input:       reflect.TypeOf(opsCLIStandInInput{}),
		Output:      reflect.TypeOf(map[string]any{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/pause"},
			CLI:  ops.CLIName{Words: []string{"pause"}, Reply: ops.Reply{Form: form, Title: "pause"}},
		},
		Permission: "pause:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: ops.Offer{Offered: true}, CLI: ops.Offer{Offered: true}, MCP: out, Chat: out, OpenAPI: out,
			WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// "A cobra command from Names.CLI, flags from the input struct, RunE calls daemonJSON with the REST method and path."
func TestProducedCommandCallsTheRouteAndPrintsTheReply(t *testing.T) {
	var method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, body = r.Method, r.URL.Path, string(b)
		_, _ = io.WriteString(w, `{"paused":true}`)
	}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	for _, c := range []struct {
		form ops.ReplyForm
		want string
	}{
		{ops.ReplyJSON, "{\n  \"paused\": true\n}\n"},
		{ops.ReplyTitleBody, "pause\n{\n  \"paused\": true\n}\n"},
	} {
		root := &cobra.Command{Use: "datawatch"}
		if err := addOpsCommands(root, opsCLIStandIn(t, c.form)); err != nil {
			t.Fatal(err)
		}
		root.SetArgs([]string{"pause", "--reason", "release freeze", "--peer", "laptop", "--peer", "desk", "--peers"})
		var runErr error
		printed := captureStdout(t, func() { runErr = root.Execute() })
		if runErr != nil {
			t.Fatal(runErr)
		}
		if method != http.MethodPost || path != "/api/pause" {
			t.Fatalf("called %s %s", method, path)
		}
		// A flag that was not given is not sent.
		if want := `{"all_peers":true,"peers":["laptop","desk"],"reason":"release freeze"}`; body != want {
			t.Fatalf("body = %s, want %s", body, want)
		}
		if printed != c.want {
			t.Fatalf("%s reply printed %q, want %q", c.form, printed, c.want)
		}
	}
}

// Design part A item 3: "Short/Long/Example from the definition", and a required input is a required flag.
func TestProducedCommandHelpAndFlagsComeFromTheDefinition(t *testing.T) {
	root := &cobra.Command{Use: "datawatch", SilenceUsage: true, SilenceErrors: true}
	if err := addOpsCommands(root, opsCLIStandIn(t, ops.ReplyJSON)); err != nil {
		t.Fatal(err)
	}
	cmd, _, err := root.Find([]string{"pause"})
	if err != nil {
		t.Fatal(err)
	}
	want := "  # freeze\n  datawatch pause --reason \"release freeze\" --peers"
	if cmd.Short != "Pause new work" || cmd.Long != "Running tasks finish." || cmd.Example != want {
		t.Fatalf("help = %q / %q / %q", cmd.Short, cmd.Long, cmd.Example)
	}
	if f := cmd.Flags().Lookup("project"); f == nil || f.Usage != "Pause only this project" {
		t.Fatalf("--project = %+v", f)
	}
	if cmd.Flags().Lookup("actor") != nil {
		t.Fatal(`a field tagged cli:"-" must have no flag`)
	}
	root.SetArgs([]string{"pause"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("pause with no --reason: %v", err)
	}
}

// The card: produced commands sit "beside the hand-written ones"; docs/howto/pause-new-work.md keeps `pause status`.
func TestProducedCommandJoinsAHandWrittenGroupAndNeverReplacesACommand(t *testing.T) {
	root := &cobra.Command{Use: "datawatch"}
	group := &cobra.Command{Use: "pause"}
	group.AddCommand(&cobra.Command{Use: "status", Run: func(*cobra.Command, []string) {}})
	root.AddCommand(group)
	if err := addOpsCommands(root, opsCLIStandIn(t, ops.ReplyJSON)); err != nil {
		t.Fatal(err)
	}
	if len(root.Commands()) != 1 || !group.Runnable() || len(group.Commands()) != 1 {
		t.Fatalf("the definition did not join the hand-written group: %d commands", len(root.Commands()))
	}

	taken := &cobra.Command{Use: "datawatch"}
	taken.AddCommand(newPauseCmd())
	if err := addOpsCommands(taken, opsCLIStandIn(t, ops.ReplyJSON)); err == nil {
		t.Fatal("a definition replaced a hand-written command that still runs")
	}
}

type opsCLIGetInput struct {
	Peers bool `json:"peers" desc:"Include peers"`
}

type opsCLIServerInput struct {
	Server string `json:"server" desc:"Which server"`
}

func opsCLIStandInFor(t *testing.T, method string, input reflect.Type) *ops.Registry {
	t.Helper()
	reg := &ops.Registry{}
	out := ops.Offer{Reason: "stand-in"}
	if err := reg.Register(ops.Definition{
		ID:          "p.read",
		Summary:     "Read p",
		Description: "Reads p.",
		Input:       input,
		Output:      reflect.TypeOf(map[string]any{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: method, Path: "/api/p"},
			CLI:  ops.CLIName{Words: []string{"p"}, Reply: ops.Reply{Form: ops.ReplyJSON}},
		},
		Permission: "p:read",
		Level:      "all",
		Mode:       ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: ops.Offer{Offered: true}, CLI: ops.Offer{Offered: true}, MCP: out, Chat: out, OpenAPI: out,
			WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// Design part A item 3, the command line adapter: a GET's input travels in the query, as the agent tool and chat adapter send it.
func TestProducedGetCommandSendsFlagsInTheQueryAndNoBody(t *testing.T) {
	var method, uri, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, uri, body = r.Method, r.URL.RequestURI(), string(b)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, opsCLIStandInFor(t, http.MethodGet, reflect.TypeOf(opsCLIGetInput{}))); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"p", "--peers"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if method != http.MethodGet || uri != "/api/p?peers=true" || body != "" {
		t.Fatalf("called %s %s with body %q", method, uri, body)
	}
}

// Design part A item 3: a produced flag never hides a global flag; the definition is refused at start.
func TestProducedCommandRefusesAFlagNamedLikeAGlobalFlag(t *testing.T) {
	root := &cobra.Command{Use: "datawatch"}
	root.PersistentFlags().String("server", "", "name of remote datawatch server")
	err := addOpsCommands(root, opsCLIStandInFor(t, http.MethodPost, reflect.TypeOf(opsCLIServerInput{})))
	if err == nil || !strings.Contains(err.Error(), "--server") {
		t.Fatalf("a field named server was accepted: %v", err)
	}
}
