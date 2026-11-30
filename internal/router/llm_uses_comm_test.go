// `llm add|update <name> uses=plan,task` becomes a list in the body.
package router

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseLLMKVPairs_Uses(t *testing.T) {
	for in, want := range map[string]string{
		"uses=plan,task": "[plan task]",
		"uses=":          "[]", // empty restores the default, like roles=
	} {
		if got := fmt.Sprint(parseLLMKVPairs("kind=ollama " + in)["uses"]); got != want {
			t.Errorf("%s: uses = %s, want %s", in, got, want)
		}
	}
	if _, ok := parseLLMKVPairs("kind=ollama")["uses"]; ok {
		t.Error("an absent key must stay absent")
	}
	if !strings.Contains(llmUsage, "uses=") {
		t.Error("llm help does not document uses")
	}
}
