// `datawatch llm add|update --uses`: sent only when passed; "default" clears.
package main

import (
	"fmt"
	"testing"
)

func TestLLMUsesFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string // "" = not sent
	}{
		{[]string{"w", "--uses", "plan,task"}, "[plan task]"},
		{[]string{"w", "--uses="}, "[]"}, // empty restores the default, like --role=""
		{[]string{"w", "--model", "m"}, ""},
	} {
		seen := llmDaemon(t)
		c := newLLMAddCmd(true)
		c.SetArgs(tc.args)
		if err := runRunE(t, c); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		calls := seen()
		if len(calls) != 1 {
			t.Fatalf("%v: calls = %+v, want one", tc.args, calls)
		}
		got, ok := calls[0].body["uses"]
		if ok != (tc.want != "") || (ok && fmt.Sprint(got) != tc.want) {
			t.Errorf("%v: uses = %v (sent %v), want %q", tc.args, got, ok, tc.want)
		}
	}
}
