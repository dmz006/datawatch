package server

import (
	"os"
	"path/filepath"
	"testing"
)

// Source: docs/howto/packs.md, "Pack inputs — the three levels": stored values live per pack at the global, project and Automaton levels.
func TestPackInputValuesReturnsEachLevelForOneAutomaton(t *testing.T) {
	s := packsTestServer(t)
	st, err := s.loadPackInputs()
	if err != nil {
		t.Fatal(err)
	}
	st.setScope("global", "", "builtin", map[string]string{"branch": "global"})
	st.setScope("project", "/work/p", "builtin", map[string]string{"branch": "project"})
	st.setScope("project", "/work/other", "builtin", map[string]string{"branch": "other"})
	st.setScope("automaton", "a1", "builtin", map[string]string{"branch": "automaton"})
	st.setScope("automaton", "a2", "builtin", map[string]string{"branch": "elsewhere"})
	if err := s.savePackInputs(st); err != nil {
		t.Fatal(err)
	}
	auto, proj, glo := (&HTTPServer{api: s}).PackInputValues("a1", "/work/p")
	if auto == nil || auto["branch"] != "automaton" || len(auto) != 1 {
		t.Fatalf("automaton level = %v, want {branch:automaton} and nothing from another Automaton", auto)
	}
	if proj == nil || proj["branch"] != "project" || len(proj) != 1 {
		t.Fatalf("project level = %v, want {branch:project} and nothing from another project", proj)
	}
	if glo == nil || glo["branch"] != "global" || len(glo) != 1 {
		t.Fatalf("global level = %v, want {branch:global}", glo)
	}
}

// Source: docs/howto/packs.md, "Pack inputs — the three levels": stored values live in inputs.json in the install root.
func TestPackInputValuesReadFailureReturnsNothing(t *testing.T) {
	s := packsTestServer(t)
	if err := os.MkdirAll(s.packsRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.packsRoot(), packsInputsFile), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	auto, proj, glo := (&HTTPServer{api: s}).PackInputValues("a1", "/work/p")
	if auto != nil || proj != nil || glo != nil {
		t.Fatalf("read failure must return no levels, got %v %v %v", auto, proj, glo)
	}
}
