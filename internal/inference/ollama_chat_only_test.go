package inference

import "testing"

// An ollama entry cannot be saved with a terminal or log view.
func TestOllamaEntryRefusesTerminalAndLog(t *testing.T) {
	for _, mode := range []string{"terminal", "log"} {
		l := &LLM{Name: "ollama-a", Kind: KindOllama, OutputMode: mode}
		if err := l.Validate(); err == nil {
			t.Errorf("ollama output_mode %q: Validate accepted it, want refusal", mode)
		}
		reg := NewRegistry()
		if err := reg.Add(&LLM{Name: "ollama-b", Kind: KindOllama, OutputMode: mode}); err == nil {
			t.Errorf("ollama output_mode %q: Registry.Add accepted it, want refusal", mode)
		}
	}
	for _, mode := range []string{"", "chat"} {
		l := &LLM{Name: "ollama-c", Kind: KindOllama, OutputMode: mode}
		if err := l.Validate(); err != nil {
			t.Errorf("ollama output_mode %q: Validate refused it: %v", mode, err)
		}
	}
}

// Other kinds keep the terminal and log choices.
func TestOtherKindsKeepTerminalAndLog(t *testing.T) {
	for _, mode := range []string{"terminal", "log", "chat"} {
		l := &LLM{Name: "opencode-a", Kind: KindOpenCode, OutputMode: mode}
		if err := l.Validate(); err != nil {
			t.Errorf("opencode output_mode %q: Validate refused it: %v", mode, err)
		}
	}
}

// A stored old ollama view (terminal or log) is read as chat.
func TestOllamaStoredViewReadAsChat(t *testing.T) {
	reg := NewRegistry()
	reg.llms["ollama-old"] = &LLM{Name: "ollama-old", Kind: KindOllama, OutputMode: "terminal"}
	reg.llms["ollama-log"] = &LLM{Name: "ollama-log", Kind: KindOllama, OutputMode: "log"}
	reg.BackfillSessionDefaults()
	for _, name := range []string{"ollama-old", "ollama-log"} {
		if got, err := reg.Get(name); err != nil || got.OutputMode != "chat" {
			t.Errorf("%s: output_mode = %v (err %v), want chat", name, got, err)
		}
	}
}
