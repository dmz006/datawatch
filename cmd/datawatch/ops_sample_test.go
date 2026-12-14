// Source: the operation definition design (piece 58) and its done check: one definition appears as a command line command.
// Stand-ins: opstest.Registry and opstest.Route, not the daemon's own wiring; later real run: the first command line command a definition produces (design piece 58).

package main

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dmz006/datawatch/internal/ops/opstest"
)

func TestSampleOperationOnCommandLine(t *testing.T) {
	reg, err := opstest.Registry()
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(opstest.Route(reg))
	defer web.Close()
	old := serverURL
	serverURL = web.URL
	defer func() { serverURL = old }()

	def := opstest.Definition()
	newRoot := func() *cobra.Command {
		root := &cobra.Command{Use: "datawatch", SilenceUsage: true, SilenceErrors: true}
		if err := addOpsCommands(root, reg); err != nil {
			t.Fatal(err)
		}
		return root
	}

	root := newRoot()
	cmd, _, err := root.Find(def.Names.CLI.Words)
	if err != nil || cmd.CommandPath() != "datawatch "+strings.Join(def.Names.CLI.Words, " ") || cmd.Short != def.Summary {
		t.Fatalf("command = %v (err %v), want %v with the summary %q", cmd.CommandPath(), err, def.Names.CLI.Words, def.Summary)
	}
	for _, flag := range []string{"text", "loud", "tag"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("no --%s flag", flag)
		}
	}

	root.SetArgs(append(append([]string{}, def.Names.CLI.Words...), "--text", "hello", "--loud", "--tag", "a", "--tag", "b"))
	var runErr error
	printed := captureStdout(t, func() { runErr = root.Execute() })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var got, want any
	if err := json.Unmarshal([]byte(printed), &got); err != nil {
		t.Fatalf("printed %q: %v", printed, err)
	}
	_ = json.Unmarshal([]byte(`{"echo":"HELLO","tags":["a","b"]}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("printed %q, want %v", printed, want)
	}

	root = newRoot()
	root.SetArgs(append(append([]string{}, def.Names.CLI.Words...), "--loud"))
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "text") {
		t.Fatalf("no --text: %v", err)
	}
}
