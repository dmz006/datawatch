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
	"github.com/spf13/pflag"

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
	taken.AddCommand(&cobra.Command{Use: "pause", Run: func(*cobra.Command, []string) {}})
	err := addOpsCommands(taken, opsCLIStandIn(t, ops.ReplyJSON))
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("a definition replaced a hand-written command that still runs: %v", err)
	}
}

// Design part A item 3: a definition not offered on the command line adds nothing.
func TestProducedCommandAddsNothingWhenNotOffered(t *testing.T) {
	reg := &ops.Registry{}
	out := ops.Offer{Reason: "stand-in"}
	if err := reg.Register(ops.Definition{
		ID: "p.hidden", Summary: "Hidden", Description: "Not on the command line.",
		Input: reflect.TypeOf(struct{}{}), Output: reflect.TypeOf(map[string]any{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/hidden"},
		},
		Permission: "p:write", Level: "all", Mode: ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: ops.Offer{Offered: true}, CLI: ops.Offer{Reason: "not on the command line"},
			MCP: out, Chat: out, OpenAPI: out, WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, reg); err != nil {
		t.Fatal(err)
	}
	if len(root.Commands()) != 0 || root.Runnable() {
		t.Fatalf("a definition not offered on the command line added %d commands", len(root.Commands()))
	}
}

type opsCLIGetInput struct {
	Peers   bool     `json:"peers" desc:"Include peers"`
	Project string   `json:"project" desc:"Only this project"`
	Tags    []string `json:"tags" desc:"Only these tags"`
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
	root.SetArgs([]string{"p", "--peers", "--project", "demo", "--tags", "a", "--tags", "b"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if method != http.MethodGet || uri != "/api/p?peers=true&project=demo&tags=a&tags=b" || body != "" {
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

// Design part A item 3: a title_body reply whose answer is empty prints the title and "ok".
func TestProducedCommandPrintsOKForAnEmptyTitleBodyAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, opsCLIStandIn(t, ops.ReplyTitleBody)); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"pause", "--reason", "release freeze"})
	var runErr error
	printed := captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if printed != "pause\nok\n" {
		t.Fatalf("printed %q, want %q", printed, "pause\nok\n")
	}
}

type opsCLIKindsInput struct {
	Count int64   `json:"count" desc:"How many"`
	Ratio float64 `json:"ratio" desc:"Share"`
}

// Design part A item 3: integer and fractional inputs are sent as JSON numbers from their flags.
func TestProducedCommandSendsIntAndFloatFlagsAsNumbers(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, opsCLIStandInFor(t, http.MethodPost, reflect.TypeOf(opsCLIKindsInput{}))); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"p", "--count", "3", "--ratio", "0.5"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil {
		t.Fatal(runErr)
	}
	if want := `{"count":3,"ratio":0.5}`; body != want {
		t.Fatalf("body = %s, want %s", body, want)
	}
}

type opsCLIMapInput struct {
	Labels map[string]string `json:"labels"`
}

// Design part A item 3: an input type no flag can carry is refused when the definition is added.
func TestProducedCommandRefusesAFieldWithNoFlagType(t *testing.T) {
	err := addOpsCommands(&cobra.Command{Use: "datawatch"}, opsCLIStandInFor(t, http.MethodPost, reflect.TypeOf(opsCLIMapInput{})))
	if err == nil || !strings.Contains(err.Error(), "no flag can carry") {
		t.Fatalf("a map field was accepted: %v", err)
	}
}

type opsCLIExampleInput struct {
	Count int64    `json:"count"`
	Peers []string `json:"peers"`
	Quiet bool     `json:"quiet"`
}

// Design part A item 3: an example renders a number, each list item, and a false or true bool.
func TestProducedCommandExamplesRenderEveryValueKind(t *testing.T) {
	cmd := &cobra.Command{Use: "p"}
	flags, err := opsFlags(cmd, reflect.TypeOf(opsCLIExampleInput{}))
	if err != nil {
		t.Fatal(err)
	}
	examples := []ops.Example{
		{Name: "sample", Input: json.RawMessage(`{"count":2,"peers":["a","b"],"quiet":false}`)},
		{Name: "loud", Input: json.RawMessage(`{"quiet":true}`)},
	}
	got, err := opsExamples([]string{"p"}, flags, examples)
	if err != nil {
		t.Fatal(err)
	}
	want := "  # sample\n  datawatch p --count 2 --peers \"a\" --peers \"b\" --quiet=false\n  # loud\n  datawatch p --quiet"
	if got != want {
		t.Fatalf("examples = %q, want %q", got, want)
	}
}

// Design part A item 3: an example that is not valid JSON is refused, not printed.
func TestProducedCommandRefusesAnExampleThatIsNotJSON(t *testing.T) {
	_, err := opsExamples([]string{"p"}, nil, []ops.Example{{Name: "broken", Input: json.RawMessage(`{"count":`)}})
	if err == nil || !strings.Contains(err.Error(), "example") {
		t.Fatalf("a broken example was accepted: %v", err)
	}
}

// Design part A item 3: a title_body answer to a call the daemon refused is an error, never ok.
func TestProducedCommandReportsADaemonRefusalOfATitleBodyCall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"no"}`)
	}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch", SilenceErrors: true, SilenceUsage: true}
	if err := addOpsCommands(root, opsCLIStandIn(t, ops.ReplyTitleBody)); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"pause", "--reason", "release freeze"})
	var runErr error
	printed := captureStdout(t, func() { runErr = root.Execute() })
	if runErr == nil || !strings.Contains(runErr.Error(), "HTTP 403") || printed != "" {
		t.Fatalf("err = %v, printed %q", runErr, printed)
	}
}

func opsCLIDefinitionWith(t *testing.T, form ops.ReplyForm, examples []ops.Example) *ops.Registry {
	t.Helper()
	reg := &ops.Registry{}
	out := ops.Offer{Reason: "stand-in"}
	if err := reg.Register(ops.Definition{
		ID: "p.late", Summary: "P", Description: "P.", Examples: examples,
		Input: reflect.TypeOf(struct{}{}), Output: reflect.TypeOf(map[string]any{}),
		Names: ops.Names{
			REST: ops.RESTName{Method: http.MethodPost, Path: "/api/p"},
			CLI:  ops.CLIName{Words: []string{"p"}, Reply: ops.Reply{Form: form}},
		},
		Permission: "p:write", Level: "all", Mode: ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: ops.Offer{Offered: true}, CLI: ops.Offer{Offered: true}, MCP: out, Chat: out, OpenAPI: out,
			WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// Design part A item 3: a command whose example is not valid JSON is not added.
func TestProducedCommandRefusesABrokenExample(t *testing.T) {
	err := addOpsCommands(&cobra.Command{Use: "datawatch"}, opsCLIDefinitionWith(t, ops.ReplyJSON, []ops.Example{{Name: "broken", Input: json.RawMessage(`{`)}}))
	if err == nil || !strings.Contains(err.Error(), "example") {
		t.Fatalf("a broken example was accepted: %v", err)
	}
}

// Design part A item 3: a command needs a reply form the adapter knows.
func TestProducedCommandRefusesAnUnknownReplyForm(t *testing.T) {
	err := addOpsCommands(&cobra.Command{Use: "datawatch"}, opsCLIDefinitionWith(t, "table", nil))
	if err == nil || !strings.Contains(err.Error(), "known reply form") {
		t.Fatalf("an unknown reply form was accepted: %v", err)
	}
}

type opsCLIUntagged struct {
	Name string
}

// Design part A item 3: an input field with no json name takes its field name as the key and --name as the flag.
func TestProducedCommandUsesTheFieldNameWhenThereIsNoJSONName(t *testing.T) {
	cmd := &cobra.Command{Use: "p"}
	flags, err := opsFlags(cmd, reflect.TypeOf(opsCLIUntagged{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(flags) != 1 || flags[0].key != "Name" || cmd.Flags().Lookup("name") == nil {
		t.Fatalf("flags = %+v", flags)
	}
}

type OpsCLIEmbedded struct {
	Inner string `json:"inner"`
}

type opsCLISkippedInput struct {
	OpsCLIEmbedded
	ByCLI    string `json:"by_cli" cli:"-"`
	ByJSON   string `json:"-"`
	hidden   string //nolint:unused
	DeepName string `json:"deep_name"`
}

// Design part A item 3: only exported, not-excluded fields become flags, written with dashes.
func TestProducedCommandMakesFlagsOnlyForOfferedFields(t *testing.T) {
	cmd := &cobra.Command{Use: "p"}
	if _, err := opsFlags(cmd, reflect.TypeOf(opsCLISkippedInput{})); err != nil {
		t.Fatal(err)
	}
	var names []string
	cmd.Flags().VisitAll(func(f *pflag.Flag) { names = append(names, f.Name) })
	if got := strings.Join(names, ","); got != "deep-name,inner" {
		t.Fatalf("flags = %q", got)
	}
}

type opsCLITwiceInput struct {
	A string `json:"a" cli:"x"`
	B string `json:"b" cli:"x"`
}

// Design part A item 3: two inputs never share a flag; the definition is refused.
func TestProducedCommandRefusesTwoInputsWithOneFlag(t *testing.T) {
	_, err := opsFlags(&cobra.Command{Use: "p"}, reflect.TypeOf(opsCLITwiceInput{}))
	if err == nil || !strings.Contains(err.Error(), "--x") {
		t.Fatalf("err = %v", err)
	}
}

// Design part A item 3: a stray word is refused and nothing is sent.
func TestProducedCommandTakesNoArguments(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch", SilenceErrors: true, SilenceUsage: true}
	if err := addOpsCommands(root, opsCLIStandIn(t, ops.ReplyTitleBody)); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"pause", "now", "--reason", "release freeze"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr == nil || calls != 0 {
		t.Fatalf("err = %v, calls = %d", runErr, calls)
	}
}

// Design part A item 3: an example with no name prints no comment line.
func TestProducedCommandPrintsAnUnnamedExampleWithoutAComment(t *testing.T) {
	got, err := opsExamples([]string{"p"}, nil, []ops.Example{{Input: json.RawMessage(`{}`)}})
	if err != nil || got != "  datawatch p" {
		t.Fatalf("examples = %q, %v", got, err)
	}
}

func opsCLIRegister(t *testing.T, reg *ops.Registry, id string, rest ops.RESTName, words []string) {
	t.Helper()
	out := ops.Offer{Reason: "stand-in"}
	def := ops.Definition{
		ID: id, Summary: "P", Description: "P.",
		Input: reflect.TypeOf(struct{}{}), Output: reflect.TypeOf(map[string]any{}),
		Names:      ops.Names{REST: rest},
		Permission: "p:write", Level: "all", Mode: ops.Immediate,
		Surfaces: ops.Surfaces{
			REST: out, CLI: out, MCP: out, Chat: out, OpenAPI: out,
			WebApp: ops.WebApp{Reason: "stand-in"},
		},
	}
	if rest != (ops.RESTName{}) {
		def.Surfaces.REST = ops.Offer{Offered: true}
	}
	if words != nil {
		def.Surfaces.CLI = ops.Offer{Offered: true}
		def.Names.CLI = ops.CLIName{Words: words, Reply: ops.Reply{Form: ops.ReplyJSON}}
		def.Examples = []ops.Example{{Input: json.RawMessage(`{}`)}}
	}
	if err := reg.Register(def); err != nil {
		t.Fatal(err)
	}
}

// Design part A item 3: every offered definition gets its own command, nested under each of its words.
func TestProducedCommandsNestUnderEveryWord(t *testing.T) {
	reg := &ops.Registry{}
	opsCLIRegister(t, reg, "a.off", ops.RESTName{Method: http.MethodPost, Path: "/api/a"}, nil)
	opsCLIRegister(t, reg, "b.set", ops.RESTName{Method: http.MethodPost, Path: "/api/b"}, []string{"p", "set"})
	opsCLIRegister(t, reg, "c.show", ops.RESTName{Method: http.MethodPost, Path: "/api/c"}, []string{"p", "show"})
	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, reg); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"set", "show"} {
		cmd, _, err := root.Find([]string{"p", word})
		if err != nil || cmd.CommandPath() != "datawatch p "+word {
			t.Fatalf("p %s: found %q, %v", word, cmd.CommandPath(), err)
		}
		if want := "  datawatch p " + word; cmd.Example != want {
			t.Fatalf("example = %q, want %q", cmd.Example, want)
		}
	}
}

// Design part A item 3: the command calls the definition's REST name, so one without it is refused.
func TestProducedCommandRefusesADefinitionWithNoRESTName(t *testing.T) {
	reg := &ops.Registry{}
	opsCLIRegister(t, reg, "p.norest", ops.RESTName{}, []string{"p"})
	err := addOpsCommands(&cobra.Command{Use: "datawatch"}, reg)
	if err == nil || !strings.Contains(err.Error(), "REST name") {
		t.Fatalf("err = %v", err)
	}
}

type opsCLIPlainIntInput struct {
	Limit int `json:"limit,omitempty"`
}

// Design part A item 3: a plain int is a flag, sent under its json name without the tag options.
func TestProducedCommandSendsAPlainIntUnderItsJSONName(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	old := serverURL
	serverURL = srv.URL
	defer func() { serverURL = old }()

	root := &cobra.Command{Use: "datawatch"}
	if err := addOpsCommands(root, opsCLIStandInFor(t, http.MethodPost, reflect.TypeOf(opsCLIPlainIntInput{}))); err != nil {
		t.Fatal(err)
	}
	root.SetArgs([]string{"p", "--limit", "3"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil || body != `{"limit":3}` {
		t.Fatalf("err = %v, body = %s", runErr, body)
	}
}

type opsCLIIntListInput struct {
	IDs []int `json:"ids"`
}

// Design part A item 3: only a list of text has a flag type; other lists are refused.
func TestProducedCommandRefusesAListThatIsNotText(t *testing.T) {
	_, err := opsFlags(&cobra.Command{Use: "p"}, reflect.TypeOf(opsCLIIntListInput{}))
	if err == nil || !strings.Contains(err.Error(), "no flag can carry") {
		t.Fatalf("err = %v", err)
	}
}

// Design part A item 3: an example number prints as written, so the printed line can be run.
func TestProducedCommandExampleKeepsALargeNumber(t *testing.T) {
	flags, err := opsFlags(&cobra.Command{Use: "p"}, reflect.TypeOf(opsCLIPlainIntInput{}))
	if err != nil {
		t.Fatal(err)
	}
	got, err := opsExamples([]string{"p"}, flags, []ops.Example{{Input: json.RawMessage(`{"limit":1000000}`)}})
	if err != nil || got != "  datawatch p --limit 1000000" {
		t.Fatalf("examples = %q, %v", got, err)
	}
}

// Design part A item 3: a GET with no flag given calls the bare path.
func TestProducedGetCommandWithNoFlagsAddsNoQueryMark(t *testing.T) {
	var uri string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uri = r.RequestURI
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
	root.SetArgs([]string{"p"})
	var runErr error
	captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil || uri != "/api/p" {
		t.Fatalf("err = %v, uri = %q", runErr, uri)
	}
}
