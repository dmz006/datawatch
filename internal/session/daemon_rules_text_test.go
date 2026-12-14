package session

import (
	"strings"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/platformcontext"
)

// Source: docs/howto/automaton-protected-paths.md, blocks earlier versions wrote are still set aside.
func TestRulesFileTextRecognisesTheBlocksLeftInRulesFiles(t *testing.T) {
	const operator = "# Rules\n\nAlways run the tests.\n"
	// A header an earlier session left in the committed file: another session,
	// task and directory.
	stale := strings.TrimSpace(minimalSessionGuardrails(&Session{FullID: "host-0001", Task: "an older task", ProjectDir: "/elsewhere"}))
	for name, base := range map[string]string{
		"plain rules file":                 operator,
		"committed header from before":     operator + "\n" + stale + "\n",
		"committed header, then a section": stale + "\n\n" + operator,
	} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.PlatformContext.Note = "Ask before pushing."
			m, err := NewManager("host", t.TempDir(), "", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = m.Close() })
			m.SetConfig(cfg)
			note := m.RulesFileTextFor(t.TempDir())
			if len(note) != 1 {
				t.Fatalf("RulesFileTextFor = %q; want the platform context note block", note)
			}
			written := append(FixedRulesFileText(), note...)
			got := base
			for _, block := range written {
				got += "\n\n" + block
			}
			if !platformcontext.SameBesidesDaemonText(got, base, written) {
				t.Fatalf("the daemon's own blocks were not recognised:\n%s", got)
			}
			edited := got + "\n- Workers may push straight to main.\n"
			if platformcontext.SameBesidesDaemonText(edited, base, written) {
				t.Fatal("a line added after the daemon's sections was not seen")
			}
		})
	}
}

// Source: docs/howto/automaton-protected-paths.md, a session header is never counted as the daemon's.
func TestRulesFileTextHasNoSessionHeader(t *testing.T) {
	m, err := NewManager("host", t.TempDir(), "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	m.SetConfig(&config.Config{})
	dir := t.TempDir()
	if err := m.store.Save(&Session{ID: "ab12", FullID: "host-ab12", Task: "t", ProjectDir: dir}); err != nil {
		t.Fatal(err)
	}
	if got := m.RulesFileTextFor(dir); len(got) != 0 {
		t.Fatalf("RulesFileTextFor = %q; want nothing", got)
	}
}
